package narrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

// 겹친 기능 이름: 여러 기능이 함께 쓰는 표(서류 API 스무 개가 모두 쓰는 수금상세)가 그 기능들에 같은
// 이름을 붙인다. 모델 이름(많이 쓰는 기능, feature_names.go)이 없는 그런 기능만 같은 이름끼리 한 번에
// 보내 저마다 다른 업무 이름을 받는다. 많이 쓰는 기능의 이름은 건드리지 않는다 — 질문이 그 이름으로
// 기능을 찾는다. 입력 해시로 narrate_outputs 에 따로 캐시한다(같은 입력은 다시 보내지 않음).
const (
	FeatureSharedNamesTarget        = "features-shared"
	FeatureSharedNamesPromptVersion = "feature-shared-names-1"
	// sharedNamesBatch: features per call, the ones of one name in one call.
	sharedNamesBatch = 80
)

const sharedNamesSystem = `Speak only from the given feature list and its evidence.
Each feature was grouped automatically from code: the server APIs of one resource, the tables they read or write, and the screens (buttons, journeys) that call them.
The features of one current name share it only because one table all of them use named them alike: they do different things.
Task: give each feature its own business name that the people who use the product would say and that tells it apart from the others of its current name (which document, which step, which setting), and one line saying what it does for them.
- features[].id: the id of the input (F1 …). Never use an id that is not in the input. Answer once for every feature.
- name: {name_examples}, {name_limit}. Never the same name for two features, never only the current name. Use the business words of the evidence (table names, screen words, the API path's meaning); do not copy code tokens. Leave it empty when the evidence does not tell.
- line: {line_style}. Say what a person does or gets, not how the code works. No code identifiers.
{language}
Output: one object of the JSON schema below.
Schema: {"features":[{"id":"F1","name":"…","line":"…"}]}`

var sharedNamesFrags = []string{
	"name_examples", `e.g. "Medical certificate", "Claim retry"`, `예 "진단서 출력", "재청구"`,
	"name_limit", "at most 24 characters", "12자 이내",
	"line_style", "plain, at most 120 characters", "해요체 한 문장, 60자 이내",
}

// sharedTargets are the features without a model name whose name another
// feature has too, those of one name together, in batches.
func sharedTargets(list []flow.Feature) [][]int {
	byName := map[string][]int{}
	for i, f := range list {
		byName[f.Name] = append(byName[f.Name], i)
	}
	done := map[string]bool{}
	var batches [][]int
	var cur []int
	for _, f := range list {
		if done[f.Name] || len(byName[f.Name]) < 2 {
			continue
		}
		done[f.Name] = true
		var g []int
		for _, j := range byName[f.Name] {
			if list[j].NameBy != "ai" {
				g = append(g, j)
			}
		}
		if len(g) == 0 {
			continue
		}
		if len(cur) > 0 && len(cur)+len(g) > sharedNamesBatch {
			batches, cur = append(batches, cur), nil
		}
		cur = append(cur, g...)
	}
	if len(cur) > 0 {
		batches = append(batches, cur)
	}
	return batches
}

// nameStage is one model pass naming the features a code-read name does not
// tell apart or tell in business words; each is stored under its own target
// with the hash of its input (the same input is not sent again).
type nameStage struct {
	target, version, system, header string
	frags                           []string
	targets                         func([]flow.Feature) [][]int
}

var sharedStage = nameStage{target: FeatureSharedNamesTarget, version: FeatureSharedNamesPromptVersion, system: sharedNamesSystem,
	header: "이름이 겹친 업무 기능 (id · 코드 자원 · 지금 이름):\n", frags: sharedNamesFrags, targets: sharedTargets}

type sharedNamesInput struct {
	lang    outlang.Lang
	refs    map[string]string // F1 → feature id
	batches []string          // the user text of each call
}

func (st nameStage) hash(in sharedNamesInput, model string) string {
	sum := sha256.Sum256([]byte(strings.Join(append([]string{st.version, string(AreaDraftPoint), model, string(in.lang),
		in.lang.Fill(st.system, st.frags...)}, in.batches...), "\x00")))
	return hex.EncodeToString(sum[:])
}

func (st nameStage) input(lang outlang.Lang, list []flow.Feature) sharedNamesInput {
	in := sharedNamesInput{lang: lang, refs: map[string]string{}}
	n := 0
	for _, batch := range st.targets(list) {
		var b strings.Builder
		b.WriteString(st.header)
		for _, i := range batch {
			n++
			ref := fmt.Sprintf("F%d", n)
			in.refs[ref] = list[i].ID
			writeFeatureEvidence(&b, ref, list[i])
		}
		in.batches = append(in.batches, b.String())
	}
	return in
}

// NameSharedFeatures asks the model for names of the features that share
// one (the same input is not sent again: the stored result comes back).
func NameSharedFeatures(ctx context.Context, db *sql.DB, client *egress.Client, list []flow.Feature) (map[string]FeatureName, error) {
	return sharedStage.run(ctx, db, client, list)
}

