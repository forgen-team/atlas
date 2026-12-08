package narrate

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

// 업무 영역 초안(재설계 atlas.md §8-5·§8-7, 결정 18): 작업 공간의 영역 후보들과
// 그 근거(폴더·저장소·화면 주소·부르는 API·표, 영역 사이 호출·표 공유) → 영역마다
// 업무 이름 · 역할 한 줄 · 띠(핵심 흐름 / 돕는 일 / 공통 기반) · 핵심 흐름 줄 순서.
// 다른 지점처럼 egress.Client(동의·가리기·상한·llm_calls)를 거치고, 입력 해시로
// narrate_outputs 에 캐시한다(같은 입력은 다시 보내지 않음). 초안은 제안일 뿐이라
// areas 표에 쓰지 않는다 — 사람이 영역 정하기에서 확정할 때(graph.UpdateArea·SetFlow)만 바뀐다.
const (
	AreaDraftPoint         = llm.L10
	AreaDraftTarget        = "areas"        // narrate_outputs.target_id: one draft per workspace
	AreaDraftPromptVersion = "area-draft-2" // 2: English template, output language
)

// Draft input limits.
const (
	draftAreaMax    = 30 // areas sent (by size)
	draftFactMax    = 6  // facts per kind per area
	draftRelMax     = 30 // area pairs sent
	draftNameRunes  = 15
	draftRoleRunes  = 80
	draftCoreMax    = 10
	draftMaxTokens  = 3000
	draftFactsRunes = 120
)

// ErrNoAreas: the workspace has no area to draft (run the graph first).
var ErrNoAreas = errors.New("no business area candidates — run it again after collecting and analysing")

// AreaDraft is the stored draft (result_json of the L10 row).
type AreaDraft struct {
	GeneratedAt string           `json:"generatedAt"`
	Model       string           `json:"model"`
	Areas       []AreaDraftEntry `json:"areas"`
	Kept        int              `json:"kept"`    // role sentences with evidence
	Dropped     int              `json:"dropped"` // role sentences dropped (no or unknown evidence)
	Stale       bool             `json:"stale"`   // the input changed since (set when read)
}

// AreaDraftEntry is the draft for one area.
type AreaDraftEntry struct {
	AreaID   string   `json:"areaId"`
	Name     string   `json:"name,omitempty"`
	Role     string   `json:"role,omitempty"`
	Evidence []string `json:"evidence"` // the facts the role leans on, as sent
	Band     string   `json:"band"`     // graph.BandCore | BandSupport | BandFoundation | ""
	Order    int      `json:"order"`    // 1.. in the core flow line, 0 otherwise
}

// areaDraftSystem is the system prompt (cache prefix): one English template,
// {language} and the fragments filled per language (areaDraftFrags).
const areaDraftSystem = `Speak only from the given business-area candidates and evidence list.
Task: draft how the business-area candidates grouped automatically from code become a map that a newly arrived planner or developer can read to see the whole product at a glance.
- areas[].area: the area id of the input (A1 …). Never use an id that is not in the input. Answer once for every area.
- name: a business name ({name_examples}), {name_limit}. Do not copy code tokens (crm, svc …); leave it empty when the evidence does not tell what it means.
- role: what this area does, in one sentence ({role_style}). Give text and refs (one or more evidence ids E1 …). Do not invent work that is not in the evidence. Do not write code identifiers such as function, file or table names.
- band: core = the product's main flow (what a customer goes through in order), support = work that helps that flow, foundation = shared parts every area uses (not a business area).
- order: only core areas, 1, 2, 3 … in flow order. At most 10 core areas. Others 0.
{language}
Output: one object of the JSON schema below.
Schema: {"areas":[{"area":"A1","name":"…","role":{"text":"…","refs":["E1"]},"band":"core","order":1}]}`

// areaDraftFrags are the per-language pieces of areaDraftSystem (name, en, ko).
var areaDraftFrags = []string{
	"name_examples", `e.g. "Orders", "Checkout", "Billing"`, `예 "주문", "결제", "정산"`,
	"name_limit", "at most 30 characters", "15자 이내",
	"role_style", "plain, at most 160 characters", "해요체, 80자 이내",
}

func areaDraftSystemFor(l outlang.Lang) string { return l.Fill(areaDraftSystem, areaDraftFrags...) }

