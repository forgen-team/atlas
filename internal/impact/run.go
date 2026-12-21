package impact

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
)

// Run states.
const (
	StateQueued  = "queued"
	StateRunning = "running"
	StateDone    = "done"
	StateFailed  = "failed"
)

// ErrNotFound is returned for an unknown run id.
var ErrNotFound = errors.New("impact run not found")

// Run is one impact_runs row.
type Run struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Input       Input  `json:"input"`
	Label       string `json:"label"`
	State       string `json:"state"`
	Error       string `json:"error,omitempty"` // raw text (logs, CLI)
	// ErrorCode and ErrorMessage are what the screen shows (errors.go).
	ErrorCode    string   `json:"errorCode,omitempty"`
	ErrorMessage string   `json:"errorMessage,omitempty"`
	CreatedAt    string   `json:"createdAt"`
	FinishedAt   string   `json:"finishedAt,omitempty"`
	Graph        *Graph   `json:"graph,omitempty"`
	Summary      *Summary `json:"summary,omitempty"`
}

// Label is a one-line name of an input for lists. Source is shown as given
// (the picker sends the id): LabelIn names it.
func (in Input) Label() string {
	switch in.Kind {
	case KindDiff:
		base := in.Base
		if base == "" {
			base = i18n.T("srv.impact.label.default_base")
		}
		return fmt.Sprintf("%s %s…%s", in.Source, base, in.Head)
	case KindPR:
		if in.Source != "" {
			return fmt.Sprintf("%s PR #%d", in.Source, in.PR)
		}
		return fmt.Sprintf("PR #%d", in.PR)
	}
	return in.labelWith(nil)
}

// LabelIn is Label with the git source shown by name (names from
// SourceNames; an id it does not know stays as is).
func (in Input) LabelIn(names map[string]string) string {
	return in.named(names).Label()
}

func (in Input) named(names map[string]string) Input {
	if n, ok := names[in.Source]; ok {
		in.Source = n
	}
	return in
}

// SourceNames maps the workspace's git source ids to their names.
func SourceNames(ctx context.Context, db *sql.DB) (map[string]string, error) {
	list, err := git.List(ctx, db)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(list))
	for _, s := range list {
		names[s.ID] = s.Name
	}
	return names, nil
}

// labelWith names the picked symbols and files by the run's seeds
// ("nest-admin:src/user/password.dto.ts#UserPasswordDto") instead of
// "1 selected"; without seeds (not analyzed yet) it counts them. A branch
// or PR input keeps its own label (its seeds are what the diff touched).
func (in Input) labelWith(seeds []Node) string {
	if in.Kind != KindSymbols {
		return in.Label()
	}
	parts := append([]string{}, in.Targets...)
	n := len(in.SymbolIDs) + len(in.FileIDs)
	if n == 0 {
		return strings.Join(parts, ", ")
	}
	named := 0
	for _, s := range seeds {
		if named == n || named == maxLabelSeeds {
			break
		}
		if s.SymbolID == 0 && s.FileID == 0 {
			continue
		}
		name := s.Source + ":" + s.Path
		if s.Symbol != "" {
			name = s.Source + ":" + s.Symbol // symbol_path is "<path>#<name>"
		}
		parts = append(parts, name)
		named++
	}
	if rest := n - named; rest > 0 {
		parts = append(parts, i18n.T("srv.impact.label.selected", rest))
	}
	return strings.Join(parts, ", ")
}

// maxLabelSeeds: picked targets named in a run's label.
const maxLabelSeeds = 2

// Validate checks the input shape before a run is stored.
func (in Input) Validate() error {
	switch in.Kind {
	case KindSymbols:
		if len(in.Targets)+len(in.SymbolIDs)+len(in.FileIDs) == 0 {
			return badInput("srv.impact.bad.pick")
		}
	case KindDiff:
		// An empty base is the repository's default branch (seedFromGit).
		if in.Source == "" || in.Head == "" {
			return badInput("srv.impact.bad.diff_fields")
		}
		if in.Base != "" {
			if err := checkRev(in.Base); err != nil {
				return err
			}
		}
		if err := checkRev(in.Head); err != nil {
			return err
		}
	case KindPR:
		if in.PR <= 0 {
			return badInput("srv.impact.bad.pr_number")
		}
	default:
		return badInput("srv.impact.bad.kind", in.Kind)
	}
	if in.Depth < 0 || in.Depth > MaxDepth {
		return badInput("srv.impact.bad.depth", MaxDepth)
	}
	return nil
}