func (st nameStage) run(ctx context.Context, db *sql.DB, client *egress.Client, list []flow.Feature) (map[string]FeatureName, error) {
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return nil, err
	}
	in := st.input(lang, list)
	s, err := egress.Load(ctx, db)
	if err != nil {
		return nil, err
	}
	model := s.Model(AreaDraftPoint)
	hash := st.hash(in, model)
	prev, prevHash, err := st.load(ctx, db)
	if err != nil || (prev != nil && prevHash == hash) || len(in.batches) == 0 {
		return prev, err
	}
	names := map[string]FeatureName{}
	var callIDs []string
	for _, text := range in.batches {
		calls, err := st.nameBatch(ctx, client, lang, text, in.refs, names)
		callIDs = append(callIDs, calls...)
		if err != nil {
			return nil, err
		}
	}
	fn := FeatureNames{GeneratedAt: id.Now(), Model: model, Names: names}
	return names, saveNamesAt(ctx, db, st.target, hash, model, callIDs, fn)
}

// NameSharedFeaturesNow names the features sharing a name in the list with
// the most used features' model names laid over, then the features named
// only by their path word (NamePathFeatures).
func NameSharedFeaturesNow(ctx context.Context, db *sql.DB, client *egress.Client) (map[string]FeatureName, error) {
	list, _, err := featuresNamed(ctx, db)
	if err != nil {
		return nil, err
	}
	shared, err := NameSharedFeatures(ctx, db, client, list)
	if err != nil {
		return nil, err
	}
	layNames(list, shared)
	if _, err := NamePathFeatures(ctx, db, client, list); err != nil {
		return shared, err
	}
	return shared, nil
}

// layNames puts model names over the features not named by the model yet.
func layNames(list []flow.Feature, names map[string]FeatureName) {
	for i := range list {
		if n, ok := names[list[i].ID]; ok && list[i].NameBy != "ai" {
			layName(&list[i], n)
		}
	}
}

// layName puts a model name over the feature's. The business name of its
// tables or screens it replaces (「문자」 under 「문자·카톡 발송」) stays a
// word people search it by: a question saying it still names the feature.
// A path word put in plain words (채널 of /channels) is no such name.
func layName(f *flow.Feature, n FeatureName) {
	if (f.NameBy == "table" || f.NameBy == "screen") && f.Name != n.Name && !slices.Contains(f.Aliases, f.Name) {
		f.Aliases = append(slices.Clip(f.Aliases), f.Name)
	}
	f.Name, f.Named, f.NameBy, f.Line = n.Name, true, "ai", n.Line
}

// nameBatch asks for one batch's names (once more when the answer
// misses the schema) and adds them to names.
func (st nameStage) nameBatch(ctx context.Context, client *egress.Client, lang outlang.Lang, text string, refs map[string]string,
	names map[string]FeatureName) ([]string, error) {
	req := egress.Request{Request: llm.Request{Point: AreaDraftPoint, System: lang.Fill(st.system, st.frags...), User: text,
		JSON: true, MaxTokens: featureNamesMaxTokens}}
	var callIDs []string
	for attempt := 0; ; attempt++ {
		res, err := client.Complete(ctx, req)
		if res.Call.ID != "" {
			callIDs = append(callIDs, res.Call.ID)
		}
		if err != nil {
			return callIDs, err
		}
		out, perr := llm.DecodeJSON[featureNamesOutput](res.Text)
		if perr == nil && len(out.Features) > 0 {
			for _, f := range out.Features {
				fid, ok := refs[f.ID]
				name := strings.TrimSpace(f.Name)
				if !ok || name == "" || utf8.RuneCountInString(name) > featureNameRunes*2 {
					continue
				}
				names[fid] = FeatureName{Name: name, Line: clipLine(strings.TrimSpace(f.Line), featureLineRunes*2)}
			}
			return callIDs, nil
		}
		if attempt == 1 {
			return callIDs, fmt.Errorf("%s: %w", st.target, errSchema)
		}
		req.User = text + "\n\n이전 출력이 스키마에 맞지 않았다(features 가 없거나 JSON 이 아님). 지시한 JSON 스키마의 객체 하나만 다시 출력하라."
	}
}

func loadSharedNames(ctx context.Context, db *sql.DB) (map[string]FeatureName, error) {
	names, _, err := sharedStage.load(ctx, db)
	return names, err
}

func (st nameStage) load(ctx context.Context, db *sql.DB) (map[string]FeatureName, string, error) {
	var hash, result string
	err := db.QueryRowContext(ctx, `SELECT input_hash, result_json FROM narrate_outputs WHERE point = ? AND target_id = ? AND state = 'done'`,
		string(AreaDraftPoint), st.target).Scan(&hash, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", st.target, err)
	}
	var fn FeatureNames
	if err := json.Unmarshal([]byte(result), &fn); err != nil {
		return nil, "", fmt.Errorf("%s: %w", st.target, err)
	}
	return fn.Names, hash, nil
}
