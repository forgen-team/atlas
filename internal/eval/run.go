package eval

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/llm"
)

// JobKind is the jobs.kind of an evaluation run.
const JobKind = "eval"

// PilotSize is the pilot run's item count (D11: 10 questions first).
const PilotSize = 10

// Run states.
const (
	StateQueued  = "queued"
	StateRunning = "running"
	StateDone    = "done"
	StateFailed  = "failed"
)

// Options are what the user picks when starting a run.
type Options struct {
	Pilot  bool `json:"pilot"`
	Repeat int  `json:"repeat"` // 1 or 2 (2 = ask twice for the reproducibility metric)
	NoLLM  bool `json:"noLlm"`
}

// Config is the run's settings snapshot (eval_runs.config_json).
type Config struct {
	Options
	Provider      string   `json:"provider"`
	Model         string   `json:"model"`
	LLM           bool     `json:"llm"` // L6 would call a model (provider on, point on, not noLlm)
	SnapshotGroup string   `json:"snapshotGroup"`
	ItemIDs       []string `json:"itemIds"`
}

// Run is one eval_runs row with its progress.
type Run struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Config      Config `json:"config"`
	State       string `json:"state"`
	Error       string `json:"error,omitempty"`
	StartedAt   string `json:"startedAt"`
	FinishedAt  string `json:"finishedAt,omitempty"`
	Total       int    `json:"total"`
	Done        int    `json:"done"`
	Judged      int    `json:"judged"`
}

// Enqueuer is the job queue (workspace.Workspace.Jobs).
type Enqueuer interface {
	Enqueue(ctx context.Context, kind, workspaceID string, input any, inputHash string) (jobs.Job, bool, error)
}

// JobInput is the input of an eval job.
type JobInput struct {
	RunID string `json:"runId"`
}

// PickPilot takes up to n items round-robin over the types (in display
// order, oldest first within a type) so a pilot covers every type it can.
func PickPilot(items []Item, n int) []Item {
	byType := map[string][]Item{}
	for _, it := range items {
		byType[it.Type] = append(byType[it.Type], it)
	}
	var out []Item
	for round := 0; len(out) < n; round++ {
		added := false
		for _, t := range Types {
			if round < len(byType[t]) && len(out) < n {
				out = append(out, byType[t][round])
				added = true
			}
		}
		if !added {
			break
		}
	}
	return out
}

// Start snapshots the settings and the chosen items (each result row keeps
// its own copy of the item) and queues the run's job.
func Start(ctx context.Context, db *sql.DB, q Enqueuer, workspaceID string, opt Options) (Run, error) {
	if opt.Repeat == 0 {
		opt.Repeat = 1
	}
	if opt.Repeat != 1 && opt.Repeat != 2 {
		return Run{}, invalid("srv.eval.err.repeat")
	}
	items, err := ListItems(ctx, db, workspaceID)
	if err != nil {
		return Run{}, err
	}
	if len(items) == 0 {
		return Run{}, invalid("srv.eval.err.no_items")
	}
	if opt.Pilot {
		items = PickPilot(items, PilotSize)
	}
	cfg, err := snapshotConfig(ctx, db, opt, items)
	if err != nil {
		return Run{}, err
	}
	r := Run{ID: id.New(), WorkspaceID: workspaceID, Config: cfg, State: StateQueued, StartedAt: id.Now(), Total: len(items)}
	if err := insertRun(ctx, db, r, items); err != nil {
		return Run{}, err
	}
	if _, _, err := q.Enqueue(ctx, JobKind, workspaceID, JobInput{RunID: r.ID}, r.ID); err != nil {
		return r, errors.Join(err, setState(ctx, db, r.ID, StateFailed, err.Error()))
	}
	return r, nil
}

