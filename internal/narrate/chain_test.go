package narrate

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/policy"
)

// chainCounter counts the runs of each chained kind and the most that ran at once.
type chainCounter struct {
	mu      sync.Mutex
	runs    map[string]int
	now     map[string]int
	maxConc map[string]int
}

func (c *chainCounter) wrap(kind string, h jobs.Handler, work time.Duration) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, j jobs.Job) (any, error) {
		// The real handler (any wait for earlier jobs is inside it). On the
		// empty workspace graph fails with "no extracted snapshot": that is
		// not under test, and a retry would count as another run.
		res, _ := h(ctx, db, j)
		c.mu.Lock()
		c.runs[kind]++
		c.now[kind]++
		c.maxConc[kind] = max(c.maxConc[kind], c.now[kind])
		c.mu.Unlock()
		time.Sleep(work)
		c.mu.Lock()
		c.now[kind]--
		c.mu.Unlock()
		return res, nil
	}
}

// chainRunner runs fake extract jobs (each sleeps its input's duration, then
// queues what follows like the real one) and the real graph, policy and
// journey handlers on an empty workspace, with the app's 4 workers; a run
// takes graphWork (graph), 150ms (policy) or 50ms (journey) more.
func chainRunner(t *testing.T, db *sql.DB, graphWork time.Duration) (*jobs.Runner, *chainCounter) {
	t.Helper()
	c := &chainCounter{runs: map[string]int{}, now: map[string]int{}, maxConc: map[string]int{}}
	fakeExtract := func(ctx context.Context, db *sql.DB, j jobs.Job) (any, error) {
		var d time.Duration
		if err := json.Unmarshal(j.Input, &d); err != nil {
			return nil, err
		}
		time.Sleep(d)
		return nil, extract.AfterDone(ctx, db, j.WorkspaceID)
	}
	r := jobs.NewRunner(db, map[string]jobs.Handler{
		extract.JobKind:      c.wrap(extract.JobKind, fakeExtract, 0),
		graph.JobKind:        c.wrap(graph.JobKind, graph.JobHandler, graphWork),
		policy.JobKind:       c.wrap(policy.JobKind, policy.JobHandler, 150*time.Millisecond),
		JourneyJobKind:       c.wrap(JourneyJobKind, JourneyJobHandler(nil), 50*time.Millisecond),
		FeatureGroupsJobKind: c.wrap(FeatureGroupsJobKind, FeatureGroupsJobHandler(nil), 0),
	}, 4)
	return r, c
}

// waitIdle waits until no job is queued or running.
func waitIdle(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()
	for {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE state IN (?, ?)`, jobs.Queued, jobs.Running).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("jobs still pending: %v", ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func enqueueExtract(t *testing.T, ctx context.Context, r *jobs.Runner, d time.Duration) {
	t.Helper()
	if _, _, err := r.Enqueue(ctx, extract.JobKind, ws, d, "x:"+id.New()); err != nil {
		t.Fatal(err)
	}
}

// One sync of three repositories finishes three extract jobs at different
// times; each asks for the graph, policy and journey jobs. Each must run
// once, after all three, never two at a time.
func TestExtractChainRunsEachFollowerOnce(t *testing.T) {
	db := openDB(t)
	client(t, db, newFake(t, func(int, string, string) string { return journeyFake }), nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, c := chainRunner(t, db, 150*time.Millisecond)
	for _, d := range []time.Duration{20, 300, 600} {
		enqueueExtract(t, ctx, r, d*time.Millisecond)
	}
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	waitIdle(t, ctx, db)
	for _, k := range []string{graph.JobKind, policy.JobKind, JourneyJobKind} {
		if c.runs[k] != 1 || c.maxConc[k] != 1 {
			t.Errorf("%s ran %d times (at most %d at once), want once", k, c.runs[k], c.maxConc[k])
		}
	}
}

// An extract that finishes while the graph job runs gets one more graph run
// after it, not one beside it.
func TestExtractDuringGraphRunsGraphAgainAfter(t *testing.T) {
	db := openDB(t)
	client(t, db, newFake(t, func(int, string, string) string { return journeyFake }), nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, c := chainRunner(t, db, 1500*time.Millisecond)
	if err := r.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	enqueueExtract(t, ctx, r, 0)
	for { // wait for the graph run to start
		c.mu.Lock()
		started := c.now[graph.JobKind] > 0
		c.mu.Unlock()
		if started {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("graph job did not start")
		case <-time.After(5 * time.Millisecond):
		}
	}
	enqueueExtract(t, ctx, r, 0)
	enqueueExtract(t, ctx, r, 0)
	waitIdle(t, ctx, db)
	if c.runs[graph.JobKind] != 2 || c.maxConc[graph.JobKind] != 1 {
		t.Errorf("graph ran %d times (at most %d at once), want 2 one after the other", c.runs[graph.JobKind], c.maxConc[graph.JobKind])
	}
	if c.maxConc[policy.JobKind] != 1 || c.runs[policy.JobKind] > 2 {
		t.Errorf("policy ran %d times (at most %d at once)", c.runs[policy.JobKind], c.maxConc[policy.JobKind])
	}
}
