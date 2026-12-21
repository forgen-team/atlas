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

// 업무 기능 이름(재설계 시안 v2): 코드에서 묶은 기능(자원 · API · 표 · 화면 여정)마다 사람이 부르는
// 업무 이름과 무슨 일을 하는지 한 줄. 표 이름·화면 말에서 고른 이름(flow.Features)은 근거가 약할 때가
// 있어 모델이 근거 목록만 보고 고친다. 업무 영역 초안(L10)과 같은 지점·같은 통로(egress)를 쓰고,
// 입력 해시로 narrate_outputs 에 캐시한다(같은 입력은 다시 보내지 않음).
const (
	FeatureNamesTarget        = "features"
	FeatureNamesPromptVersion = "feature-names-1"
	featureNamesMax           = 60 // features sent (most used first)
	featureNameRunes          = 12
	featureLineRunes          = 60
	featureNamesMaxTokens     = 6000
)

// FeatureName is the model's name and line for one feature.
type FeatureName struct {
	Name string `json:"name"`
	Line string `json:"line,omitempty"`
}

// FeatureNames is the stored result.
type FeatureNames struct {
	GeneratedAt string                 `json:"generatedAt"`
	Model       string                 `json:"model"`
	Names       map[string]FeatureName `json:"names"` // feature id → name
}

const featureNamesSystem = `Speak only from the given feature list and its evidence.
Each feature was grouped automatically from code: the server APIs of one resource, the tables they read or write, and the screens (buttons, journeys) that call them.
Task: give each feature the business name the people who use the product would say, and one line saying what it does for them.
- features[].id: the id of the input (F1 …). Never use an id that is not in the input. Answer once for every feature.
- name: {name_examples}, {name_limit}. Use the business words of the evidence (table names, screen words); do not copy code tokens (order, cms …). Leave it empty when the evidence does not tell.
- line: {line_style}. Say what a person does or gets, not how the code works. No code identifiers.
{language}
Output: one object of the JSON schema below.
Schema: {"features":[{"id":"F1","name":"…","line":"…"}]}`

var featureNamesFrags = []string{
	"name_examples", `e.g. "Checkout", "Bookings", "Refunds"`, `예 "결제", "주문", "환불"`,
	"name_limit", "at most 24 characters", "12자 이내",
	"line_style", "plain, at most 120 characters", "해요체 한 문장, 60자 이내",
}

type featureNamesInput struct {
	lang outlang.Lang
	refs map[string]string // F1 → feature id
	text string
}

func (in featureNamesInput) hash(model string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{FeatureNamesPromptVersion, string(AreaDraftPoint), model, string(in.lang),
		in.lang.Fill(featureNamesSystem, featureNamesFrags...), in.text}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func buildFeatureNamesInput(lang outlang.Lang, list []flow.Feature) featureNamesInput {
	in := featureNamesInput{lang: lang, refs: map[string]string{}}
	var b strings.Builder
	b.WriteString("업무 기능 후보 (id · 코드 자원 · 지금 이름):\n")
	for i, f := range list[:min(len(list), featureNamesMax)] {
		ref := fmt.Sprintf("F%d", i+1)
		in.refs[ref] = f.ID
		writeFeatureEvidence(&b, ref, f)
	}
	in.text = b.String()
	return in
}

func writeFeatureEvidence(b *strings.Builder, ref string, f flow.Feature) {
	fmt.Fprintf(b, "%s · %s · %s\n", ref, f.ID, f.Name)
	var apis []string
	for _, r := range f.Routes[:min(len(f.Routes), 5)] {
		apis = append(apis, r.Label)
	}
	fmt.Fprintf(b, "  API: %s\n", strings.Join(apis, ", "))
	var tables []string
	for _, t := range f.Tables[:min(len(f.Tables), 6)] {
		if t.Write {
			tables = append(tables, t.Name+"(씀)")
		} else {
			tables = append(tables, t.Name)
		}
	}
	if len(tables) > 0 {
		fmt.Fprintf(b, "  표: %s\n", strings.Join(tables, ", "))
	}
	var screens []string
	for _, j := range f.Journeys[:min(len(f.Journeys), 5)] {
		s := j.Name
		if j.Screen != "" && !strings.Contains(s, j.Screen) {
			s = j.Screen + " › " + s
		}
		screens = append(screens, s)
	}
	if len(screens) > 0 {
		fmt.Fprintf(b, "  화면: %s\n", strings.Join(screens, " / "))
	}
	if len(f.Words) > 0 {
		fmt.Fprintf(b, "  화면 낱말: %s\n", strings.Join(f.Words, ", "))
	}
}

type featureNamesOutput struct {
	Features []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Line string `json:"line"`
	} `json:"features"`
}

