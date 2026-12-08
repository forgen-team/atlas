package jobs

import (
	"context"
	"database/sql"
	"sync"
	"testing"

	"github.com/forgen-team/atlas/internal/id"
)

func init() {
	Follow("t-follow", "t-feed")
	Follow("t-follow", "t-feed2", "t-feed") // added, not repeated
}

func addRow(t *testing.T, db *sql.DB, kind, ws, state string) string {
	t.Helper()
	jid := id.New()
	if _, err := db.Exec(`INSERT INTO jobs (id, kind, workspace_id, state, created_at, input_json) VALUES (?, ?, ?, ?, ?, '{}')`,
		jid, kind, nullable(ws), state, id.Now()); err != nil {
		t.Fatal(err)
	}
	return jid
}

func countKind(t *testing.T, db *sql.DB, kind, state string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM jobs WHERE kind = ? AND state = ?`, kind, state).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Requests for the same follow-up job merge into the queued one, also when
// they come at once; another input or workspace, or a running job, does not.
func TestQueueMerges(t *testing.T) {
	db := openDB(t)
	ctx := waitCtx(t)
	if got := follows["t-follow"]; len(got) != 2 {
		t.Fatalf("follows %v", got)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := Queue(ctx, db, "t-follow", "ws", map[string]string{"workspaceId": "ws"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := countKind(t, db, "t-follow", Queued); n != 1 {
		t.Fatalf("queued %d, want 1", n)
	}
	if created, err := Queue(ctx, db, "t-follow", "ws", map[string]string{"workspaceId": "ws", "x": "1"}); err != nil || !created {
		t.Fatalf("other input: %v %v", created, err)
	}
	if created, err := Queue(ctx, db, "t-follow", "ws2", map[string]string{"workspaceId": "ws"}); err != nil || !created {
		t.Fatalf("other workspace: %v %v", created, err)
	}
	if _, err := db.Exec(`UPDATE jobs SET state = ? WHERE kind = ?`, Running, "t-follow"); err != nil {
		t.Fatal(err)
	}
	if created, err := Queue(ctx, db, "t-follow", "ws", map[string]string{"workspaceId": "ws"}); err != nil || !created {
		t.Fatalf("while one runs a new one is queued: %v %v", created, err)
	}
	if _, err := Queue(ctx, db, "echo", "ws", nil); err == nil {
		t.Error("a kind not registered with Follow must be refused")
	}
}

// Runner.Enqueue of a follow-up job returns the queued one with the same input.
func TestEnqueueMergesFollow(t *testing.T) {
	db := openDB(t)
	ctx := waitCtx(t)
	r := NewRunner(db, map[string]Handler{"t-follow": func(context.Context, *sql.DB, Job) (any, error) { return nil, nil }}, 1)
	in := map[string]string{"workspaceId": "ws"}
	if _, err := Queue(ctx, db, "t-follow", "ws", in); err != nil {
		t.Fatal(err)
	}
	j, created, err := r.Enqueue(ctx, "t-follow", "ws", in, "cli:"+id.New())
	if err != nil || created || j.ID == "" {
		t.Fatalf("enqueue: %+v created=%v err=%v", j, created, err)
	}
	if _, created, err := r.Enqueue(ctx, "t-follow", "ws", map[string]string{"workspaceId": "ws", "opt": "1"}, "cli:"+id.New()); err != nil || !created {
		t.Fatalf("other input must be its own job: %v %v", created, err)
	}
}

// A follow-up job is not claimed while a job it follows is queued or running
// in its workspace, nor while one of its own kind runs there.
func TestClaimHoldsFollow(t *testing.T) {
	db := openDB(t)
	ctx := waitCtx(t)
	noop := func(context.Context, *sql.DB, Job) (any, error) { return nil, nil }
	r := NewRunner(db, map[string]Handler{"t-follow": noop, "t-feed": noop, "t-feed2": noop}, 1)
	claim := func() string {
		t.Helper()
		j, err := r.claim(ctx)
		if err == sql.ErrNoRows {
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		return j.ID
	}
	set := func(jid, state string) {
		t.Helper()
		if _, err := db.Exec(`UPDATE jobs SET state = ? WHERE id = ?`, state, jid); err != nil {
			t.Fatal(err)
		}
	}
	follow := addRow(t, db, "t-follow", "ws", Queued)
	feed := addRow(t, db, "t-feed2", "ws", Running)
	other := addRow(t, db, "t-feed", "ws2", Queued) // another workspace: does not hold ws
	if got := claim(); got != other {
		t.Fatalf("claimed %q, want the other workspace's feed job", got)
	}
	set(other, Done)
	if got := claim(); got != "" {
		t.Fatalf("claimed %q while its feed job runs", got)
	}
	set(feed, Done)
	late := addRow(t, db, "t-feed", "ws", Queued) // a feed job queued later also holds it
	if got := claim(); got != late {
		t.Fatalf("claimed %q, want the feed job first", got)
	}
	set(late, Done)
	if got := claim(); got != follow {
		t.Fatalf("claimed %q, want the follow-up job", got)
	}
	next := addRow(t, db, "t-follow", "ws", Queued)
	if got := claim(); got != "" {
		t.Fatalf("claimed %q while the same kind runs", got)
	}
	set(follow, Done)
	if got := claim(); got != next {
		t.Fatalf("claimed %q, want the next run", got)
	}
}
