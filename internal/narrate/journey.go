package narrate

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
)

// Journey narration (사용자 여정 설명, atlas.md §3-7-4·§3-7-5): one journey's
// trace, the knowledge cards on its chain and code excerpts of its functions
// → a business name and 3–6 plain-language steps, each citing trace nodes and
// cards. It is cached in narrate_outputs under JourneyPoint, keyed by the
// input hash (prompt version, model, trace, card states, code); the call goes
// through the L9 setting (사용자 여정 설명 — a workspace saved before L9
// existed follows its L4 setting, egress.Load), so consent, masking, caps
// and llm_calls are the same as the other points.
const (
	JourneyPoint         = llm.L9
	JourneyLLMPoint      = llm.L9
	JourneyPromptVersion = "journey-3" // 2: names from people's words, static branches, cut steps; 3: English template, output language
)

// JourneyArea is a journey's business area.
type JourneyArea struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// JourneyScreen is the screen a journey starts on.
type JourneyScreen struct {
	File  string  `json:"file"`  // "<source>/<path>"
	Route *string `json:"route"` // client router path
}

// Where a journey's name comes from (JourneySummary.NameSource).
const (
	NameCode      = "code"      // people's words in the code: route title, menu, heading, button text
	NameGenerated = "generated" // the narration named it
	NameFallback  = "fallback"  // "Page.vue › onPay"
)

// JourneySummary is one row of the journey list.
type JourneySummary struct {
	ID          string        `json:"id"`
	Area        *JourneyArea  `json:"area"`
	Name        string        `json:"name"`
	Named       bool          `json:"named"`      // false: name is the fallback "Page.vue › onPay"
	NameSource  string        `json:"nameSource"` // NameCode | NameGenerated | NameFallback
	Kind        string        `json:"kind"`       // flow.KindAction (a button) | flow.KindFunction
	Screen      JourneyScreen `json:"screen"`
	Function    string        `json:"function"`
	StepCount   *int          `json:"stepCount"`
	GeneratedAt *string       `json:"generatedAt"`
}

// JourneyCard is a knowledge card a step leans on.
type JourneyCard struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Grade  string `json:"grade"`
	Status string `json:"status"`
}

// JourneyBranch is one condition of a step with its code line.
type JourneyBranch struct {
	When     string `json:"when"`
	Then     string `json:"then"`
	Location string `json:"location"` // "<source>/<path>:<line>"
}

// JourneyStep is one step of a narration.
type JourneyStep struct {
	Text     string          `json:"text"`
	Nodes    []string        `json:"nodes"`
	Cards    []JourneyCard   `json:"cards"`
	Branches []JourneyBranch `json:"branches"`
	Unknown  bool            `json:"unknown"` // a call whose API was not found (added by the server)
	Cut      bool            `json:"cut"`     // the chain was followed only this far (depth limit, added by the server)
	// Evidence is the stored code of the step's evidence chips (added when
	// the detail is read, never stored).
	Evidence []JourneyEvidence `json:"evidence,omitempty"`
}

// JourneyEvidence is the code behind one evidence chip, shaped like a
// knowledge card's code evidence: where (repository/path:lines@commit) and
// a short excerpt of the snapshot (masked at collection).
type JourneyEvidence struct {
	ID      string           `json:"id"` // the trace node id
	Kind    string           `json:"kind"`
	Locator evidence.Locator `json:"locator"`
	Quote   string           `json:"quote"`
	State   string           `json:"state"`
}

// chipNodes are a step's evidence chips: its first two trace nodes that are
// not tables (the web shows the same).
const chipNodes = 2

// Narration is a journey's cached narration.
type Narration struct {
	Name        string        `json:"name"`
	GeneratedAt string        `json:"generatedAt"`
	Commit      *string       `json:"commit"`
	Model       string        `json:"model"`
	Steps       []JourneyStep `json:"steps"`
	Stale       bool          `json:"stale"` // the input changed since (narrate again)
}

// JourneyDetail is GET …/flow/journeys/{id}. Journey.ID is the current id
// (an old id folded into a button journey answers with the new one).
type JourneyDetail struct {
	Journey   JourneySummary `json:"journey"`
	Trace     flow.Trace     `json:"trace"`
	Branches  []flow.Branch  `json:"branches"` // conditions of the chain's functions, from the code
	Narration *Narration     `json:"narration"`
}

// journeyResult is the result_json of a journey row.
type journeyResult struct {
	Name        string        `json:"name"`
	GeneratedAt string        `json:"generatedAt"`
	Commit      string        `json:"commit"`
	Steps       []JourneyStep `json:"steps"`
	Kept        int           `json:"kept"`
	Dropped     int           `json:"dropped"`
}

type journeyRow struct {
	Hash    string
	Model   string
	CallIDs []string
	Result  journeyResult
	// Failed: the last try (input Hash) failed; Result is the last good
	// narration, if any (the rule of saveFailed for the other points).
	Failed bool
	// Fails counts the failed tries in a row at input Hash (0 when the last
	// try succeeded). Automatic narration stops at egress JourneyRetry().
	Fails int
}