// NameFeatures asks the model for the features' business names (the same
// input is not sent again: the stored result comes back).
func NameFeatures(ctx context.Context, db *sql.DB, client *egress.Client, list []flow.Feature) (FeatureNames, error) {
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return FeatureNames{}, err
	}
	in := buildFeatureNamesInput(lang, list)
	s, err := egress.Load(ctx, db)
	if err != nil {
		return FeatureNames{}, err
	}
	model := s.Model(AreaDraftPoint)
	hash := in.hash(model)
	if prev, prevHash, err := loadFeatureNames(ctx, db); err != nil || (prev != nil && prevHash == hash) {
		if prev != nil {
			return *prev, err
		}
		return FeatureNames{}, err
	}
	req := egress.Request{Request: llm.Request{Point: AreaDraftPoint, System: lang.Fill(featureNamesSystem, featureNamesFrags...), User: in.text, JSON: true, MaxTokens: featureNamesMaxTokens}}
	var callIDs []string
	for attempt := 0; ; attempt++ {
		res, err := client.Complete(ctx, req)
		if res.Call.ID != "" {
			callIDs = append(callIDs, res.Call.ID)
		}
		if err != nil {
			return FeatureNames{}, err
		}
		out, perr := llm.DecodeJSON[featureNamesOutput](res.Text)
		if perr == nil && len(out.Features) > 0 {
			fn := FeatureNames{GeneratedAt: id.Now(), Model: model, Names: map[string]FeatureName{}}
			for _, f := range out.Features {
				fid, ok := in.refs[f.ID]
				name := strings.TrimSpace(f.Name)
				if !ok || name == "" || utf8.RuneCountInString(name) > featureNameRunes*2 {
					continue
				}
				fn.Names[fid] = FeatureName{Name: name, Line: clipLine(strings.TrimSpace(f.Line), featureLineRunes*2)}
			}
			return fn, saveFeatureNames(ctx, db, hash, model, callIDs, fn)
		}
		if attempt == 1 {
			return FeatureNames{}, fmt.Errorf("feature names: %w", errSchema)
		}
		req.User = in.text + "\n\n이전 출력이 스키마에 맞지 않았다(features 가 없거나 JSON 이 아님). 지시한 JSON 스키마의 객체 하나만 다시 출력하라."
	}
}

