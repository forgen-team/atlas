package narrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

// Feature explanation (L12): one explanation per feature (a business-named
// set of APIs and screens), in the shape people ask about it — what it does,
// who uses it when, its rules and limits, what stops it — written from the
// explanations of its journeys (L9). A journey explains one screen action
// (저장, 되돌리기); a question asks about the feature.
const (
	FeaturePoint         = llm.L12
	FeaturePromptVersion = "feature-1"

	featureJourneyMax  = 12  // API journeys sent, main API ones first (more makes every stored explanation stale)
	featureLogicMax    = 16  // journeys sent with the screen-logic ones after them
	featureStepMax     = 6   // steps sent per journey
	featureBranchMax   = 4   // branches sent per step
	featureRouteMax    = 12  // API labels sent
	featureTableMax    = 8   // table names sent
	featureTextRunes   = 300 // a step's text
	featureSectionMax  = 6   // sections kept from an answer
	featureWorkers     = 4   // features narrated at once
	featureSummaryMax  = 400 // runes of the summary kept
	featureSectionText = 600 // runes of a section's text kept
)

// ErrNoJourneyText: the feature has no narrated journey to explain it from.
var ErrNoJourneyText = errors.New("no journey of the feature is narrated yet")

const featureSystem = `Speak only from the given feature facts and the explanations of its user journeys.
Task: explain one feature of a product to a business owner who does not read code, in the shape people ask about it.
- summary: {summary_style}: what the feature is for and what it changes.
- sections: up to 6, each answering one question people ask about this feature, in this order when the input has it: what it does and what it shows or saves; who uses it, when and from which screen; rules and limits (numbers, periods, conditions, who may); what stops it or what happens on failure; what else it changes or triggers. Skip a question the input does not answer.
- sections[].q: the question as people ask it ({q_example}).
- sections[].text: {text_style}. Merge what the journeys say about the same thing; keep every number, period and condition the journeys give. Do not put code identifiers (function, file or table names) in the sentences.
- sections[].journeys: the journey ids (J1 …) the section rests on, at least one.
- sections[].locations: the branch locations ("repo/path:line") of the rules the section states, copied from the input's 갈래 lines. Never write a location that is not in the input.
- Do not invent actions, numbers or names that are not in the input.
{language}
Output: one object of the JSON schema below.
Schema: {"summary":"…","sections":[{"q":"…","text":"…","journeys":["J1"],"locations":["repo/src/a.ts:12"]}]}`

var featureFrags = []string{
	"summary_style", "one or two plain sentences", "해요체 문장 1~2개",
	"q_example", `e.g. "Who can cancel it, and until when?"`, `예 "누가, 언제까지 취소할 수 있어요?"`,
	"text_style", "two to four plain sentences", "해요체 문장 2~4개",
}

func featureSystemFor(l outlang.Lang) string { return l.Fill(featureSystem, featureFrags...) }

// FeatureSection is one asked-about part of a feature explanation.
type FeatureSection struct {
	Q         string   `json:"q"`
	Text      string   `json:"text"`
	Journeys  []string `json:"journeys"`  // journey ids
	Locations []string `json:"locations"` // "<source>/<path>:<line>" of the branches the text states
}

// FeatureExplanation is the stored explanation of a feature.
type FeatureExplanation struct {
	Feature     string           `json:"feature"` // feature id
	Name        string           `json:"name"`
	Summary     string           `json:"summary"`
	Sections    []FeatureSection `json:"sections"`
	GeneratedAt string           `json:"generatedAt"`
	Kept        int              `json:"kept"`
	Dropped     int              `json:"dropped"`
}

// featureInput is what one narration sends.
type featureInput struct {
	lang      outlang.Lang
	feature   flow.Feature
	journeys  map[string]string // J1 → journey id
	locations map[string]bool   // branch locations in the input
	text      string
}

