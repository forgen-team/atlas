package narrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

// 업무 묶음: 기능 목록을 사람이 부르는 큰 일 6~10개로 나눈다. 모델은 기능 이름·영역·쓰는 표·화면만 보고
// 묶음마다 이름·한 줄·업무 흐름 순서를 낸다. 순서는 flow.OrderGroup 이 코드(쓴 표를 읽는 기능은 뒤)로
// 다시 맞춘다. 결과는 기능 이름처럼 narrate_outputs 에 입력 해시로 캐시하고, 사람이 고친 이름·옮긴
// 기능은 settings 에 따로 두어 다시 만들어도 남는다.
const (
	FeatureGroupsTarget        = "feature-groups"
	FeatureGroupsPromptVersion = "feature-groups-1"
	featureGroupsMaxTokens     = 12000
	featureGroupNameRunes      = 16
	featureGroupLineRunes      = 60
	featureGroupsMin           = 6
	featureGroupsMax           = 10
	// KeyFeatureGroupEdits is the settings key of people's edits (names, moves).
	KeyFeatureGroupEdits = "features.groups.edits"
)

// FeatureGroupsDraft is the model's grouping as stored.
type FeatureGroupsDraft struct {
	GeneratedAt string       `json:"generatedAt"`
	Model       string       `json:"model"`
	Groups      []draftGroup `json:"groups"`
}

type draftGroup struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Line  string   `json:"line"`
	Order []string `json:"order"` // feature ids in work order
	Other []string `json:"other"` // feature ids with no place in the order
}

// FeatureGroupEdits are what people changed: group names and features moved.
type FeatureGroupEdits struct {
	Names map[string]string `json:"names"` // group id → name
	Moves map[string]string `json:"moves"` // feature id → group id
}

const featureGroupsSystem = `Speak only from the given feature list.
Each feature is one business function found in code: its name, one line, the code area it lives in, the tables it writes and the screens that call it.
Task: put the features into {count} business groups the people who use the product would name (e.g. {group_examples}).
- Every feature id (F1 …) goes into exactly one group. Never use an id that is not in the input.
- Merge small code areas into the nearest group; do not make a group per code area.
- name: {name_limit}, business words, no code tokens. line: {line_style}, what the group is for people.
- order: the group's features in the order the work happens (e.g. {order_example}). Put a feature in order only when its place in the work is clear from its name, line, tables or screens.
- other: the group's features whose place in the work order is not clear.
{language}
Output: one object of the JSON schema below.
Schema: {"groups":[{"name":"…","line":"…","order":["F3","F1"],"other":["F7"]}]}`

var featureGroupsFrags = []string{
	"count", "6 to 10", "6~10개",
	"group_examples", `"Sign-up and login", "Orders and payment", "Settings"`, `"가입·로그인", "주문·결제", "설정"`,
	"order_example", "sign up → place an order → pay → refund", "가입 → 주문 → 결제 → 환불",
	"name_limit", "at most 24 characters", "12자 이내",
	"line_style", "plain, at most 120 characters", "해요체 한 문장, 60자 이내",
}

type featureGroupsInput struct {
	lang outlang.Lang
	refs map[string]string // F1 → feature id
	text string
}