func clipLine(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// LoadFeatureNames is the stored result (empty when none was made). It sends nothing.
func LoadFeatureNames(ctx context.Context, db *sql.DB) (FeatureNames, error) {
	fn, _, err := loadFeatureNames(ctx, db)
	if err != nil || fn == nil {
		return FeatureNames{Names: map[string]FeatureName{}}, err
	}
	return *fn, nil
}

func loadFeatureNames(ctx context.Context, db *sql.DB) (*FeatureNames, string, error) {
	var hash, result string
	err := db.QueryRowContext(ctx, `SELECT input_hash, result_json FROM narrate_outputs WHERE point = ? AND target_id = ? AND state = 'done'`,
		string(AreaDraftPoint), FeatureNamesTarget).Scan(&hash, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("feature names: %w", err)
	}
	var fn FeatureNames
	if err := json.Unmarshal([]byte(result), &fn); err != nil {
		return nil, "", fmt.Errorf("feature names: %w", err)
	}
	if fn.Names == nil {
		fn.Names = map[string]FeatureName{}
	}
	return &fn, hash, nil
}

func saveFeatureNames(ctx context.Context, db *sql.DB, hash, model string, callIDs []string, fn FeatureNames) error {
	return saveNamesAt(ctx, db, FeatureNamesTarget, hash, model, callIDs, fn)
}

func saveNamesAt(ctx context.Context, db *sql.DB, target, hash, model string, callIDs []string, fn FeatureNames) error {
	calls, err := json.Marshal(nonNilList(callIDs))
	if err != nil {
		return err
	}
	result, err := json.Marshal(fn)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO narrate_outputs (point, target_id, input_hash, model, state, result_json, call_ids_json, kept, updated_at)
		VALUES (?, ?, ?, ?, 'done', ?, ?, ?, ?) ON CONFLICT (point, target_id) DO UPDATE SET input_hash = excluded.input_hash, model = excluded.model,
		state = 'done', result_json = excluded.result_json, call_ids_json = excluded.call_ids_json, kept = excluded.kept, error = NULL, updated_at = excluded.updated_at`,
		string(AreaDraftPoint), target, hash, model, string(result), string(calls), len(fn.Names), id.Now())
	if err != nil {
		return fmt.Errorf("save feature names: %w", err)
	}
	return nil
}

// Features are the workspace's business features with the stored model
// names laid over the names read from tables and screens.
func Features(ctx context.Context, db *sql.DB) ([]flow.Feature, FeatureNames, error) {
	out, fn, err := featuresNamed(ctx, db)
	if err != nil {
		return nil, fn, err
	}
	shared, err := loadSharedNames(ctx, db)
	if err != nil {
		return nil, fn, err
	}
	layNames(out, shared)
	byPath, _, err := pathStage.load(ctx, db)
	if err != nil {
		return nil, fn, err
	}
	for i := range out {
		// a path or screen word name only: a feature named from its tables since keeps that
		if n, ok := byPath[out[i].ID]; ok && (out[i].NameBy == "path" || out[i].NameBy == "screen") {
			layName(&out[i], n)
		}
	}
	flow.DistinctNames(out)
	return out, fn, nil
}

// featuresNamed are the features with the stored model names (of the most
// used) laid over the names read from tables and screens.
func featuresNamed(ctx context.Context, db *sql.DB) ([]flow.Feature, FeatureNames, error) {
	list, err := featuresRaw(ctx, db)
	if err != nil {
		return nil, FeatureNames{}, err
	}
	fn, err := LoadFeatureNames(ctx, db)
	if err != nil {
		return nil, fn, err
	}
	out := make([]flow.Feature, len(list))
	copy(out, list)
	for i := range out {
		if n, ok := fn.Names[out[i].ID]; ok {
			layName(&out[i], n)
		}
	}
	return out, fn, nil
}

// featuresRaw are the features named from code only (journey names included).
func featuresRaw(ctx context.Context, db *sql.DB) ([]flow.Feature, error) {
	rows, err := loadJourneyRows(ctx, db, "")
	if err != nil {
		return nil, err
	}
	starts, err := flow.Journeys(ctx, db, flow.JourneyFilter{})
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, j := range starts {
		if s := summarize(j, rows[j.ID]); s.Named {
			names[j.ID] = s.Name
		}
	}
	return flow.Features(ctx, db, names)
}

// NameFeaturesNow names the features from code (the model reads the code-named list).
func NameFeaturesNow(ctx context.Context, db *sql.DB, client *egress.Client) (FeatureNames, error) {
	list, err := featuresRaw(ctx, db)
	if err != nil {
		return FeatureNames{}, err
	}
	return NameFeatures(ctx, db, client, list)
}
