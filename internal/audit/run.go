package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
)

// JobKind is the jobs.kind of an audit run.
const JobKind = "audit"

// Run states.
const (
	StateQueued  = "queued"
	StateRunning = "running"
	StateDone    = "done"
	StateFailed  = "failed"
)

// Triggers.
const (
	TriggerManual = "manual"
	TriggerDaily  = "daily"
)

// ErrNotFound is returned for an unknown run id.
var ErrNotFound = errors.New("audit run not found")

// Run is one audit_runs row.
type Run struct {
	ID          string  `json:"id"`
	WorkspaceID string  `json:"workspaceId"`
	State       string  `json:"state"`
	Error       string  `json:"error,omitempty"`
	Trigger     string  `json:"trigger"`
	StartedAt   string  `json:"startedAt"`
	FinishedAt  string  `json:"finishedAt,omitempty"`
	Params      Params  `json:"params"`
	Report      *Report `json:"report,omitempty"`
}

// Enqueuer is the job queue (jobs.Runner).
type Enqueuer interface {
	Enqueue(ctx context.Context, kind, workspaceID string, input any, inputHash string) (jobs.Job, bool, error)
}

// JobInput is the audit job's input.
type JobInput struct {
	RunID string `json:"runId"`
}

// Start records a queued run and queues its job. A run already queued or
// running is returned instead of starting a second one.
func Start(ctx context.Context, db *sql.DB, q Enqueuer, workspaceID string, p Params, trigger string) (Run, error) {
	if r, err := active(ctx, db, workspaceID); err != nil || r != nil {
		if r != nil {
			return *r, err
		}
		return Run{}, err
	}
	if trigger == "" {
		trigger = TriggerManual
	}
	r := Run{ID: id.New(), WorkspaceID: workspaceID, State: StateQueued, Trigger: trigger, StartedAt: id.Now(), Params: p.WithDefaults()}
	raw, err := json.Marshal(r.Params)
	if err != nil {
		return Run{}, err
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO audit_runs (id, workspace_id, state, trigger, started_at, params_json) VALUES (?, ?, ?, ?, ?, ?)`,
		r.ID, r.WorkspaceID, r.State, r.Trigger, r.StartedAt, string(raw)); err != nil {
		return Run{}, fmt.Errorf("audit: insert run: %w", err)
	}
	if _, _, err := q.Enqueue(ctx, JobKind, workspaceID, JobInput{RunID: r.ID}, r.ID); err != nil {
		return r, errors.Join(err, finish(ctx, db, r.ID, StateFailed, err.Error(), nil))
	}
	return r, nil
}

func active(ctx context.Context, db *sql.DB, workspaceID string) (*Run, error) {
	list, err := query(ctx, db, `WHERE workspace_id = ? AND state IN ('queued','running') ORDER BY started_at DESC, id DESC LIMIT 1`, workspaceID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// Execute measures the run and stores the report.
func Execute(ctx context.Context, db *sql.DB, deps Deps, runID string) (Run, error) {
	r, err := Get(ctx, db, runID)
	if err != nil {
		return r, err
	}
	if _, err := db.ExecContext(ctx, `UPDATE audit_runs SET state = ? WHERE id = ?`, StateRunning, runID); err != nil {
		return r, fmt.Errorf("audit: set running: %w", err)
	}
	rep, err := Measure(ctx, db, r.WorkspaceID, r.Params, deps)
	if err != nil {
		if ctx.Err() != nil {
			return r, err // back to the queue with the job
		}
		return r, errors.Join(err, finish(ctx, db, runID, StateFailed, err.Error(), nil))
	}
	if err := finish(ctx, db, runID, StateDone, "", &rep); err != nil {
		return r, err
	}
	return Get(ctx, db, runID)
}

func finish(ctx context.Context, db *sql.DB, runID, state, errText string, rep *Report) error {
	var metrics any
	if rep != nil {
		raw, err := json.Marshal(rep)
		if err != nil {
			return err
		}
		metrics = string(raw)
	}
	var e any
	if errText != "" {
		e = errText
	}
	if _, err := db.ExecContext(context.WithoutCancel(ctx), `UPDATE audit_runs SET state = ?, error = ?, finished_at = ?, metrics_json = ? WHERE id = ?`,
		state, e, id.Now(), metrics, runID); err != nil {
		return fmt.Errorf("audit: finish run: %w", err)
	}
	return nil
}

// JobHandler runs audit jobs with the given dependencies.
func JobHandler(deps Deps) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
		var in JobInput
		if err := json.Unmarshal(job.Input, &in); err != nil {
			return nil, fmt.Errorf("audit job input: %w", err)
		}
		r, err := Execute(ctx, db, deps, in.RunID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"runId": r.ID, "state": r.State}, nil
	}
}

const runColumns = `id, workspace_id, state, COALESCE(error,''), trigger, started_at, COALESCE(finished_at,''), params_json, COALESCE(metrics_json,'')`

func query(ctx context.Context, db *sql.DB, where string, args ...any) ([]Run, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+runColumns+` FROM audit_runs `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("audit: list runs: %w", err)
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		var params, metrics string
		if err := rows.Scan(&r.ID, &r.WorkspaceID, &r.State, &r.Error, &r.Trigger, &r.StartedAt, &r.FinishedAt, &params, &metrics); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(params), &r.Params); err != nil {
			return nil, fmt.Errorf("audit run %s params: %w", r.ID, err)
		}
		if metrics != "" {
			var rep Report
			if err := json.Unmarshal([]byte(metrics), &rep); err != nil {
				return nil, fmt.Errorf("audit run %s metrics: %w", r.ID, err)
			}
			r.Report = &rep
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Get reads one run.
func Get(ctx context.Context, db *sql.DB, runID string) (Run, error) {
	list, err := query(ctx, db, `WHERE id = ?`, runID)
	if err != nil {
		return Run{}, err
	}
	if len(list) == 0 {
		return Run{}, fmt.Errorf("%w: %s", ErrNotFound, runID)
	}
	return list[0], nil
}

// MaxListed is how many runs List returns at most.
const MaxListed = 30

// List returns the newest runs first (limit < 1 or > MaxListed means MaxListed).
func List(ctx context.Context, db *sql.DB, workspaceID string, limit int) ([]Run, error) {
	if limit < 1 || limit > MaxListed {
		limit = MaxListed
	}
	return query(ctx, db, `WHERE workspace_id = ? ORDER BY started_at DESC, id DESC LIMIT ?`, workspaceID, limit)
}

// SettingDaily is the settings key of the daily run switch ("off" turns it off).
const SettingDaily = "audit_daily"

// Daily reports whether the daily run is on (default on).
func Daily(ctx context.Context, db *sql.DB) (bool, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, SettingDaily).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("audit: read setting: %w", err)
	}
	return v != "off", nil
}

// SetDaily turns the daily run on or off.
func SetDaily(ctx context.Context, db *sql.DB, on bool) error {
	v := "on"
	if !on {
		v = "off"
	}
	_, err := db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, SettingDaily, v)
	return err
}

// DailyEvery is the gap between daily runs.
const DailyEvery = 24 * time.Hour

// Due reports whether a daily run should start now: the switch is on, no run
// is queued or running, and the newest run started at least DailyEvery ago.
func Due(ctx context.Context, db *sql.DB, workspaceID string, now time.Time) (bool, error) {
	on, err := Daily(ctx, db)
	if err != nil || !on {
		return false, err
	}
	list, err := List(ctx, db, workspaceID, 1)
	if err != nil || len(list) == 0 {
		return err == nil, err
	}
	last := list[0]
	if last.State == StateQueued || last.State == StateRunning {
		return false, nil
	}
	t, err := time.Parse("2006-01-02T15:04:05.000Z", last.StartedAt)
	if err != nil {
		return true, nil
	}
	return now.Sub(t) >= DailyEvery, nil
}