func (in featureGroupsInput) hash(model string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{FeatureGroupsPromptVersion, string(AreaDraftPoint), model, string(in.lang),
		in.lang.Fill(featureGroupsSystem, featureGroupsFrags...), in.text}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func buildFeatureGroupsInput(lang outlang.Lang, list []flow.Feature) featureGroupsInput {
	in := featureGroupsInput{lang: lang, refs: map[string]string{}}
	var b strings.Builder
	b.WriteString("업무 기능 (id · 이름 · 코드 영역 · 한 줄 / 씀: 표 / 화면):\n")
	for i, f := range list {
		ref := fmt.Sprintf("F%d", i+1)
		in.refs[ref] = f.ID
		area := f.AreaName
		if area == "" {
			area = "-"
		}
		fmt.Fprintf(&b, "%s · %s · %s · %s\n", ref, f.Name, area, f.Line)
		var w []string
		for _, t := range f.Tables {
			if t.Write && len(w) < 4 {
				w = append(w, t.Name)
			}
		}
		var screens []string
		for _, j := range f.Journeys[:min(len(f.Journeys), 3)] {
			if j.Screen != "" {
				screens = append(screens, j.Screen)
			} else {
				screens = append(screens, j.Name)
			}
		}
		if len(w) > 0 || len(screens) > 0 {
			fmt.Fprintf(&b, "  씀: %s / 화면: %s\n", strings.Join(w, ", "), strings.Join(screens, ", "))
		}
	}
	in.text = b.String()
	return in
}

type featureGroupsOutput struct {
	Groups []struct {
		Name  string   `json:"name"`
		Line  string   `json:"line"`
		Order []string `json:"order"`
		Other []string `json:"other"`
	} `json:"groups"`
}

// GroupFeatures asks the model for the business groups (the same input is not
// sent again: the stored result comes back).
func GroupFeatures(ctx context.Context, db *sql.DB, client *egress.Client, list []flow.Feature) (FeatureGroupsDraft, error) {
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return FeatureGroupsDraft{}, err
	}
	in := buildFeatureGroupsInput(lang, list)
	s, err := egress.Load(ctx, db)
	if err != nil {
		return FeatureGroupsDraft{}, err
	}
	model := s.Model(AreaDraftPoint)
	hash := in.hash(model)
	if prev, prevHash, err := loadFeatureGroups(ctx, db); err != nil || (prev != nil && prevHash == hash) {
		if prev != nil {
			return *prev, err
		}
		return FeatureGroupsDraft{}, err
	}
	req := egress.Request{Request: llm.Request{Point: AreaDraftPoint, System: lang.Fill(featureGroupsSystem, featureGroupsFrags...), User: in.text, JSON: true, MaxTokens: featureGroupsMaxTokens}}
	var callIDs []string
	for attempt := 0; ; attempt++ {
		res, err := client.Complete(ctx, req)
		if res.Call.ID != "" {
			callIDs = append(callIDs, res.Call.ID)
		}
		if err != nil {
			return FeatureGroupsDraft{}, err
		}
		out, perr := llm.DecodeJSON[featureGroupsOutput](res.Text)
		if perr == nil && len(out.Groups) >= featureGroupsMin-2 && len(out.Groups) <= featureGroupsMax+2 {
			d := groupsFromOutput(out, in.refs, list)
			d.GeneratedAt, d.Model = id.Now(), model
			return d, saveFeatureGroups(ctx, db, hash, model, callIDs, d)
		}
		if attempt == 1 {
			return FeatureGroupsDraft{}, fmt.Errorf("feature groups: %w", errSchema)
		}
		req.User = in.text + "\n\n이전 출력이 스키마에 맞지 않았다(groups 가 6~10개가 아니거나 JSON 이 아님). 지시한 JSON 스키마의 객체 하나만 다시 출력하라."
	}
}

