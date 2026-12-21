package impact

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Row is one impact_runs row as stored — no localisation, no derived fields.
// The Mac collector answers a Witems 영향 분석 요청 (branch or PR input, which
// the server cannot run: it has no repository) by analysing in its own
// workspace and sending the row; the server copy stores it under the same id.
// The Mac's workspace has the same row, so the run outlives the next full copy.
type Row struct {
	ID         string          `json:"id"`
	Input      json.RawMessage `json:"input"`
	Prediction string          `json:"prediction,omitempty"`
	Graph      json.RawMessage `json:"graph"`
	Summary    json.RawMessage `json:"summary,omitempty"`
	CreatedAt  string          `json:"createdAt"`
	State      string          `json:"state"`
	Error      string          `json:"error,omitempty"`
	FinishedAt string          `json:"finishedAt,omitempty"`
}

// ExportRow reads a stored run as a Row.
func ExportRow(ctx context.Context, db *sql.DB, runID string) (Row, error) {
	var r Row
	var input, graph string
	var prediction, summary, msg, fin sql.NullString
	err := db.QueryRowContext(ctx, `SELECT id, input_json, prediction, graph_json, summary_json, created_at, state, error, finished_at
		FROM impact_runs WHERE id = ?`, runID).Scan(&r.ID, &input, &prediction, &graph, &summary, &r.CreatedAt, &r.State, &msg, &fin)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, fmt.Errorf("read impact run: %w", err)
	}
	r.Input, r.Graph = json.RawMessage(input), json.RawMessage(graph)
	r.Prediction, r.Error, r.FinishedAt = prediction.String, msg.String, fin.String
	if summary.Valid {
		r.Summary = json.RawMessage(summary.String)
	}
	return r, nil
}

// ImportRow stores a Row in this workspace (replacing a run with the same id).
// Only finished runs are taken; the input must be a valid impact input.
func ImportRow(ctx context.Context, db *sql.DB, workspaceID string, r Row) (Input, error) {
	var in Input
	if r.ID == "" || len(r.ID) > 64 || strings.ContainsAny(r.ID, "/\n") {
		return in, badInput("srv.impact.bad.row", "id")
	}
	if r.State != StateDone && r.State != StateFailed {
		return in, badInput("srv.impact.bad.row", "state")
	}
	if err := json.Unmarshal(r.Input, &in); err != nil {
		return in, badInput("srv.impact.bad.row", "input")
	}
	if err := in.Validate(); err != nil {
		return in, err
	}
	if !json.Valid(r.Graph) {
		return in, badInput("srv.impact.bad.row", "graph")
	}
	var summary any
	if len(r.Summary) > 0 && string(r.Summary) != "null" {
		if !json.Valid(r.Summary) {
			return in, badInput("srv.impact.bad.row", "summary")
		}
		summary = string(r.Summary)
	}
	if r.CreatedAt == "" {
		return in, badInput("srv.impact.bad.row", "createdAt")
	}
	_, err := db.ExecContext(ctx, `INSERT OR REPLACE INTO impact_runs (id, workspace_id, input_json, prediction, graph_json, summary_json, created_at, state, error, finished_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, r.ID, workspaceID, string(r.Input), nullable(r.Prediction), string(r.Graph), summary,
		r.CreatedAt, r.State, nullable(r.Error), nullable(r.FinishedAt))
	if err != nil {
		return in, fmt.Errorf("store impact run: %w", err)
	}
	return in, nil
}
