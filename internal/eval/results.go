package eval

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/impact"
)

// Result is one item of a run (eval_results).
type Result struct {
	Ord         int       `json:"ord"`
	Item        Item      `json:"item"`
	TurnID      string    `json:"turnId"`
	Turn2ID     string    `json:"turn2Id,omitempty"`
	ImpactRunID string    `json:"impactRunId,omitempty"`
	Facts       Facts     `json:"facts"`
	Error       string    `json:"error,omitempty"`
	Judgment    *Judgment `json:"judgment"`
	// Detail only: the answered turn and the impact run's label.
	Turn        *ask.Turn `json:"turn,omitempty"`
	ImpactLabel string    `json:"impactLabel,omitempty"`
}

// Detail is a run with every result (GET …/eval/runs/{id}).
type Detail struct {
	Run     Run      `json:"run"`
	Results []Result `json:"results"`
}

const resultColumns = `ord, item_json, turn_id, COALESCE(turn2_id,''), COALESCE(impact_run_id,''), facts_json, COALESCE(error,''),
	correctness, usefulness, evidence_judgments_json, claim_judgments_json, said_unknown, COALESCE(note,''), judged_at`

func loadResults(ctx context.Context, db *sql.DB, runID string) ([]Result, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+resultColumns+` FROM eval_results WHERE run_id = ? ORDER BY ord, item_id`, runID)
	if err != nil {
		return nil, fmt.Errorf("eval: list results: %w", err)
	}
	defer rows.Close()
	out := []Result{}
	for rows.Next() {
		r, err := scanResult(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanResult(rows *sql.Rows) (Result, error) {
	var r Result
	var item, facts, note string
	var correctness, evJSON, claimJSON, judgedAt sql.NullString
	var usefulness, said sql.NullInt64
	if err := rows.Scan(&r.Ord, &item, &r.TurnID, &r.Turn2ID, &r.ImpactRunID, &facts, &r.Error,
		&correctness, &usefulness, &evJSON, &claimJSON, &said, &note, &judgedAt); err != nil {
		return r, err
	}
	if err := errors.Join(json.Unmarshal([]byte(item), &r.Item), json.Unmarshal([]byte(facts), &r.Facts)); err != nil {
		return r, fmt.Errorf("eval: result %s: %w", r.Item.ID, err)
	}
	if !judgedAt.Valid {
		return r, nil
	}
	j := Judgment{Correctness: correctness.String, Usefulness: int(usefulness.Int64), Note: note, JudgedAt: judgedAt.String}
	if said.Valid {
		v := said.Int64 != 0
		j.SaidUnknown = &v
	}
	if err := errors.Join(unmarshalOpt(evJSON, &j.Evidence), unmarshalOpt(claimJSON, &j.Claims)); err != nil {
		return r, fmt.Errorf("eval: result %s judgment: %w", r.Item.ID, err)
	}
	r.Judgment = &j
	return r, nil
}

func unmarshalOpt(s sql.NullString, into any) error {
	if !s.Valid || s.String == "" {
		return nil
	}
	return json.Unmarshal([]byte(s.String), into)
}

// GetDetail reads a run with its results, the answered turns and impact labels.
func GetDetail(ctx context.Context, db *sql.DB, workspaceID, runID string) (Detail, error) {
	r, err := Get(ctx, db, workspaceID, runID)
	if err != nil {
		return Detail{}, err
	}
	results, err := loadResults(ctx, db, runID)
	if err != nil {
		return Detail{}, err
	}
	for i := range results {
		if err := attach(ctx, db, workspaceID, &results[i]); err != nil {
			return Detail{}, err
		}
	}
	return Detail{Run: r, Results: results}, nil
}

func attach(ctx context.Context, db *sql.DB, workspaceID string, res *Result) error {
	if res.TurnID != "" {
		t, err := ask.GetTurn(ctx, db, workspaceID, res.TurnID)
		switch {
		case errors.Is(err, ask.ErrNotFound):
			res.Error = strings.TrimSpace(res.Error + i18n.T("srv.eval.thread_deleted"))
		case err != nil:
			return err
		default:
			res.Turn = &t
		}
	}
	if res.ImpactRunID != "" {
		run, err := impact.Get(ctx, db, res.ImpactRunID)
		switch {
		case errors.Is(err, impact.ErrNotFound) || errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		default:
			res.ImpactLabel = run.Label
		}
	}
	return nil
}

// Rows reads a run's results as metric rows.
func Rows(ctx context.Context, db *sql.DB, workspaceID, runID string) (Run, []Row, error) {
	r, err := Get(ctx, db, workspaceID, runID)
	if err != nil {
		return r, nil, err
	}
	results, err := loadResults(ctx, db, runID)
	if err != nil {
		return r, nil, err
	}
	rows := make([]Row, len(results))
	for i, res := range results {
		rows[i] = Row{Item: res.Item, Facts: res.Facts, Judgment: res.Judgment, Error: res.Error}
	}
	return r, rows, nil
}

// RunMetrics computes the nine metrics of a run.
func RunMetrics(ctx context.Context, db *sql.DB, workspaceID, runID string) (Run, Metrics, error) {
	r, rows, err := Rows(ctx, db, workspaceID, runID)
	if err != nil {
		return r, Metrics{}, err
	}
	return r, Compute(rows), nil
}

// SaveJudgment validates and stores the user's verdict on one result.
func SaveJudgment(ctx context.Context, db *sql.DB, workspaceID, runID, itemID string, j Judgment) (Judgment, error) {
	if _, err := Get(ctx, db, workspaceID, runID); err != nil {
		return Judgment{}, err
	}
	results, err := loadResults(ctx, db, runID)
	if err != nil {
		return Judgment{}, err
	}
	var res *Result
	for i := range results {
		if results[i].Item.ID == itemID {
			res = &results[i]
		}
	}
	if res == nil {
		return Judgment{}, fmt.Errorf("result %s/%s: %w", runID, itemID, ErrNotFound)
	}
	if err := j.normalize(res.Facts); err != nil {
		return Judgment{}, err
	}
	j.JudgedAt = id.Now()
	var said any
	var honest any
	if j.SaidUnknown != nil {
		said = boolInt(*j.SaidUnknown)
		honest = boolInt(*j.SaidUnknown == !res.Item.Answerable) // eval_results.honest_unknown
	}
	_, err = db.ExecContext(ctx, `UPDATE eval_results SET correctness = ?, usefulness = ?, evidence_judgments_json = ?,
		claim_judgments_json = ?, said_unknown = ?, honest_unknown = ?, note = ?, judged_at = ? WHERE run_id = ? AND item_id = ?`,
		nullable(j.Correctness), nullableInt(j.Usefulness), mustJSON(j.Evidence), mustJSON(j.Claims), said, honest,
		nullable(j.Note), j.JudgedAt, runID, itemID)
	if err != nil {
		return Judgment{}, fmt.Errorf("eval: save judgment: %w", err)
	}
	return j, nil
}

func nullableInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}

// normalize checks the verdict against the result's facts and drops duplicates.
func (j *Judgment) normalize(f Facts) error {
	switch j.Correctness {
	case "", Correct, Partial, Wrong:
	default:
		return invalid("srv.eval.err.correctness")
	}
	if j.Usefulness < 0 || j.Usefulness > 5 {
		return invalid("srv.eval.err.usefulness")
	}
	j.Note = strings.TrimSpace(j.Note)
	if utf8.RuneCountInString(j.Note) > MaxTextRunes {
		return invalid("srv.eval.err.note_len", MaxTextRunes)
	}
	claims := []ClaimJudgment{}
	seenClaim := map[int]bool{}
	for _, c := range j.Claims {
		if c.Index < 0 || c.Index >= len(f.Claims) {
			return invalid("srv.eval.err.sentence", c.Index)
		}
		if !seenClaim[c.Index] {
			seenClaim[c.Index] = true
			claims = append(claims, c)
		}
	}
	evs := []EvidenceJudgment{}
	seenEv := map[string]bool{}
	for _, e := range j.Evidence {
		e.Ref = strings.TrimSpace(e.Ref)
		if e.Ref == "" || e.Claim < -1 || e.Claim >= len(f.Claims) {
			return invalid("srv.eval.err.evidence_ref")
		}
		key := fmt.Sprintf("%d/%s", e.Claim, e.Ref)
		if !seenEv[key] {
			seenEv[key] = true
			evs = append(evs, e)
		}
	}
	j.Claims, j.Evidence = claims, evs
	return nil
}
