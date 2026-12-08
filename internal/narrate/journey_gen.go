package narrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/verify"
)

// Journey input limits.
const (
	journeyCardMax   = 12 // knowledge cards sent
	journeyClaimMax  = 3  // claims shown per card
	journeyStepMax   = 8  // steps kept from an answer
	journeyNameRunes = 30
	journeyTextRunes = 300
)

// ErrNoSteps: the answer had no step that passed the check (nothing stored).
var ErrNoSteps = errors.New("could not make any explanation step that has evidence")

// journeySystem is the system prompt (cache prefix) of journey narration:
// one English template, {language} and the fragments filled per language
// (journeyFrags). Input labels are quoted as the user message writes them.
const journeySystem = `Speak only from the given code chain, knowledge cards and code excerpts.
Task: explain one user journey that starts on a screen, as business-language steps a business owner who does not read code can follow.
- name: the business task of this journey ({name_examples}), {name_limit}. If the input has "업무 일 이름(고정, …)" (fixed business name), write it exactly. Otherwise name it from the screen name and button text people wrote ("화면 이름", "이 여정을 시작하는 버튼") first, then from the screen address, function names and knowledge cards.
- steps: 3–6, in chain order. Each step is {step_style}, saying in business words who presses what, what is loaded and what is saved. Do not put code identifiers such as function, file or table names in the sentences.
- steps[].nodes: one or more code-chain node ids (n0, n3 …) for that step. Never use an id that is not in the chain.
- steps[].cards: the knowledge card ids (K1 …) the step's sentences rest on, or an empty array. Do not state as settled what rests on unconfirmed cards (미확인, 재확인 필요).
- steps[].branches: the branches in the input's "갈래" list (conditions taken from code) and branches such as if or early return inside the code excerpts. when = the condition ({when_example}), then = the result, location = the list's location, or the excerpt header's "repo/path" and the line number of the condition ("repo/path:line"). Never write a line that is not in the list or the excerpts. When a step has branches, its sentence says it too ({branch_example}).
- Do not invent actions, numbers or names that are not in the chain, cards or excerpts. Do not write steps for "맞는 API 를 찾지 못한 호출" (calls whose API was not found) or for what comes after a "(깊이 한도로 여기서 멈춤)" (stopped at the depth limit) node: the system adds those itself.
{language}
Output: one object of the JSON schema below.
Schema: {"name":"…","steps":[{"text":"…","nodes":["n0","n1"],"cards":["K1"],"branches":[{"when":"…","then":"…","location":"repo/src/a.ts:12"}]}]}`

// journeyFrags are the per-language pieces of journeySystem (name, en, ko);
// the 해요체 style rule is Korean only.
var journeyFrags = []string{
	"name_examples", `e.g. "Pay for an order", "Sign up a new member"`, `예 "결제하기", "새 회원 가입"`,
	"name_limit", "at most 30 characters", "15자 이내",
	"step_style", "one or two plain sentences", "해요체 문장 1~2개",
	"when_example", `"if …"`, `"~이면"`,
	"branch_example", `"if …, …; otherwise …"`, `"~이면 …, 아니면 …"`,
}

func journeySystemFor(l outlang.Lang) string { return l.Fill(journeySystem, journeyFrags...) }

// journeyInput is what one narration sends: the user message and the ids
// an answer may cite.
type journeyInput struct {
	lang  outlang.Lang // output language
	flow  flow.JourneyFlow
	cards []inputCard
	text  string
}

type inputCard struct {
	ref    string // K1, K2, …
	card   JourneyCard
	claims []string
}

func buildJourneyInput(ctx context.Context, db *sql.DB, jf flow.JourneyFlow) (*journeyInput, error) {
	cards, err := journeyCards(ctx, db, jf)
	if err != nil {
		return nil, err
	}
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return nil, err
	}
	in := &journeyInput{lang: lang, flow: jf, cards: cards}
	in.text = in.render()
	return in, nil
}

