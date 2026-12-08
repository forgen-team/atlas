// Package jobs is the single-process job queue on the workspace database's
// jobs table (design §5.1): kinds with handlers, states queued → running →
// done|failed, attempts, idempotent input_hash, N workers, and recovery of
// jobs left running by a stopped process.
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/forgen-team/atlas/internal/id"
)

// Job states.
const (
	Queued  = "queued"
	Running = "running"
	Done    = "done"
	Failed  = "failed"
)

// MaxAttempts is how many times a failing job runs before it is marked failed.
const MaxAttempts = 3

// pollEvery bounds how long an idle worker waits before looking again (jobs
// queued by another process are only seen by polling).
const pollEvery = time.Second

// Job is one row of the jobs table.
type Job struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	WorkspaceID string          `json:"workspaceId,omitempty"`
	InputHash   string          `json:"inputHash,omitempty"`
	State       string          `json:"state"`
	Attempts    int             `json:"attempts"`
	LastError   string          `json:"lastError,omitempty"`
	CreatedAt   string          `json:"createdAt"`
	StartedAt   string          `json:"startedAt,omitempty"`
	FinishedAt  string          `json:"finishedAt,omitempty"`
	Input       json.RawMessage `json:"input"`
	Result      json.RawMessage `json:"result,omitempty"`
}

// Terminal reports whether the job will not run again.
func (j Job) Terminal() bool { return j.State == Done || j.State == Failed }

// Handler runs one job of a kind; the result is stored as JSON in result_json.
type Handler func(ctx context.Context, db *sql.DB, job Job) (result any, err error)

// Runner runs queued jobs of the known kinds on one database.
type Runner struct {
	db       *sql.DB
	handlers map[string]Handler
	workers  int
	wake     chan struct{}
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

// NewRunner makes a runner; workers < 1 means 1.
func NewRunner(db *sql.DB, handlers map[string]Handler, workers int) *Runner {
	return &Runner{db: db, handlers: handlers, workers: max(workers, 1), wake: make(chan struct{}, 1)}
}

// Handles reports whether the runner has a handler for kind.
func (r *Runner) Handles(kind string) bool {
	_, ok := r.handlers[kind]
	return ok
}

// RecoverNotice logs how many jobs a start put back in the queue. The CLI
// turns it off: the line landed in the middle of `atlas init`'s progress
// lines, and re-running a command is the normal way to resume (oss-r4 S2).
var RecoverNotice = true

// Start recovers jobs left running by a previous process and starts the workers.
func (r *Runner) Start(ctx context.Context) error {
	n, err := Recover(ctx, r.db)
	if err != nil {
		return err
	}
	if n > 0 && RecoverNotice {
		log.Printf("jobs: %d running job(s) from a previous run put back in the queue", n)
	}
	ctx, r.cancel = context.WithCancel(ctx)
	for range r.workers {
		r.wg.Add(1)
		go r.work(ctx)
	}
	return nil
}

// Stop cancels running handlers (their jobs go back to the queue) and waits for the workers.
func (r *Runner) Stop() {
	if r.cancel == nil {
		return
	}
	r.cancel()
	r.wg.Wait()
}

// Recover puts jobs in state running back to queued. Only call it when no
// other process is working on this database.
func Recover(ctx context.Context, db *sql.DB) (int64, error) {
	res, err := db.ExecContext(ctx, `UPDATE jobs SET state = ?, started_at = NULL WHERE state = ?`, Queued, Running)
	if err != nil {
		return 0, fmt.Errorf("recover jobs: %w", err)
	}
	return res.RowsAffected()
}

// Enqueue adds a job unless one with the same kind and input hash is queued,
// running or done (then that job is returned and created is false). A failed
// job with the same hash does not block a new one. A follow-up job (Follow)
// also merges into a queued one of its kind with the same input.
func (r *Runner) Enqueue(ctx context.Context, kind, workspaceID string, input any, inputHash string) (job Job, created bool, err error) {
	if _, ok := r.handlers[kind]; !ok {
		return Job{}, false, fmt.Errorf("no handler for job kind %q", kind)
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return Job{}, false, fmt.Errorf("job input: %w", err)
	}
	if IsFollow(kind) {
		if j, ok, err := queuedFollow(ctx, r.db, kind, workspaceID, raw); ok || err != nil {
			return j, false, err
		}
	}
	if inputHash != "" {
		job, err = scanJob(r.db.QueryRowContext(ctx, selectJob+` WHERE kind = ? AND input_hash = ? AND state != ? ORDER BY created_at DESC LIMIT 1`,
			kind, inputHash, Failed))
		if err == nil {
			return job, false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Job{}, false, err
		}
	}
	job = Job{ID: id.New(), Kind: kind, WorkspaceID: workspaceID, InputHash: inputHash, State: Queued, CreatedAt: id.Now(), Input: raw}
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO jobs (id, kind, workspace_id, input_hash, state, created_at, input_json) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		job.ID, job.Kind, nullable(workspaceID), nullable(inputHash), job.State, job.CreatedAt, string(raw)); err != nil {
		return Job{}, false, fmt.Errorf("insert job: %w", err)
	}
	select {
	case r.wake <- struct{}{}:
	default:
	}
	return job, true, nil
}