// buildFeatureInput renders the feature and the narrations of its
// journeys (rows: journey id → its L9 row); nil when none is narrated.
func buildFeatureInput(lang outlang.Lang, f flow.Feature, rows map[string]*journeyRow) *featureInput {
	in := &featureInput{lang: lang, feature: f, journeys: map[string]string{}, locations: map[string]bool{}}
	var b strings.Builder
	fmt.Fprintf(&b, "기능: %s\n", f.Name)
	if f.AreaName != "" {
		fmt.Fprintf(&b, "업무 영역: %s\n", f.AreaName)
	}
	if f.Line != "" {
		fmt.Fprintf(&b, "한 줄 설명: %s\n", f.Line)
	}
	var routes []string
	for _, r := range f.Routes[:min(len(f.Routes), featureRouteMax)] {
		routes = append(routes, r.Label)
	}
	if len(routes) > 0 {
		fmt.Fprintf(&b, "API: %s\n", strings.Join(routes, ", "))
	}
	var tables []string
	seen := map[string]bool{}
	for _, t := range append(append([]flow.FeatureTable{}, f.MainTables...), f.Tables...) {
		if !seen[t.Name] && len(tables) < featureTableMax {
			seen[t.Name] = true
			tables = append(tables, t.Name)
		}
	}
	if len(tables) > 0 {
		fmt.Fprintf(&b, "다루는 데이터: %s\n", strings.Join(tables, ", "))
	}
	// the narrated journeys calling the main API first, then the other API
	// journeys, then the screen-logic ones (no API), each by the order the
	// feature lists them
	js := append(slicesClone(f.Journeys), f.Logic...)
	sort.SliceStable(js, func(i, j int) bool { return journeyRank(js[i], f.Main) < journeyRank(js[j], f.Main) })
	b.WriteString("\n여정 설명:\n")
	n := 0
	for _, j := range js {
		r := rows[j.ID]
		most := featureJourneyMax
		if len(j.Routes) == 0 {
			most = featureLogicMax
		}
		if !r.shown() || n >= most {
			continue
		}
		n++
		ref := fmt.Sprintf("J%d", n)
		in.journeys[ref] = j.ID
		name := r.Result.Name
		if name == "" {
			name = j.Name
		}
		fmt.Fprintf(&b, "%s. %s (화면 %s)\n", ref, name, j.File)
		for _, st := range r.Result.Steps[:min(len(r.Result.Steps), featureStepMax)] {
			if st.Unknown || st.Cut || st.Text == "" {
				continue
			}
			fmt.Fprintf(&b, "  - %s\n", clip(st.Text, featureTextRunes))
			for _, br := range st.Branches[:min(len(st.Branches), featureBranchMax)] {
				fmt.Fprintf(&b, "    갈래: %s → %s [%s]\n", clip(br.When, 120), clip(br.Then, 120), br.Location)
				if br.Location != "" {
					in.locations[br.Location] = true
				}
			}
		}
	}
	if n == 0 {
		return nil
	}
	in.text = b.String()
	return in
}

// journeyRank orders a feature's journeys for its explanation: 0 calls the
// main API, 1 calls another API, 2 is screen logic only.
func journeyRank(j flow.FeatureJourney, main string) int {
	switch {
	case callsMain(j, main):
		return 0
	case len(j.Routes) > 0:
		return 1
	}
	return 2
}

func callsMain(j flow.FeatureJourney, main string) bool {
	for _, r := range j.Routes {
		if r == main {
			return true
		}
	}
	return false
}

func slicesClone[T any](l []T) []T { return append([]T(nil), l...) }

// hash is the cache key: prompt version, point, model, language, system
// prompt and the rendered input (a journey narrated again changes it).
func (in *featureInput) hash(model string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{FeaturePromptVersion, string(FeaturePoint), model, string(in.lang), featureSystemFor(in.lang), in.text}, "\x00")))
	return hex.EncodeToString(sum[:])
}

type featureOutput struct {
	Summary  string           `json:"summary"`
	Sections []FeatureSection `json:"sections"`
}

// check keeps the sections resting on a journey of the input, their
// journey refs turned into journey ids and only the input's locations.
func (in *featureInput) check(out featureOutput) FeatureExplanation {
	ex := FeatureExplanation{Feature: in.feature.ID, Name: in.feature.Name, Summary: clip(strings.TrimSpace(out.Summary), featureSummaryMax)}
	for _, s := range out.Sections {
		var js, locs []string
		for _, ref := range s.Journeys {
			if id, ok := in.journeys[ref]; ok && !containsStr(js, id) {
				js = append(js, id)
			}
		}
		for _, l := range s.Locations {
			if in.locations[l] && !containsStr(locs, l) {
				locs = append(locs, l)
			}
		}
		text := strings.TrimSpace(s.Text)
		if len(js) == 0 || text == "" || strings.TrimSpace(s.Q) == "" || len(ex.Sections) == featureSectionMax {
			ex.Dropped++
			continue
		}
		ex.Sections = append(ex.Sections, FeatureSection{Q: strings.TrimSpace(s.Q), Text: clip(text, featureSectionText), Journeys: js, Locations: nonNilList(locs)})
		ex.Kept++
	}
	return ex
}

