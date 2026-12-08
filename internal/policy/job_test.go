package policy

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/history"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
)

func addJob(t *testing.T, db *sql.DB, kind, state string) string {
	t.Helper()
	jid := id.New()
	mustExec(t, db, `INSERT INTO jobs (id, kind, workspace_id, input_hash, state, created_at, input_json) VALUES (?, ?, ?, ?, ?, ?, '{}')`,
		jid, kind, ws, id.New(), state, id.Now())
	time.Sleep(2 * time.Millisecond) // distinct created_at
	return jid
}

func countJobs(t *testing.T, db *sql.DB, state string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM jobs WHERE kind = ? AND state = ?`, JobKind, state).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A sync of seven repositories finishes seven extract jobs; each one's done
// hook asks for a policy job, and only one is queued.
func TestSevenExtractsQueueOnePolicyJob(t *testing.T) {
	db := openDB(t)
	for range 7 {
		addJob(t, db, extract.JobKind, jobs.Done)
		if err := Queue(ctx, db, ws); err != nil {
			t.Fatal(err)
		}
	}
	if n := countJobs(t, db, jobs.Queued); n != 1 {
		t.Fatalf("queued policy jobs: %d, want 1", n)
	}
	// Once it runs, the next sync queues a new one.
	mustExec(t, db, `UPDATE jobs SET state = ? WHERE kind = ?`, jobs.Running, JobKind)
	if err := Queue(ctx, db, ws); err != nil {
		t.Fatal(err)
	}
	if n := countJobs(t, db, jobs.Queued); n != 1 {
		t.Fatalf("after start: queued %d, want 1", n)
	}
}

// A sync's history job that is still queued or running holds the policy job
// back, so the score sees every repository's churn (init race, B4 r9).
func TestPolicyWaitsForHistory(t *testing.T) {
	db := openDB(t)
	hist := addJob(t, db, history.JobKind, jobs.Running)
	if err := Queue(ctx, db, ws); err != nil {
		t.Fatal(err)
	}
	ran := make(chan struct{}, 1)
	r := jobs.NewRunner(db, map[string]jobs.Handler{JobKind: func(context.Context, *sql.DB, jobs.Job) (any, error) {
		ran <- struct{}{}
		return nil, nil
	}}, 1)
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := r.Start(rctx); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	select {
	case <-ran:
		t.Fatal("policy ran while a history job of the workspace runs")
	case <-time.After(1500 * time.Millisecond):
	}
	mustExec(t, db, `UPDATE jobs SET state = ? WHERE id = ?`, jobs.Done, hist)
	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Fatal("policy did not run after history finished")
	}
}