// hash is the cache key: prompt version, point, model, output language,
// system prompt and the rendered input (trace, card states, code). Changing
// the output language narrates again.
func (in *journeyInput) hash(model string) string {
	if in.lang == outlang.KO {
		if h, ok := legacyKoJourneyHash(model, in.text); ok {
			return h // legacy_ko.go: Korean workspaces keep their journey-2 key
		}
	}
	sum := sha256.Sum256([]byte(strings.Join([]string{JourneyPromptVersion, string(JourneyPoint), model, string(in.lang), journeySystemFor(in.lang), in.text}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// journeyCards are the live, non-rejected cards linked to the chain's
// symbols and files (links or claim evidence) first, then to its
// components; confirmed and code-graded first in each group.
func journeyCards(ctx context.Context, db *sql.DB, jf flow.JourneyFlow) ([]inputCard, error) {
	var syms, files, comps []string
	for _, s := range jf.Trace.Steps {
		a := jf.Anchors[s.ID]
		syms, files, comps = appendNew(syms, a.Symbol), appendNew(files, a.File), appendNew(comps, a.Component)
	}
	enc := func(l []string) string { b, _ := json.Marshal(nonNilList(l)); return string(b) } // []string always encodes
	const live = `c.kind != 'question' AND c.archived_at IS NULL AND c.status != 'rejected'`
	const order = ` ORDER BY c.status = 'confirmed' DESC, c.grade = 'code' DESC, c.id`
	direct := `SELECT c.id, c.title, c.grade, c.status FROM cards c WHERE ` + live + ` AND (c.id IN (SELECT l.from_id FROM links l WHERE l.from_kind = 'card'
		AND ((l.to_kind = 'symbol' AND l.to_id IN (SELECT value FROM json_each(?))) OR (l.to_kind = 'file' AND l.to_id IN (SELECT value FROM json_each(?)))))
		OR c.id IN (SELECT cl.card_id FROM claims cl JOIN claim_evidence ce ON ce.claim_id = cl.id JOIN evidence e ON e.id = ce.evidence_id
		WHERE e.symbol_path IN (SELECT value FROM json_each(?))))` + order
	byComp := `SELECT c.id, c.title, c.grade, c.status FROM cards c WHERE ` + live + ` AND c.id IN (SELECT l.from_id FROM links l
		WHERE l.from_kind = 'card' AND l.to_kind = 'component' AND l.to_id IN (SELECT value FROM json_each(?)))` + order
	var out []inputCard
	seen := map[string]bool{}
	for _, q := range []struct {
		sql  string
		args []any
	}{{direct, []any{enc(syms), enc(files), enc(syms)}}, {byComp, []any{enc(comps)}}} {
		if err := addCards(ctx, db, q.sql, q.args, seen, &out); err != nil {
			return nil, err
		}
	}
	for i := range out {
		out[i].ref = "K" + strconv.Itoa(i+1)
		claims, err := cardClaims(ctx, db, out[i].card.ID)
		if err != nil {
			return nil, err
		}
		out[i].claims = claims
	}
	return out, nil
}

func appendNew(l []string, s string) []string {
	if s == "" {
		return l
	}
	for _, x := range l {
		if x == s {
			return l
		}
	}
	return append(l, s)
}

func addCards(ctx context.Context, db *sql.DB, q string, args []any, seen map[string]bool, out *[]inputCard) error {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("journey cards: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var c JourneyCard
		if err := rows.Scan(&c.ID, &c.Title, &c.Grade, &c.Status); err != nil {
			return err
		}
		if !seen[c.ID] && len(*out) < journeyCardMax {
			seen[c.ID] = true
			*out = append(*out, inputCard{card: c})
		}
	}
	return rows.Err()
}

func cardClaims(ctx context.Context, db *sql.DB, cardID string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT text FROM claims WHERE card_id = ? AND status != 'rejected' ORDER BY ord LIMIT ?`, cardID, journeyClaimMax)
	if err != nil {
		return nil, fmt.Errorf("journey card claims: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

var (
	statusLabels = map[string]string{"confirmed": "확인됨", "unreviewed": "미확인", "needs_recheck": "재확인 필요", "asked": "물어봄", "orphaned": "근거 잃음"}
	gradeLabels  = map[string]string{"code": "코드 근거", "doc": "문서 근거", "inferred": "추정", "unknown": "근거 없음"}
	opLabels     = map[string]string{flow.OpWrite: "쓰기", flow.OpRead: "읽기", flow.OpUnknown: "구분 못 함"}
)

// render is the user message: the journey, its code chain, the calls whose
// API was not found, the knowledge cards and the code excerpts.
func (in *journeyInput) render() string {
	j, tr := in.flow.Start, in.flow.Trace
	var b strings.Builder
	fmt.Fprintf(&b, "여정: 화면 %s/%s · 함수 %s", j.Source, j.File, j.Function)
	if j.Route != "" {
		fmt.Fprintf(&b, " · 화면 주소 %s", j.Route)
	}
	if j.AreaName != "" {
		fmt.Fprintf(&b, " · 업무 영역 %s", j.AreaName)
	}
	b.WriteByte('\n')
	renderNames(&b, j)
	b.WriteString("\n코드 사슬 (들여쓰기 = 호출 깊이):\n")
	for _, s := range tr.Steps {
		fmt.Fprintf(&b, "%s%s [%s] %s — %s/%s", strings.Repeat("  ", s.Level), s.ID, in.flow.Stages[s.ID], s.Label, s.Source, s.Sub)
		if s.Kind == "table" {
			fmt.Fprintf(&b, " (%s)", opLabels[flow.OpKind(s.Op)])
		}
		if s.Repeat {
			b.WriteString(" (위에 나옴)")
		}
		if s.Cut {
			b.WriteString(" (깊이 한도로 여기서 멈춤)")
		}
		b.WriteByte('\n')
	}
	if tr.Truncated {
		b.WriteString("(사슬이 길어 일부만 적음)\n")
	}
	if len(in.flow.Unresolved) > 0 {
		b.WriteString("\n맞는 API 를 찾지 못한 호출 (단계로 쓰지 않음):\n")
		for _, u := range in.flow.Unresolved {
			fmt.Fprintf(&b, "- %s %s — %s\n", u.Node, u.Label, u.Sub)
		}
	}
	if len(in.flow.Branches) > 0 {
		b.WriteString("\n갈래 (코드에서 뽑은 조건, guard = 참이면 거기서 끝남):\n")
		for _, br := range in.flow.Branches {
			fmt.Fprintf(&b, "- %s %s `%s` — %s\n", br.Node, br.Kind, br.Cond, br.Location)
		}
	}
	in.renderCards(&b)
	if len(in.flow.Excerpts) > 0 {
		b.WriteString("\n코드 발췌 (줄 번호| 코드):\n")
		for _, e := range in.flow.Excerpts {
			fmt.Fprintf(&b, "### %s (%s)\n%s", e.Location(), e.Node, e.Text)
		}
	}
	return b.String()
}

// renderNames writes the names people wrote for the journey: the fixed
// business name, or the screen name and button text to name it from.
func renderNames(b *strings.Builder, j flow.JourneyStart) {
	if j.HumanName != "" {
		fmt.Fprintf(b, "업무 일 이름(고정, 코드에 사람이 쓴 이름): %s\n", j.HumanName)
	}
	if j.ScreenName != "" {
		fmt.Fprintf(b, "화면 이름(사람이 쓴 글자): %s\n", j.ScreenName)
	}
	if j.MenuGroup != "" {
		fmt.Fprintf(b, "메뉴 묶음: %s\n", j.MenuGroup)
	}
	var buttons []string
	for _, a := range j.Actions {
		if a.Label != "" {
			buttons = append(buttons, "["+a.Label+"]")
		}
	}
	if len(buttons) > 0 {
		fmt.Fprintf(b, "이 여정을 시작하는 버튼: %s\n", strings.Join(buttons, " "))
	}
}

func (in *journeyInput) renderCards(b *strings.Builder) {
	if len(in.cards) == 0 {
		b.WriteString("\n지식 카드: 없음\n")
		return
	}
	b.WriteString("\n지식 카드:\n")
	for _, c := range in.cards {
		fmt.Fprintf(b, "%s [%s · %s] %s\n", c.ref, labelOr(statusLabels, c.card.Status), labelOr(gradeLabels, c.card.Grade), c.card.Title)
		for _, cl := range c.claims {
			fmt.Fprintf(b, "  - %s\n", clip(cl, 200))
		}
	}
}

func labelOr(m map[string]string, k string) string {
	if v, ok := m[k]; ok {
		return v
	}
	return k
}

// journeyOutput is the model's answer.
type journeyOutput struct {
	Name  string `json:"name"`
	Steps []struct {
		Text     string          `json:"text"`
		Nodes    []string        `json:"nodes"`
		Cards    []string        `json:"cards"`
		Branches []JourneyBranch `json:"branches"`
	} `json:"steps"`
}

// NarrateJourney makes (or re-makes) a journey's narration. The same input
// hash as the stored one sends nothing. Provider errors (disabled, consent,
// budget, refused payload) come back as they are.
func NarrateJourney(ctx context.Context, db *sql.DB, client *egress.Client, journeyID string) (JourneyDetail, error) {
	jf, err := flow.Journey(ctx, db, journeyID, flow.DefaultDepth)
	if err != nil {
		return JourneyDetail{}, err
	}
	in, err := buildJourneyInput(ctx, db, jf)
	if err != nil {
		return JourneyDetail{}, err
	}
	s, err := egress.Load(ctx, db)
	if err != nil {
		return JourneyDetail{}, err
	}
	model := s.Model(JourneyLLMPoint)
	hash := in.hash(model)
	row, err := loadJourneyRow(ctx, db, jf.Start.ID)
	if err != nil {
		return JourneyDetail{}, err
	}
	if row == nil || row.Failed || row.Hash != hash {
		if row, err = in.narrate(ctx, db, client, jf.Start.ID, model, hash, row); err != nil {
			return JourneyDetail{}, err
		}
	}
	return journeyDetail(ctx, db, jf, row, hash)
}

// narrate calls the model (one retry when the answer is not the schema),
// checks the answer, stores the row and the check log. An answer that fails
// the schema twice or keeps no step is stored as a failed try (prev, the
// last row, keeps its narration); provider errors store nothing.
func (in *journeyInput) narrate(ctx context.Context, db *sql.DB, client *egress.Client, journeyID, model, hash string, prev *journeyRow) (*journeyRow, error) {
	req := egress.Request{Request: llm.Request{Point: JourneyLLMPoint, System: journeySystemFor(in.lang), User: in.text, JSON: true, MaxTokens: 3000}}
	var callIDs []string
	var out journeyOutput
	for attempt := 0; ; attempt++ {
		res, err := client.Complete(ctx, req)
		if res.Call.ID != "" {
			callIDs = append(callIDs, res.Call.ID)
		}
		if err != nil {
			return nil, err
		}
		var perr error
		if out, perr = llm.DecodeJSON[journeyOutput](res.Text); perr == nil && len(out.Steps) > 0 {
			break
		}
		if attempt == 1 {
			err := fmt.Errorf("journey %s: %w", journeyID, errSchema)
			return nil, errors.Join(err, saveJourneyFailed(ctx, db, journeyID, hash, model, callIDs, prev, errSchema.Error()))
		}
		req.User = in.text + "\n\nThe previous output did not match the schema (no steps, or not JSON). Output again only one object of the given JSON schema."
	}
	result, logs := in.check(out)
	if err := verify.Record(ctx, db, callIDs[len(callIDs)-1], logs); err != nil {
		return nil, err
	}
	if result.Kept == 0 {
		return nil, errors.Join(ErrNoSteps, saveJourneyFailed(ctx, db, journeyID, hash, model, callIDs, prev, ErrNoSteps.Error()))
	}
	result.GeneratedAt, result.Commit = id.Now(), in.flow.Commit
	row := &journeyRow{Hash: hash, Model: model, CallIDs: callIDs, Result: result}
	return row, saveJourneyRow(ctx, db, journeyID, *row)
}