func containsStr(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

// featureRow is a stored L12 row.
type featureRow struct {
	Hash   string
	Failed bool
	Result FeatureExplanation
}

func loadFeatureRows(ctx context.Context, db *sql.DB) (map[string]*featureRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT target_id, input_hash, state, result_json FROM narrate_outputs WHERE point = ?`, string(FeaturePoint))
	if err != nil {
		return nil, fmt.Errorf("feature explanations: %w", err)
	}
	defer rows.Close()
	out := map[string]*featureRow{}
	for rows.Next() {
		var target, state, result string
		r := &featureRow{}
		if err := rows.Scan(&target, &r.Hash, &state, &result); err != nil {
			return nil, err
		}
		r.Failed = state == stateFailed
		if err := json.Unmarshal([]byte(result), &r.Result); err != nil {
			return nil, fmt.Errorf("feature explanation %s: %w", target, err)
		}
		out[target] = r
	}
	return out, rows.Err()
}

func saveFeatureRow(ctx context.Context, db *sql.DB, target, hash, model string, callIDs []string, ex FeatureExplanation, failed bool, msg string) error {
	calls, err := json.Marshal(nonNilList(callIDs))
	if err != nil {
		return err
	}
	result, err := json.Marshal(ex)
	if err != nil {
		return err
	}
	state := stateDone
	if failed {
		state = stateFailed
	}
	_, err = db.ExecContext(ctx, `INSERT INTO narrate_outputs (point, target_id, input_hash, model, state, result_json, call_ids_json, kept, dropped, error, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (point, target_id) DO UPDATE SET input_hash = excluded.input_hash, model = excluded.model,
		state = excluded.state, result_json = excluded.result_json, call_ids_json = excluded.call_ids_json, kept = excluded.kept,
		dropped = excluded.dropped, error = excluded.error, updated_at = excluded.updated_at`,
		string(FeaturePoint), target, hash, model, state, string(result), string(calls), ex.Kept, ex.Dropped, nullable(msg), id.Now())
	if err != nil {
		return fmt.Errorf("save feature explanation: %w", err)
	}
	return nil
}

// FeatureExplanations are the stored explanations by feature id (the ones
// whose last try failed keep their last good explanation, if any).
func FeatureExplanations(ctx context.Context, db *sql.DB) (map[string]FeatureExplanation, error) {
	rows, err := loadFeatureRows(ctx, db)
	if err != nil {
		return nil, err
	}
	out := map[string]FeatureExplanation{}
	for k, r := range rows {
		if len(r.Result.Sections) > 0 {
			out[k] = r.Result
		}
	}
	return out, nil
}

// FeatureExplanationOf is the stored explanation of one feature (nil = none).
func FeatureExplanationOf(ctx context.Context, db *sql.DB, feature string) (*FeatureExplanation, error) {
	var result string
	err := db.QueryRowContext(ctx, `SELECT result_json FROM narrate_outputs WHERE point = ? AND target_id = ?`, string(FeaturePoint), feature).Scan(&result)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("feature explanation: %w", err)
	}
	var ex FeatureExplanation
	if err := json.Unmarshal([]byte(result), &ex); err != nil {
		return nil, fmt.Errorf("feature explanation %s: %w", feature, err)
	}
	if len(ex.Sections) == 0 {
		return nil, nil
	}
	return &ex, nil
}

// FeatureExplanationStatus says whether the feature's explanation can be
// made now: Makeable when a journey of it is narrated and the input differs
// from the last try's (missing, or stale); Stale when an explanation is kept
// but its input changed since (code or journey narrations changed).
type FeatureExplanationStatus struct {
	Makeable bool `json:"makeable"`
	Stale    bool `json:"stale"`
}

// ExplanationStatus computes the status of f's explanation.
func ExplanationStatus(ctx context.Context, db *sql.DB, f flow.Feature) (FeatureExplanationStatus, error) {
	var st FeatureExplanationStatus
	rows := map[string]*journeyRow{}
	for _, j := range append(slicesClone(f.Journeys), f.Logic...) {
		r, err := loadJourneyRow(ctx, db, j.ID)
		if err != nil {
			return st, err
		}
		rows[j.ID] = r
	}
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return st, err
	}
	s, err := egress.Load(ctx, db)
	if err != nil {
		return st, err
	}
	in := buildFeatureInput(lang, f, rows)
	if in == nil {
		return st, nil
	}
	h := in.hash(s.Model(FeaturePoint))
	var stored, state string
	var result string
	err = db.QueryRowContext(ctx, `SELECT input_hash, state, result_json FROM narrate_outputs WHERE point = ? AND target_id = ?`, string(FeaturePoint), f.ID).Scan(&stored, &state, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return FeatureExplanationStatus{Makeable: true}, nil
	}
	if err != nil {
		return st, fmt.Errorf("feature explanation: %w", err)
	}
	st.Makeable = stored != h
	st.Stale = st.Makeable && strings.Contains(result, `"sections":[{`)
	return st, nil
}

// narrate calls the model (one retry when the answer is not the schema)
// and stores the checked explanation; an answer keeping no section is
// stored as a failed try that keeps prev's explanation.
func (in *featureInput) narrate(ctx context.Context, db *sql.DB, client *egress.Client, model, hash string, prev *featureRow) error {
	req := egress.Request{Request: llm.Request{Point: FeaturePoint, System: featureSystemFor(in.lang), User: in.text, JSON: true, MaxTokens: 3000}}
	var callIDs []string
	keep := FeatureExplanation{}
	if prev != nil {
		keep = prev.Result
	}
	for attempt := 0; ; attempt++ {
		res, err := client.Complete(ctx, req)
		if res.Call.ID != "" {
			callIDs = append(callIDs, res.Call.ID)
		}
		if err != nil {
			return err
		}
		out, perr := llm.DecodeJSON[featureOutput](res.Text)
		if perr == nil && len(out.Sections) > 0 {
			ex := in.check(out)
			if ex.Kept == 0 {
				return errors.Join(ErrNoSteps, saveFeatureRow(ctx, db, in.feature.ID, hash, model, callIDs, keep, true, ErrNoSteps.Error()))
			}
			ex.GeneratedAt = id.Now()
			return saveFeatureRow(ctx, db, in.feature.ID, hash, model, callIDs, ex, false, "")
		}
		if attempt == 1 {
			err := fmt.Errorf("feature %s: %w", in.feature.ID, errSchema)
			return errors.Join(err, saveFeatureRow(ctx, db, in.feature.ID, hash, model, callIDs, keep, true, errSchema.Error()))
		}
		req.User = in.text + "\n\nThe previous output did not match the schema (no sections, or not JSON). Output again only one object of the given JSON schema."
	}
}

// FeatureNarrateResult counts one NarrateFeatures run.
type FeatureNarrateResult struct {
	Pending int `json:"pending"` // features whose explanation is missing or stale
	Done    int `json:"done"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"` // features with no narrated journey
	// Stopped: a provider error (disabled, consent, budget) ended the run.
	Stopped error `json:"-"`
}

// NarrateFeatures explains the features whose explanation is missing or
// stale (its input changed), featureWorkers at a time; limit > 0 takes
// that many, only (the ids, when given) those features. A failed try at the
// same input is not repeated. Provider errors stop the run.
func NarrateFeatures(ctx context.Context, db *sql.DB, client *egress.Client, limit int, only []string) (FeatureNarrateResult, error) {
	var res FeatureNarrateResult
	features, _, err := Features(ctx, db)
	if err != nil {
		return res, err
	}
	journeys, err := loadJourneyRows(ctx, db, "")
	if err != nil {
		return res, err
	}
	stored, err := loadFeatureRows(ctx, db)
	if err != nil {
		return res, err
	}
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return res, err
	}
	s, err := egress.Load(ctx, db)
	if err != nil {
		return res, err
	}
	model := s.Model(FeaturePoint)
	type job struct {
		in   *featureInput
		hash string
		prev *featureRow
	}
	var jobs []job
	for _, f := range features {
		if len(only) > 0 && !containsStr(only, f.ID) {
			continue
		}
		in := buildFeatureInput(lang, f, journeys)
		if in == nil {
			res.Skipped++
			continue
		}
		h := in.hash(model)
		prev := stored[f.ID]
		if prev != nil && prev.Hash == h {
			continue // done, or failed at this very input
		}
		jobs = append(jobs, job{in, h, prev})
	}
	res.Pending = len(jobs)
	if limit > 0 && len(jobs) > limit {
		jobs = jobs[:limit]
	}
	var mu sync.Mutex
	next := make(chan job)
	var wg sync.WaitGroup
	for range featureWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range next {
				err := j.in.narrate(ctx, db, client, model, j.hash, j.prev)
				mu.Lock()
				switch {
				case err == nil:
					res.Done++
				case errors.Is(err, errSchema) || errors.Is(err, ErrNoSteps):
					res.Failed++
				default:
					if res.Stopped == nil {
						res.Stopped = err
					}
				}
				mu.Unlock()
			}
		}()
	}
	for _, j := range jobs {
		mu.Lock()
		stop := res.Stopped != nil
		mu.Unlock()
		if stop || ctx.Err() != nil {
			break
		}
		next <- j
	}
	close(next)
	wg.Wait()
	return res, nil
}