// shown reports whether the row has a narration to show.
func (r *journeyRow) shown() bool { return r != nil && len(r.Result.Steps) > 0 }

// loadJourneyRows reads every journey narration row by journey id.
func loadJourneyRows(ctx context.Context, db *sql.DB, target string) (map[string]*journeyRow, error) {
	q := `SELECT target_id, input_hash, model, state, fail_count, call_ids_json, result_json FROM narrate_outputs WHERE point = ?`
	args := []any{string(JourneyPoint)}
	if target != "" {
		q += ` AND target_id = ?`
		args = append(args, target)
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("journey narrations: %w", err)
	}
	defer rows.Close()
	out := map[string]*journeyRow{}
	for rows.Next() {
		var target, state, calls, result string
		r := &journeyRow{}
		if err := rows.Scan(&target, &r.Hash, &r.Model, &state, &r.Fails, &calls, &result); err != nil {
			return nil, err
		}
		r.Failed = state == stateFailed
		if err := errors.Join(json.Unmarshal([]byte(calls), &r.CallIDs), json.Unmarshal([]byte(result), &r.Result)); err != nil {
			return nil, fmt.Errorf("journey narration %s: %w", target, err)
		}
		out[target] = r
	}
	return out, rows.Err()
}

func loadJourneyRow(ctx context.Context, db *sql.DB, target string) (*journeyRow, error) {
	rows, err := loadJourneyRows(ctx, db, target)
	return rows[target], err
}

func saveJourneyRow(ctx context.Context, db *sql.DB, target string, r journeyRow) error {
	return writeJourneyRow(ctx, db, target, r, "")
}

// saveJourneyFailed records a failed try at hash, keeping the last good
// narration (prev) so the list and the detail still show it, as stale. The
// count goes on from prev's when prev failed at the same hash, else starts at 1.
func saveJourneyFailed(ctx context.Context, db *sql.DB, target, hash, model string, callIDs []string, prev *journeyRow, msg string) error {
	r := journeyRow{Hash: hash, Model: model, CallIDs: callIDs, Failed: true, Fails: 1}
	if prev != nil {
		r.Result = prev.Result
		if prev.Failed && prev.Hash == hash {
			r.Fails = prev.Fails + 1
		}
	}
	return writeJourneyRow(ctx, db, target, r, msg)
}

func writeJourneyRow(ctx context.Context, db *sql.DB, target string, r journeyRow, msg string) error {
	calls, err := json.Marshal(nonNilList(r.CallIDs))
	if err != nil {
		return err
	}
	result, err := json.Marshal(r.Result)
	if err != nil {
		return err
	}
	state := stateDone
	if r.Failed {
		state = stateFailed
	}
	_, err = db.ExecContext(ctx, `INSERT INTO narrate_outputs (point, target_id, input_hash, model, state, result_json, call_ids_json, kept, dropped, error, fail_count, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (point, target_id) DO UPDATE SET input_hash = excluded.input_hash, model = excluded.model,
		state = excluded.state, result_json = excluded.result_json, call_ids_json = excluded.call_ids_json, kept = excluded.kept,
		dropped = excluded.dropped, error = excluded.error, fail_count = excluded.fail_count, updated_at = excluded.updated_at`,
		string(JourneyPoint), target, r.Hash, r.Model, state, string(result), string(calls), r.Result.Kept, r.Result.Dropped, nullable(msg), r.Fails, id.Now())
	if err != nil {
		return fmt.Errorf("save journey narration: %w", err)
	}
	return nil
}

// summarize builds a list row from a journey and its narration (nil = none).
func summarize(j flow.JourneyStart, r *journeyRow) JourneySummary {
	s := JourneySummary{ID: j.ID, Name: fallbackName(j), NameSource: NameFallback, Kind: j.Kind, Screen: JourneyScreen{File: j.Source + "/" + j.File}, Function: j.Function}
	if j.AreaID != "" {
		s.Area = &JourneyArea{ID: j.AreaID, Name: j.AreaName}
	}
	if j.Route != "" {
		route := j.Route
		s.Screen.Route = &route
	}
	if r.shown() {
		n, at := len(r.Result.Steps), r.Result.GeneratedAt
		s.StepCount, s.GeneratedAt = &n, &at
		if r.Result.Name != "" {
			s.Name, s.Named, s.NameSource = r.Result.Name, true, NameGenerated
		}
	}
	if j.HumanName != "" {
		s.Name, s.Named, s.NameSource = j.HumanName, true, NameCode
	}
	return s
}

// fallbackName is "PaymentPage.vue › onPay".
func fallbackName(j flow.JourneyStart) string {
	base := j.File
	for i := len(base) - 1; i >= 0; i-- {
		if base[i] == '/' {
			base = base[i+1:]
			break
		}
	}
	return base + " › " + j.Function
}

// title is the journey's name as people read it: "결제 › 결제하기".
func (s JourneySummary) title() string {
	if s.Area != nil {
		return s.Area.Name + " › " + s.Name
	}
	return s.Name
}