func snapshotConfig(ctx context.Context, db *sql.DB, opt Options, items []Item) (Config, error) {
	s, err := egress.Load(ctx, db)
	if err != nil {
		return Config{}, err
	}
	group, err := cards.CurrentSnapshotGroup(ctx, db)
	if err != nil {
		return Config{}, err
	}
	cfg := Config{Options: opt, Provider: s.Effective(), Model: s.Config(llm.Config{}).ModelFor(llm.L6),
		LLM: !opt.NoLLM && s.Enabled(llm.L6), SnapshotGroup: group, ItemIDs: make([]string, len(items))}
	for i, it := range items {
		cfg.ItemIDs[i] = it.ID
	}
	return cfg, nil
}

func insertRun(ctx context.Context, db *sql.DB, r Run, items []Item) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO eval_runs (id, workspace_id, config_json, started_at, state) VALUES (?, ?, ?, ?, ?)`,
		r.ID, r.WorkspaceID, mustJSON(r.Config), r.StartedAt, r.State); err != nil {
		return fmt.Errorf("eval: insert run: %w", err)
	}
	for i, it := range items {
		if _, err := tx.ExecContext(ctx, `INSERT INTO eval_results (run_id, item_id, turn_id, ord, item_json) VALUES (?, ?, '', ?, ?)`,
			r.ID, it.ID, i, mustJSON(it)); err != nil {
			return fmt.Errorf("eval: insert result: %w", err)
		}
	}
	return tx.Commit()
}

func setState(ctx context.Context, db *sql.DB, runID, state, errText string) error {
	var finished any
	if state == StateDone || state == StateFailed {
		finished = id.Now()
	}
	_, err := db.ExecContext(ctx, `UPDATE eval_runs SET state = ?, error = ?, finished_at = COALESCE(?, finished_at) WHERE id = ?`,
		state, nullable(errText), finished, runID)
	if err != nil {
		return fmt.Errorf("eval: set run state: %w", err)
	}
	return nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// JobHandler runs eval jobs; client builds the workspace's LLM client.
func JobHandler(client func(db *sql.DB) *egress.Client) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
		var in JobInput
		if err := json.Unmarshal(job.Input, &in); err != nil {
			return nil, fmt.Errorf("eval job input: %w", err)
		}
		r, err := Execute(ctx, db, client(db), in.RunID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"runId": r.ID, "state": r.State, "done": r.Done}, nil
	}
}

const runColumns = `r.id, r.workspace_id, r.config_json, r.started_at, COALESCE(r.finished_at,''), r.state, COALESCE(r.error,''),
	(SELECT COUNT(*) FROM eval_results x WHERE x.run_id = r.id),
	(SELECT COUNT(*) FROM eval_results x WHERE x.run_id = r.id AND (x.turn_id <> '' OR x.error IS NOT NULL)),
	(SELECT COUNT(*) FROM eval_results x WHERE x.run_id = r.id AND x.judged_at IS NOT NULL)`

// Get reads one run of the workspace.
func Get(ctx context.Context, db *sql.DB, workspaceID, runID string) (Run, error) {
	list, err := queryRuns(ctx, db, `r.id = ? AND r.workspace_id = ?`, 1, runID, workspaceID)
	if err != nil {
		return Run{}, err
	}
	if len(list) == 0 {
		return Run{}, fmt.Errorf("run %s: %w", runID, ErrNotFound)
	}
	return list[0], nil
}

// List returns the workspace's runs, newest first.
func List(ctx context.Context, db *sql.DB, workspaceID string, limit int) ([]Run, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return queryRuns(ctx, db, `r.workspace_id = ?`, limit, workspaceID)
}

func queryRuns(ctx context.Context, db *sql.DB, where string, limit int, args ...any) ([]Run, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+runColumns+` FROM eval_runs r WHERE `+where+
		` ORDER BY r.started_at DESC, r.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("eval: list runs: %w", err)
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		var cfg string
		if err := rows.Scan(&r.ID, &r.WorkspaceID, &cfg, &r.StartedAt, &r.FinishedAt, &r.State, &r.Error,
			&r.Total, &r.Done, &r.Judged); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(cfg), &r.Config); err != nil {
			return nil, fmt.Errorf("eval: run %s config: %w", r.ID, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