// Wait polls until every listed job is done or failed and returns them in order.
func (r *Runner) Wait(ctx context.Context, ids []string) ([]Job, error) {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		out := make([]Job, 0, len(ids))
		for _, jid := range ids {
			j, err := Get(ctx, r.db, jid)
			if err != nil {
				return nil, err
			}
			out = append(out, j)
		}
		if allTerminal(out) {
			return out, nil
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-tick.C:
		}
	}
}

func allTerminal(js []Job) bool {
	for _, j := range js {
		if !j.Terminal() {
			return false
		}
	}
	return true
}

func (r *Runner) work(ctx context.Context) {
	defer r.wg.Done()
	for ctx.Err() == nil {
		job, err := r.claim(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			r.idle(ctx)
			continue
		}
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("jobs: claim: %v", err)
				r.idle(ctx)
			}
			continue
		}
		r.run(ctx, job)
	}
}

func (r *Runner) idle(ctx context.Context) {
	t := time.NewTimer(pollEvery)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-r.wake:
	case <-t.C:
	}
}

// claim atomically moves the oldest queued job of a known kind to running,
// skipping follow-up jobs that must wait (follow.go).
func (r *Runner) claim(ctx context.Context) (Job, error) {
	if len(r.handlers) == 0 {
		return Job{}, sql.ErrNoRows
	}
	kinds := make([]any, 0, len(r.handlers)+2)
	kinds = append(kinds, Running, id.Now())
	for k := range r.handlers {
		kinds = append(kinds, k)
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(r.handlers)), ",")
	blocked, args := blockedClause()
	return scanJob(r.db.QueryRowContext(ctx, `
		UPDATE jobs SET state = ?, attempts = attempts + 1, started_at = ?, finished_at = NULL
		WHERE id = (SELECT id FROM jobs j WHERE state = 'queued' AND kind IN (`+placeholders+`)`+blocked+` ORDER BY created_at, id LIMIT 1)
		RETURNING `+jobColumns, append(kinds, args...)...))
}

func (r *Runner) run(ctx context.Context, job Job) {
	result, err := r.call(ctx, job)
	// Record the outcome even when ctx was just cancelled.
	bg := context.WithoutCancel(ctx)
	switch {
	case err != nil && ctx.Err() != nil:
		// Stopped mid-run: back to the queue, this attempt does not count.
		r.exec(bg, `UPDATE jobs SET state = ?, attempts = attempts - 1, started_at = NULL WHERE id = ?`, Queued, job.ID)
	case err != nil:
		state := Queued
		if job.Attempts >= MaxAttempts {
			state = Failed
		}
		log.Printf("jobs: %s %s attempt %d: %v", job.Kind, job.ID, job.Attempts, err)
		r.exec(bg, `UPDATE jobs SET state = ?, last_error = ?, finished_at = ? WHERE id = ?`, state, err.Error(), id.Now(), job.ID)
	default:
		raw, merr := json.Marshal(result)
		if merr != nil {
			r.exec(bg, `UPDATE jobs SET state = ?, last_error = ?, finished_at = ? WHERE id = ?`, Failed, "result: "+merr.Error(), id.Now(), job.ID)
			return
		}
		r.exec(bg, `UPDATE jobs SET state = ?, result_json = ?, last_error = NULL, finished_at = ? WHERE id = ?`, Done, string(raw), id.Now(), job.ID)
	}
}

// call runs the handler, turning a panic into an error.
func (r *Runner) call(ctx context.Context, job Job) (result any, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return r.handlers[job.Kind](ctx, r.db, job)
}

func (r *Runner) exec(ctx context.Context, q string, args ...any) {
	if _, err := r.db.ExecContext(ctx, q, args...); err != nil {
		log.Printf("jobs: update state: %v", err)
	}
}

const jobColumns = `id, kind, COALESCE(workspace_id,''), COALESCE(input_hash,''), state, attempts, COALESCE(last_error,''),
	created_at, COALESCE(started_at,''), COALESCE(finished_at,''), input_json, COALESCE(result_json,'')`

const selectJob = `SELECT ` + jobColumns + ` FROM jobs`

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var input, result string
	err := row.Scan(&j.ID, &j.Kind, &j.WorkspaceID, &j.InputHash, &j.State, &j.Attempts, &j.LastError,
		&j.CreatedAt, &j.StartedAt, &j.FinishedAt, &input, &result)
	if err != nil {
		return Job{}, err
	}
	j.Input = json.RawMessage(input)
	if result != "" {
		j.Result = json.RawMessage(result)
	}
	return j, nil
}

// Get reads one job.
func Get(ctx context.Context, db *sql.DB, jobID string) (Job, error) {
	j, err := scanJob(db.QueryRowContext(ctx, selectJob+` WHERE id = ?`, jobID))
	if err != nil {
		return Job{}, fmt.Errorf("job %s: %w", jobID, err)
	}
	return j, nil
}

// List returns the newest jobs first (limit < 1 means 100).
func List(ctx context.Context, db *sql.DB, limit int) ([]Job, error) {
	if limit < 1 {
		limit = 100
	}
	rows, err := db.QueryContext(ctx, selectJob+` ORDER BY created_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