// sortSummaries orders by area name (no area last), then name, then id.
func sortSummaries(list []JourneySummary) { slices.SortStableFunc(list, compareSummaries) }

func compareSummaries(a, b JourneySummary) int {
	area := func(s JourneySummary) (int, string) {
		if s.Area == nil {
			return 1, ""
		}
		return 0, s.Area.Name
	}
	an, aa := area(a)
	bn, ba := area(b)
	return cmp.Or(cmp.Compare(an, bn), cmp.Compare(aa, ba), cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
}

// ListJourneys lists the journeys with their cached names.
func ListJourneys(ctx context.Context, db *sql.DB, f flow.JourneyFilter) ([]JourneySummary, error) {
	starts, err := flow.Journeys(ctx, db, f)
	if err != nil {
		return nil, err
	}
	rows, err := loadJourneyRows(ctx, db, "")
	if err != nil {
		return nil, err
	}
	out := make([]JourneySummary, 0, len(starts))
	for _, j := range starts {
		out = append(out, summarize(j, rows[j.ID]))
	}
	sortSummaries(out)
	return out, nil
}

// GetJourney is a journey's trace and cached narration (stale when the
// input hash differs from the one it was made from).
func GetJourney(ctx context.Context, db *sql.DB, journeyID string) (JourneyDetail, error) {
	jf, err := flow.Journey(ctx, db, journeyID, flow.DefaultDepth)
	if err != nil {
		return JourneyDetail{}, err
	}
	row, err := loadJourneyRow(ctx, db, jf.Start.ID)
	if err != nil {
		return JourneyDetail{}, err
	}
	hash := ""
	if row.shown() {
		in, err := buildJourneyInput(ctx, db, jf)
		if err != nil {
			return JourneyDetail{}, err
		}
		s, err := egress.Load(ctx, db)
		if err != nil {
			return JourneyDetail{}, err
		}
		hash = in.hash(s.Model(JourneyLLMPoint))
	}
	return journeyDetail(ctx, db, jf, row, hash)
}

func journeyDetail(ctx context.Context, db *sql.DB, jf flow.JourneyFlow, row *journeyRow, hash string) (JourneyDetail, error) {
	d := JourneyDetail{Journey: summarize(jf.Start, row), Trace: jf.Trace, Branches: jf.Branches}
	if !row.shown() {
		return d, nil
	}
	steps, err := refreshCards(ctx, db, row.Result.Steps)
	if err != nil {
		return JourneyDetail{}, err
	}
	if err := addEvidence(ctx, db, jf.Trace, steps); err != nil {
		return JourneyDetail{}, err
	}
	n := &Narration{Name: row.Result.Name, GeneratedAt: row.Result.GeneratedAt, Model: row.Model, Steps: steps, Stale: row.Failed || row.Hash != hash}
	if n.Name == "" || d.Journey.NameSource == NameCode {
		n.Name = d.Journey.Name
	}
	if row.Result.Commit != "" {
		c := row.Result.Commit
		n.Commit = &c
	}
	d.Narration = n
	return d, nil
}

// refreshCards shows each cited card as it is now (title, grade, status);
// a card deleted since keeps what was stored.
func refreshCards(ctx context.Context, db *sql.DB, steps []JourneyStep) ([]JourneyStep, error) {
	out := make([]JourneyStep, len(steps))
	for i, s := range steps {
		s.Cards = slices.Clone(s.Cards)
		for k, c := range s.Cards {
			err := db.QueryRowContext(ctx, `SELECT title, grade, status FROM cards WHERE id = ?`, c.ID).Scan(&c.Title, &c.Grade, &c.Status)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("journey card %s: %w", c.ID, err)
			}
			s.Cards[k] = c
		}
		out[i] = s
	}
	return out, nil
}

// addEvidence puts the stored code of each step's chip nodes on the step.
func addEvidence(ctx context.Context, db *sql.DB, tr flow.Trace, steps []JourneyStep) error {
	kind := map[string]string{}
	for _, s := range tr.Steps {
		kind[s.ID] = s.Kind
	}
	chips := make([][]string, len(steps))
	var all []string
	for i, s := range steps {
		for _, n := range s.Nodes {
			if k, ok := kind[n]; ok && k != "table" && len(chips[i]) < chipNodes {
				chips[i] = append(chips[i], n)
				all = append(all, n)
			}
		}
	}
	spans, err := flow.StepSpans(ctx, db, tr, all)
	if err != nil {
		return err
	}
	for i, ids := range chips {
		for _, n := range ids {
			if sp, ok := spans[n]; ok {
				steps[i].Evidence = append(steps[i].Evidence, JourneyEvidence{ID: n, Kind: evidence.KindCodeSpan, Quote: sp.Text, State: "live",
					Locator: evidence.Locator{Repo: sp.Source, Path: sp.Path, StartLine: sp.Start, EndLine: sp.End, Commit: sp.Commit}})
			}
		}
	}
	return nil
}