// groupsFromOutput keeps each feature once (first group wins) and puts the
// ones the model left out into the group most features of their area went to.
func groupsFromOutput(out featureGroupsOutput, refs map[string]string, list []flow.Feature) FeatureGroupsDraft {
	var d FeatureGroupsDraft
	seen := map[string]bool{}
	take := func(ref string) (string, bool) {
		fid, ok := refs[strings.TrimSpace(ref)]
		if !ok || seen[fid] {
			return "", false
		}
		seen[fid] = true
		return fid, true
	}
	for _, g := range out.Groups {
		name := strings.TrimSpace(g.Name)
		if name == "" || utf8.RuneCountInString(name) > featureGroupNameRunes*2 {
			continue
		}
		dg := draftGroup{ID: fmt.Sprintf("g%d", len(d.Groups)+1), Name: name, Line: clipLine(strings.TrimSpace(g.Line), featureGroupLineRunes*2), Order: []string{}, Other: []string{}}
		for _, r := range g.Order {
			if fid, ok := take(r); ok {
				dg.Order = append(dg.Order, fid)
			}
		}
		for _, r := range g.Other {
			if fid, ok := take(r); ok {
				dg.Other = append(dg.Other, fid)
			}
		}
		d.Groups = append(d.Groups, dg)
	}
	if len(d.Groups) == 0 {
		return d
	}
	area := map[string]string{}
	for _, f := range list {
		area[f.ID] = f.AreaName
	}
	for _, f := range list {
		if seen[f.ID] {
			continue
		}
		best, n := len(d.Groups)-1, 0
		for gi, g := range d.Groups {
			c := 0
			for _, fid := range append(append([]string{}, g.Order...), g.Other...) {
				if area[fid] == f.AreaName {
					c++
				}
			}
			if c > n {
				best, n = gi, c
			}
		}
		d.Groups[best].Other = append(d.Groups[best].Other, f.ID)
	}
	return d
}

func loadFeatureGroups(ctx context.Context, db *sql.DB) (*FeatureGroupsDraft, string, error) {
	var hash, result string
	err := db.QueryRowContext(ctx, `SELECT input_hash, result_json FROM narrate_outputs WHERE point = ? AND target_id = ? AND state = 'done'`,
		string(AreaDraftPoint), FeatureGroupsTarget).Scan(&hash, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("feature groups: %w", err)
	}
	var d FeatureGroupsDraft
	if err := json.Unmarshal([]byte(result), &d); err != nil {
		return nil, "", fmt.Errorf("feature groups: %w", err)
	}
	return &d, hash, nil
}