// Create stores a queued run.
func Create(ctx context.Context, db *sql.DB, workspaceID string, in Input) (Run, error) {
	if err := in.Validate(); err != nil {
		return Run{}, err
	}
	if in.Kind == KindDiff && in.Base == "" {
		// Named now so the run (and its label) says what it compared; a
		// source this server cannot read is left to the analysis.
		if src, err := findSource(ctx, db, in.Source); err == nil {
			in.Base = git.DefaultBranch(ctx, src.Path)
		}
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return Run{}, err
	}
	names, err := SourceNames(ctx, db)
	if err != nil {
		return Run{}, err
	}
	r := Run{ID: id.New(), WorkspaceID: workspaceID, Input: in, Label: in.LabelIn(names), State: StateQueued, CreatedAt: id.Now()}
	if _, err := db.ExecContext(ctx, `INSERT INTO impact_runs (id, workspace_id, input_json, prediction, graph_json, created_at, state)
		VALUES (?, ?, ?, ?, '{}', ?, ?)`, r.ID, workspaceID, string(raw), nullable(in.Prediction), r.CreatedAt, r.State); err != nil {
		return Run{}, fmt.Errorf("insert impact run: %w", err)
	}
	return r, nil
}

func nullable(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

// Execute runs a stored run: the graph, the optional L7 summary (client nil
// or input noLlm = deterministic only) and the prediction diff. A failure is
// stored on the run; bad input is not returned as an error (retrying would
// not help), other failures are.
func Execute(ctx context.Context, db *sql.DB, client *egress.Client, runID string) (Run, error) {
	r, err := Get(ctx, db, runID)
	if err != nil {
		return r, err
	}
	if err := setState(ctx, db, runID, StateRunning, ""); err != nil {
		return r, err
	}
	g, err := Analyze(ctx, db, r.Input)
	if err != nil {
		if ferr := setState(context.WithoutCancel(ctx), db, runID, StateFailed, err.Error()); ferr != nil {
			return r, errors.Join(err, ferr)
		}
		r.State, r.Error = StateFailed, err.Error()
		r.describe()
		if errors.Is(err, ErrBadInput) || errors.Is(err, ErrNoSnapshot) {
			return r, nil
		}
		return r, err
	}
	if strings.TrimSpace(r.Input.Prediction) != "" {
		g.Prediction = ComparePrediction(r.Input.Prediction, g)
	}
	var sum *Summary
	if client != nil && !r.Input.NoLLM && g.NoCodeChange == nil { // nothing to summarize
		s := Summarize(ctx, db, client, g)
		sum = &s
	}
	if err := finish(ctx, db, r, g, sum); err != nil {
		return r, err
	}
	return Get(ctx, db, runID)
}

func setState(ctx context.Context, db *sql.DB, runID, state, msg string) error {
	fin := any(nil)
	if state == StateDone || state == StateFailed {
		fin = id.Now()
	}
	_, err := db.ExecContext(ctx, `UPDATE impact_runs SET state = ?, error = ?, finished_at = ? WHERE id = ?`, state, nullable(msg), fin, runID)
	if err != nil {
		return fmt.Errorf("update impact run state: %w", err)
	}
	return nil
}

func finish(ctx context.Context, db *sql.DB, r Run, g Graph, sum *Summary) error {
	graph, err := json.Marshal(g)
	if err != nil {
		return err
	}
	var summary any
	if sum != nil {
		b, err := json.Marshal(sum)
		if err != nil {
			return err
		}
		summary = string(b)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE impact_runs SET graph_json = ?, summary_json = ?, state = ?, error = NULL, finished_at = ? WHERE id = ?`,
		string(graph), summary, StateDone, id.Now(), r.ID); err != nil {
		return fmt.Errorf("store impact graph: %w", err)
	}
	if g.Prediction != nil {
		payload, err := json.Marshal(map[string]any{"prediction": r.Input.Prediction, "input": r.Input.Label(), "diff": g.Prediction})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO learning_events (workspace_id, kind, ref_id, payload_json, at) VALUES (?, 'prediction_diff', ?, ?, ?)`,
			r.WorkspaceID, r.ID, string(payload), id.Now()); err != nil {
			return fmt.Errorf("record prediction diff: %w", err)
		}
	}
	return tx.Commit()
}

