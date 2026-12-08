package narrate

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/secrets"
)

// PointRuns sums what narration did so far for one point [실측 — llm_calls].
type PointRuns struct {
	Point        llm.Point `json:"point"`
	Label        string    `json:"label"`
	Targets      int       `json:"targets"`
	Done         int       `json:"done"`
	Failed       int       `json:"failed"`
	Kept         int       `json:"kept"`
	Dropped      int       `json:"dropped"` // sentences the citation check removed
	Unknowns     int       `json:"unknowns"`
	Calls        int       `json:"calls"`
	InputTokens  int       `json:"inputTokens"`
	OutputTokens int       `json:"outputTokens"`
	CostUSD      float64   `json:"costUsd"`
	LastAt       string    `json:"lastAt,omitempty"`
}

// Runs lists every point with its target count, outputs and the real token
// and cost totals of the calls narration made.
func Runs(ctx context.Context, db *sql.DB) ([]PointRuns, error) {
	out := []PointRuns{}
	for _, p := range Points {
		r := PointRuns{Point: p, Label: egress.PointLabel(p)}
		if err := db.QueryRowContext(ctx, specs[p].count).Scan(&r.Targets); err != nil {
			return nil, fmt.Errorf("runs %s targets: %w", p, err)
		}
		err := db.QueryRowContext(ctx, `SELECT COALESCE(SUM(state = 'done'),0), COALESCE(SUM(state = 'failed'),0), COALESCE(SUM(kept),0),
			COALESCE(SUM(dropped),0), COALESCE(SUM(unknowns),0), COALESCE(MAX(updated_at),'') FROM narrate_outputs WHERE point = ?`, string(p)).
			Scan(&r.Done, &r.Failed, &r.Kept, &r.Dropped, &r.Unknowns, &r.LastAt)
		if err != nil {
			return nil, fmt.Errorf("runs %s: %w", p, err)
		}
		err = db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), COALESCE(SUM(cost_usd),0)
			FROM llm_calls WHERE id IN (SELECT DISTINCT j.value FROM narrate_outputs o, json_each(o.call_ids_json) j WHERE o.point = ?)`, string(p)).
			Scan(&r.Calls, &r.InputTokens, &r.OutputTokens, &r.CostUSD)
		if err != nil {
			return nil, fmt.Errorf("runs %s calls: %w", p, err)
		}
		out = append(out, r)
	}
	return out, nil
}

// JobKind is the narration job (one run over chosen points).
const JobKind = "narrate"

// JobInput is a narrate job's input.
type JobInput struct {
	WorkspaceID string   `json:"workspaceId"`
	Points      []string `json:"points"`
	Limit       int      `json:"limit"`
	// Cards narrows card points to these cards (a feature page's rules); empty = every card.
	Cards []string `json:"cards,omitempty"`
}

// JobHandler runs narrate jobs; store resolves stored API keys (nil = env only).
// A failed run is retried by jobs; targets already done are skipped then.
func JobHandler(store *secrets.Store) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
		var in JobInput
		if err := json.Unmarshal(job.Input, &in); err != nil {
			return nil, fmt.Errorf("narrate job input: %w", err)
		}
		if in.WorkspaceID == "" {
			in.WorkspaceID = job.WorkspaceID
		}
		points, err := ParsePoints(in.Points)
		if err != nil {
			return nil, err
		}
		return Run(WithCards(ctx, in.Cards), db, egress.New(db, store), in.WorkspaceID, Options{Points: points, Limit: in.Limit})
	}
}