func saveFeatureGroups(ctx context.Context, db *sql.DB, hash, model string, callIDs []string, d FeatureGroupsDraft) error {
	calls, err := json.Marshal(nonNilList(callIDs))
	if err != nil {
		return err
	}
	result, err := json.Marshal(d)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO narrate_outputs (point, target_id, input_hash, model, state, result_json, call_ids_json, kept, updated_at)
		VALUES (?, ?, ?, ?, 'done', ?, ?, ?, ?) ON CONFLICT (point, target_id) DO UPDATE SET input_hash = excluded.input_hash, model = excluded.model,
		state = 'done', result_json = excluded.result_json, call_ids_json = excluded.call_ids_json, kept = excluded.kept, error = NULL, updated_at = excluded.updated_at`,
		string(AreaDraftPoint), FeatureGroupsTarget, hash, model, string(result), string(calls), len(d.Groups), id.Now())
	if err != nil {
		return fmt.Errorf("save feature groups: %w", err)
	}
	return nil
}

// LoadFeatureGroupEdits are people's edits (empty when none).
func LoadFeatureGroupEdits(ctx context.Context, db *sql.DB) (FeatureGroupEdits, error) {
	e := FeatureGroupEdits{Names: map[string]string{}, Moves: map[string]string{}}
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, KeyFeatureGroupEdits).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return e, nil
	}
	if err != nil {
		return e, fmt.Errorf("feature group edits: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		return e, fmt.Errorf("feature group edits: %w", err)
	}
	if e.Names == nil {
		e.Names = map[string]string{}
	}
	if e.Moves == nil {
		e.Moves = map[string]string{}
	}
	return e, nil
}

func saveFeatureGroupEdits(ctx context.Context, db *sql.DB, e FeatureGroupEdits) error {
	raw, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, KeyFeatureGroupEdits, string(raw))
	if err != nil {
		return fmt.Errorf("save feature group edits: %w", err)
	}
	return nil
}

// ErrNoGroup is a group id that is not in the current grouping.
var ErrNoGroup = errors.New("no such feature group")

// RenameFeatureGroup sets a group's name ("" puts the model's name back).
func RenameFeatureGroup(ctx context.Context, db *sql.DB, group, name string) error {
	if err := hasGroup(ctx, db, group); err != nil {
		return err
	}
	e, err := LoadFeatureGroupEdits(ctx, db)
	if err != nil {
		return err
	}
	if name = strings.TrimSpace(name); name == "" {
		delete(e.Names, group)
	} else {
		e.Names[group] = name
	}
	return saveFeatureGroupEdits(ctx, db, e)
}

// MoveFeature puts a feature into another group (it lands in the group's "other" part).
func MoveFeature(ctx context.Context, db *sql.DB, feature, group string) error {
	if err := hasGroup(ctx, db, group); err != nil {
		return err
	}
	e, err := LoadFeatureGroupEdits(ctx, db)
	if err != nil {
		return err
	}
	e.Moves[feature] = group
	return saveFeatureGroupEdits(ctx, db, e)
}

func hasGroup(ctx context.Context, db *sql.DB, group string) error {
	d, _, err := loadFeatureGroups(ctx, db)
	if err != nil {
		return err
	}
	if d != nil {
		for _, g := range d.Groups {
			if g.ID == group {
				return nil
			}
		}
	}
	return ErrNoGroup
}

// FeatureGroups are the stored groups with people's edits laid over and each
// group's work order checked against the code. nil when none were made.
func FeatureGroups(ctx context.Context, db *sql.DB, list []flow.Feature) ([]flow.FeatureGroup, string, error) {
	d, _, err := loadFeatureGroups(ctx, db)
	if err != nil || d == nil {
		return nil, "", err
	}
	e, err := LoadFeatureGroupEdits(ctx, db)
	if err != nil {
		return nil, "", err
	}
	return applyGroups(*d, e, list), d.GeneratedAt, nil
}

func applyGroups(d FeatureGroupsDraft, e FeatureGroupEdits, list []flow.Feature) []flow.FeatureGroup {
	byID := make(map[string]flow.Feature, len(list))
	for _, f := range list {
		byID[f.ID] = f
	}
	ids := map[string]bool{}
	for _, g := range d.Groups {
		ids[g.ID] = true
	}
	moved := func(fid, gid string) bool {
		to, ok := e.Moves[fid]
		return ok && ids[to] && to != gid
	}
	placed := map[string]bool{}
	out := make([]flow.FeatureGroup, 0, len(d.Groups))
	for _, g := range d.Groups {
		fg := flow.FeatureGroup{ID: g.ID, Name: g.Name, Line: g.Line, Other: []string{}}
		if n, ok := e.Names[g.ID]; ok {
			fg.Name, fg.Renamed = n, true
		}
		var order []string
		for _, fid := range g.Order {
			if _, ok := byID[fid]; ok && !moved(fid, g.ID) {
				order = append(order, fid)
				placed[fid] = true
			}
		}
		fg.Steps = flow.OrderGroup(order, byID)
		for _, fid := range g.Other {
			if _, ok := byID[fid]; ok && !moved(fid, g.ID) {
				fg.Other = append(fg.Other, fid)
				placed[fid] = true
			}
		}
		out = append(out, fg)
	}
	// moved in, and features found after the grouping was made: "other" of their group
	for gi := range out {
		for _, f := range list {
			if to, ok := e.Moves[f.ID]; ok && to == out[gi].ID && !placed[f.ID] {
				out[gi].Other = append(out[gi].Other, f.ID)
				placed[f.ID] = true
			}
		}
	}
	if len(out) > 0 {
		for _, f := range list {
			if !placed[f.ID] {
				out[len(out)-1].Other = append(out[len(out)-1].Other, f.ID)
			}
		}
	}
	return out
}

// GroupFeaturesNow groups the features as the list shows them (model names included).
func GroupFeaturesNow(ctx context.Context, db *sql.DB, client *egress.Client) (FeatureGroupsDraft, error) {
	list, _, err := Features(ctx, db)
	if err != nil {
		return FeatureGroupsDraft{}, err
	}
	return GroupFeatures(ctx, db, client, list)
}