// draftArea is one area as sent.
type draftArea struct {
	ref   string // A1 …
	area  graph.Area
	comps int
	facts []draftFact
}

type draftFact struct {
	ref  string // E1 …
	text string
}

// draftInput is what one draft sends.
type draftInput struct {
	lang  outlang.Lang // output language (system prompt and input hash)
	areas []draftArea
	rels  []draftFact
	text  string
}

func (in *draftInput) hash(model string) string {
	if in.lang == outlang.KO {
		if h, ok := legacyKoAreaDraftHash(model, in.text); ok {
			return h // legacy_ko.go: Korean workspaces keep their area-draft-1 key
		}
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{AreaDraftPromptVersion, string(AreaDraftPoint), model, string(in.lang), areaDraftSystemFor(in.lang), in.text}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// buildDraftInput reads the areas, their components' folders, repositories,
// routes, calls and tables, and the calls and table sharing between areas.
func buildDraftInput(ctx context.Context, db *sql.DB) (*draftInput, error) {
	areas, err := graph.Areas(ctx, db)
	if err != nil {
		return nil, err
	}
	nodes, err := graph.AreaNodes(ctx, db)
	if err != nil {
		return nil, err
	}
	byArea := map[string][]graph.Node{}
	for _, n := range nodes {
		byArea[n.AreaID] = append(byArea[n.AreaID], n)
	}
	areas = slices.DeleteFunc(areas, func(a graph.Area) bool { return len(byArea[a.ID]) == 0 && a.Band == "" })
	slices.SortStableFunc(areas, func(a, b graph.Area) int { return cmp.Compare(len(byArea[b.ID]), len(byArea[a.ID])) })
	if len(areas) > draftAreaMax {
		areas = areas[:draftAreaMax]
	}
	if len(areas) == 0 {
		return nil, ErrNoAreas
	}
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return nil, err
	}
	in := &draftInput{lang: lang}
	next := 0
	fact := func(text string) draftFact {
		next++
		return draftFact{ref: "E" + strconv.Itoa(next), text: clip(text, draftFactsRunes)}
	}
	refOf := map[string]string{}
	for i, a := range areas {
		da := draftArea{ref: "A" + strconv.Itoa(i+1), area: a, comps: len(byArea[a.ID])}
		for _, t := range areaFacts(byArea[a.ID]) {
			da.facts = append(da.facts, fact(t))
		}
		refOf[a.ID] = da.ref
		in.areas = append(in.areas, da)
	}
	rels, err := graph.AreaRelations(ctx, db)
	if err != nil {
		return nil, err
	}
	for _, r := range rels {
		from, to := refOf[r.From], refOf[r.To]
		if from == "" || to == "" || len(in.rels) == draftRelMax {
			continue
		}
		in.rels = append(in.rels, fact(fmt.Sprintf("%s → %s: API 호출 %d · 같은 표 %d", from, to, r.Calls, r.Tables)))
	}
	in.text = in.render()
	return in, nil
}

// areaFacts are the evidence lines of an area: repositories, folders,
// screen addresses, called APIs and tables (a few of each).
func areaFacts(nodes []graph.Node) []string {
	repos := map[string]int{}
	var folders, routes, calls, tables []string
	for _, n := range nodes {
		repos[n.Source+" ("+cmp.Or(n.Role, "?")+")"]++
		folders = appendNew(folders, n.Name)
		for _, r := range n.Detail.Routes {
			routes = appendNew(routes, strings.TrimSpace(r.Method+" "+r.Path))
		}
		for _, c := range n.Detail.HTTPCalls {
			calls = appendNew(calls, strings.TrimSpace(c.Method+" "+c.URL))
		}
		for _, t := range n.Detail.Tables {
			tables = appendNew(tables, t.Name)
		}
	}
	var out []string
	for _, name := range sortedKeysOf(repos) {
		out = append(out, fmt.Sprintf("저장소 %s 컴포넌트 %d", name, repos[name]))
	}
	for _, g := range []struct {
		label string
		items []string
	}{{"폴더", folders}, {"화면·서버 주소", routes}, {"부르는 API", calls}, {"표", tables}} {
		if len(g.items) > 0 {
			out = append(out, g.label+": "+strings.Join(g.items[:min(len(g.items), draftFactMax)], ", "))
		}
	}
	return out
}

func sortedKeysOf(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// render is the user message.
func (in *draftInput) render() string {
	var b strings.Builder
	b.WriteString("업무 영역 후보 (id · 지금 이름 · 컴포넌트 수):\n")
	for _, a := range in.areas {
		fmt.Fprintf(&b, "%s · %s · 컴포넌트 %d", a.ref, a.area.Name, a.comps)
		if a.area.Confirmed {
			b.WriteString(" · 사람이 확정한 이름")
		}
		b.WriteByte('\n')
		for _, f := range a.facts {
			fmt.Fprintf(&b, "  %s %s\n", f.ref, f.text)
		}
	}
	if len(in.rels) > 0 {
		b.WriteString("\n영역 사이 (코드에서 찾은 호출·같이 쓰는 표):\n")
		for _, f := range in.rels {
			fmt.Fprintf(&b, "  %s %s\n", f.ref, f.text)
		}
	}
	return b.String()
}

// draftOutput is the model's answer.
type draftOutput struct {
	Areas []struct {
		Area string `json:"area"`
		Name string `json:"name"`
		Role *struct {
			Text string   `json:"text"`
			Refs []string `json:"refs"`
		} `json:"role"`
		Band  string `json:"band"`
		Order int    `json:"order"`
	} `json:"areas"`
}

// check keeps what the input backs: known areas, a short name, a role
// citing known evidence, a known band; core order renumbered 1.. (at most
// draftCoreMax core areas, the rest helping).
func (in *draftInput) check(out draftOutput) AreaDraft {
	byRef := map[string]draftArea{}
	facts := map[string]string{}
	for _, a := range in.areas {
		byRef[a.ref] = a
		for _, f := range a.facts {
			facts[f.ref] = f.text
		}
	}
	for _, f := range in.rels {
		facts[f.ref] = f.text
	}
	d := AreaDraft{Areas: []AreaDraftEntry{}}
	seen := map[string]bool{}
	for _, o := range out.Areas {
		a, ok := byRef[o.Area]
		if !ok || seen[o.Area] {
			continue
		}
		seen[o.Area] = true
		e := AreaDraftEntry{AreaID: a.area.ID, Evidence: []string{}, Band: o.Band, Order: o.Order}
		if name := strings.TrimSpace(o.Name); name != "" && utf8.RuneCountInString(name) <= draftNameRunes {
			e.Name = name
		}
		if o.Role != nil {
			if ev, ok := backed(o.Role.Refs, facts); ok && strings.TrimSpace(o.Role.Text) != "" && utf8.RuneCountInString(o.Role.Text) <= draftRoleRunes {
				e.Role, e.Evidence = strings.TrimSpace(o.Role.Text), ev
				d.Kept++
			} else {
				d.Dropped++
			}
		}
		if e.Band != graph.BandCore && e.Band != graph.BandSupport && e.Band != graph.BandFoundation {
			e.Band = graph.BandNone
		}
		d.Areas = append(d.Areas, e)
	}
	orderCore(d.Areas)
	return d
}

// backed: every ref is a known fact (and there is one); the facts' texts.
func backed(refs []string, facts map[string]string) ([]string, bool) {
	if len(refs) == 0 {
		return nil, false
	}
	var out []string
	for _, r := range refs {
		t, ok := facts[r]
		if !ok {
			return nil, false
		}
		out = append(out, t)
	}
	return out, true
}

// orderCore renumbers the core areas 1.. by the order given (then the
// answer's order); past draftCoreMax they become helping areas.
func orderCore(entries []AreaDraftEntry) {
	var core []int
	for i := range entries {
		if entries[i].Band == graph.BandCore {
			core = append(core, i)
		} else {
			entries[i].Order = 0
		}
	}
	slices.SortStableFunc(core, func(a, b int) int { return cmp.Compare(orderKey(entries[a].Order), orderKey(entries[b].Order)) })
	for n, i := range core {
		if n >= draftCoreMax {
			entries[i].Band, entries[i].Order = graph.BandSupport, 0
			continue
		}
		entries[i].Order = n + 1
	}
}

func orderKey(o int) int {
	if o <= 0 {
		return 1 << 30
	}
	return o
}

// DraftAreas makes (or re-makes) the workspace's area draft. The same input
// as the stored draft sends nothing. Provider errors (disabled, consent,
// budget, refused payload) come back as they are; nothing is stored then.
func DraftAreas(ctx context.Context, db *sql.DB, client *egress.Client) (AreaDraft, error) {
	in, err := buildDraftInput(ctx, db)
	if err != nil {
		return AreaDraft{}, err
	}
	s, err := egress.Load(ctx, db)
	if err != nil {
		return AreaDraft{}, err
	}
	model := s.Model(AreaDraftPoint)
	hash := in.hash(model)
	if prev, err := loadDraftRow(ctx, db); err != nil || (prev != nil && prev.hash == hash) {
		if prev != nil {
			return prev.draft, err
		}
		return AreaDraft{}, err
	}
	req := egress.Request{Request: llm.Request{Point: AreaDraftPoint, System: areaDraftSystemFor(in.lang), User: in.text, JSON: true, MaxTokens: draftMaxTokens}}
	var callIDs []string
	for attempt := 0; ; attempt++ {
		res, err := client.Complete(ctx, req)
		if res.Call.ID != "" {
			callIDs = append(callIDs, res.Call.ID)
		}
		if err != nil {
			return AreaDraft{}, err
		}
		out, perr := llm.DecodeJSON[draftOutput](res.Text)
		if perr == nil && len(out.Areas) > 0 {
			d := in.check(out)
			d.GeneratedAt, d.Model = id.Now(), model
			return d, saveDraftRow(ctx, db, hash, model, callIDs, d)
		}
		if attempt == 1 {
			return AreaDraft{}, fmt.Errorf("area draft: %w", errSchema)
		}
		req.User = in.text + "\n\n이전 출력이 스키마에 맞지 않았다(areas 가 없거나 JSON 이 아님). 지시한 JSON 스키마의 객체 하나만 다시 출력하라."
	}
}

// LoadAreaDraft is the stored draft (nil when none was made); Stale when
// the areas or their evidence changed since. It sends nothing.
func LoadAreaDraft(ctx context.Context, db *sql.DB) (*AreaDraft, error) {
	row, err := loadDraftRow(ctx, db)
	if err != nil || row == nil {
		return nil, err
	}
	d := row.draft
	in, err := buildDraftInput(ctx, db)
	switch {
	case errors.Is(err, ErrNoAreas):
		d.Stale = true
	case err != nil:
		return nil, err
	default:
		d.Stale = in.hash(row.model) != row.hash
	}
	return &d, nil
}

type draftRow struct {
	hash, model string
	draft       AreaDraft
}

func loadDraftRow(ctx context.Context, db *sql.DB) (*draftRow, error) {
	var r draftRow
	var result string
	err := db.QueryRowContext(ctx, `SELECT input_hash, model, result_json FROM narrate_outputs WHERE point = ? AND target_id = ? AND state = 'done'`,
		string(AreaDraftPoint), AreaDraftTarget).Scan(&r.hash, &r.model, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("area draft: %w", err)
	}
	if err := json.Unmarshal([]byte(result), &r.draft); err != nil {
		return nil, fmt.Errorf("area draft: %w", err)
	}
	return &r, nil
}

func saveDraftRow(ctx context.Context, db *sql.DB, hash, model string, callIDs []string, d AreaDraft) error {
	calls, err := json.Marshal(nonNilList(callIDs))
	if err != nil {
		return err
	}
	result, err := json.Marshal(d)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO narrate_outputs (point, target_id, input_hash, model, state, result_json, call_ids_json, kept, dropped, updated_at)
		VALUES (?, ?, ?, ?, 'done', ?, ?, ?, ?, ?) ON CONFLICT (point, target_id) DO UPDATE SET input_hash = excluded.input_hash, model = excluded.model,
		state = 'done', result_json = excluded.result_json, call_ids_json = excluded.call_ids_json, kept = excluded.kept, dropped = excluded.dropped,
		error = NULL, updated_at = excluded.updated_at`,
		string(AreaDraftPoint), AreaDraftTarget, hash, model, string(result), string(calls), d.Kept, d.Dropped, id.Now())
	if err != nil {
		return fmt.Errorf("save area draft: %w", err)
	}
	return nil
}
