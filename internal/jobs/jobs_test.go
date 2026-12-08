package jobs

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(context.Background(), wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	return s.DB()
}

func waitCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestRunAndDedupe(t *testing.T) {
	db := openDB(t)
	var calls atomic.Int32
	r := NewRunner(db, map[string]Handler{"echo": func(_ context.Context, _ *sql.DB, j Job) (any, error) {
		calls.Add(1)
		return map[string]string{"in": string(j.Input)}, nil
	}}, 2)
	ctx := waitCtx(t)
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	a, created, err := r.Enqueue(ctx, "echo", "ws", map[string]int{"x": 1}, "h1")
	if err != nil || !created {
		t.Fatalf("enqueue: created=%v err=%v", created, err)
	}
	done, err := r.Wait(ctx, []string{a.ID})
	if err != nil || done[0].State != Done || len(done[0].Result) == 0 {
		t.Fatalf("wait: %+v err=%v", done, err)
	}
	b, created, err := r.Enqueue(ctx, "echo", "ws", map[string]int{"x": 1}, "h1")
	if err != nil || created || b.ID != a.ID {
		t.Fatalf("same input hash must reuse the done job: created=%v id=%s err=%v", created, b.ID, err)
	}
	if _, _, err := r.Enqueue(ctx, "nope", "ws", nil, ""); err == nil {
		t.Error("unknown kind must be refused")
	}
	if calls.Load() != 1 {
		t.Errorf("handler ran %d times, want 1", calls.Load())
	}
}

func TestRetryThenFail(t *testing.T) {
	db := openDB(t)
	r := NewRunner(db, map[string]Handler{"bad": func(context.Context, *sql.DB, Job) (any, error) {
		return nil, errors.New("boom")
	}}, 1)
	ctx := waitCtx(t)
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	j, _, err := r.Enqueue(ctx, "bad", "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Wait(ctx, []string{j.ID})
	if err != nil {
		t.Fatal(err)
	}
	if out[0].State != Failed || out[0].Attempts != MaxAttempts || out[0].LastError != "boom" {
		t.Fatalf("got %+v", out[0])
	}
	// A failed job does not block a new one with the same hash.
	if _, created, err := r.Enqueue(ctx, "bad", "", nil, ""); err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
}

// A process that stopped mid-job leaves state=running; the next start puts it
// back in the queue and runs it.
func TestRecoverAfterRestart(t *testing.T) {
	db := openDB(t)
	if _, err := db.Exec(`INSERT INTO jobs (id, kind, state, attempts, created_at, started_at, input_json)
		VALUES ('j1', 'echo', 'running', 1, '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:01.000Z', '{}')`); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(db, map[string]Handler{"echo": func(context.Context, *sql.DB, Job) (any, error) { return "ok", nil }}, 1)
	ctx := waitCtx(t)
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	out, err := r.Wait(ctx, []string{"j1"})
	if err != nil {
		t.Fatal(err)
	}
	if out[0].State != Done || out[0].Attempts != 2 {
		t.Fatalf("got %+v", out[0])
	}
}

// Stop cancels a running handler; the job goes back to the queue without
// using up an attempt.
func TestStopRequeues(t *testing.T) {
	db := openDB(t)
	started := make(chan struct{})
	r := NewRunner(db, map[string]Handler{"slow": func(ctx context.Context, _ *sql.DB, _ Job) (any, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}, 1)
	ctx := waitCtx(t)
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	j, _, err := r.Enqueue(ctx, "slow", "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	<-started
	r.Stop()
	got, err := Get(ctx, db, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != Queued || got.Attempts != 0 {
		t.Fatalf("got %+v", got)
	}
	list, err := List(ctx, db, 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %d err=%v", len(list), err)
	}
}