const runColumns = `id, workspace_id, input_json, state, COALESCE(error,''), created_at, COALESCE(finished_at,'')`

// Get returns a run with its graph and summary.
func Get(ctx context.Context, db *sql.DB, runID string) (Run, error) {
	var r Run
	var input, graph string
	var summary sql.NullString
	err := db.QueryRowContext(ctx, `SELECT `+runColumns+`, graph_json, summary_json FROM impact_runs WHERE id = ?`, runID).
		Scan(&r.ID, &r.WorkspaceID, &input, &r.State, &r.Error, &r.CreatedAt, &r.FinishedAt, &graph, &summary)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, fmt.Errorf("get impact run: %w", err)
	}
	if err := json.Unmarshal([]byte(input), &r.Input); err != nil {
		return r, fmt.Errorf("impact run input: %w", err)
	}
	names, err := SourceNames(ctx, db)
	if err != nil {
		return r, err
	}
	shown := r.Input.named(names)
	r.Label = shown.Label()
	r.describe()
	if r.State == StateDone {
		r.Graph = &Graph{}
		if err := json.Unmarshal([]byte(graph), r.Graph); err != nil {
			return r, fmt.Errorf("impact run graph: %w", err)
		}
		if shown.Base == "" && r.Graph.Diff != nil {
			shown.Base = r.Graph.Diff.Base // the default branch it resolved to
		}
		r.Label = shown.labelWith(r.Graph.Seeds)
	}
	if summary.Valid {
		r.Summary = &Summary{}
		if err := json.Unmarshal([]byte(summary.String), r.Summary); err != nil {
			return r, fmt.Errorf("impact run summary: %w", err)
		}
	}
	r.localize()
	return r, nil
}

// RunListItem is a run in the list (no graph), with its counts.
type RunListItem struct {
	Run
	Stats *GraphStats `json:"stats,omitempty"`
}

// List returns the newest runs first.
func List(ctx context.Context, db *sql.DB, limit int) ([]RunListItem, error) {
	if limit < 1 || limit > 200 {
		limit = 50
	}
	names, err := SourceNames(ctx, db)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT `+runColumns+`, json_extract(graph_json, '$.stats'), json_extract(graph_json, '$.seeds'),
		COALESCE(json_extract(graph_json, '$.diff.base'), '') FROM impact_runs
		ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list impact runs: %w", err)
	}
	defer rows.Close()
	out := []RunListItem{}
	for rows.Next() {
		var it RunListItem
		var input string
		var st, seeds sql.NullString
		var diffBase string
		if err := rows.Scan(&it.ID, &it.WorkspaceID, &input, &it.State, &it.Error, &it.CreatedAt, &it.FinishedAt, &st, &seeds, &diffBase); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(input), &it.Input); err != nil {
			return nil, fmt.Errorf("impact run input: %w", err)
		}
		shown := it.Input.named(names)
		if shown.Base == "" {
			shown.Base = diffBase
		}
		it.Label = shown.Label()
		if seeds.Valid {
			var ns []Node
			if err := json.Unmarshal([]byte(seeds.String), &ns); err != nil {
				return nil, fmt.Errorf("impact run seeds: %w", err)
			}
			it.Label = shown.labelWith(ns)
		}
		it.describe()
		if st.Valid {
			it.Stats = &GraphStats{}
			if err := json.Unmarshal([]byte(st.String), it.Stats); err != nil {
				return nil, fmt.Errorf("impact run stats: %w", err)
			}
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Rerun stores a new queued run with the same input (and prediction).
func Rerun(ctx context.Context, db *sql.DB, runID string) (Run, error) {
	r, err := Get(ctx, db, runID)
	if err != nil {
		return r, err
	}
	return Create(ctx, db, r.WorkspaceID, r.Input)
}
