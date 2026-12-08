package audit

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"testing"

	"github.com/forgen-team/atlas/internal/history"
	"github.com/forgen-team/atlas/internal/impact"
)

// The impact checks count co-change as of the measured PR's merge: the
// PR's own commits and later commits are left out, the year before counts.
func TestImpactCochangeAsOfMerge(t *testing.T) {
	db := newDB(t)
	commit := func(sha, at string, merge bool, files ...string) {
		run(t, db, `INSERT INTO commits (sha, source_id, authored_at, message, is_merge, files_changed) VALUES (?, 'SRC', ?, 'x', ?, ?)`, sha, at, merge, len(files))
		for _, f := range files {
			run(t, db, `INSERT INTO commit_files (source_id, sha, path, added, deleted) VALUES ('SRC', ?, ?, 1, 0)`, sha, f)
		}
	}
	n := history.CouplingSupport
	for i := range n {
		commit(fmt.Sprint("old", i), "2025-01-01T00:00:00Z", false, "a.ts", "stale.ts")                    // more than a year before the merge
		commit(fmt.Sprint("before", i), fmt.Sprintf("2026-10-%02dT00:00:00Z", i+1), false, "a.ts", "b.ts") // the year before: counts
		commit(fmt.Sprint("own", i), fmt.Sprintf("2026-10-%02dT00:00:00Z", i+10), false, "a.ts", "c.ts")   // the PR's own commits
		commit(fmt.Sprint("after", i), fmt.Sprintf("2026-11-%02dT00:00:00Z", i+21), false, "a.ts", "d.ts") // after the merge
	}
	commit("merge", "2026-11-20T00:00:00Z", true)
	var own []string
	for i := range n {
		own = append(own, fmt.Sprint("own", i))
	}
	g := fakeGit{commits: map[string][]string{"p..q": own}}
	pr := &pullRequest{externalID: "be#1", sourceID: "SRC", mergeSHA: "merge", parents: []string{"p", "q"}, createdAt: "2026-10-01T00:00:00Z"}
	lookup, err := newCochange(db).asOf(ctx, g, pr)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := lookup("SRC:a.ts")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Other != "SRC:b.ts" || rows[0].Support != n || rows[0].Confidence != 1 {
		t.Fatalf("couplings as of the merge = %+v", rows)
	}
	if other, _ := lookup("OTHER:a.ts"); len(other) != 0 {
		t.Fatalf("another source = %+v", other)
	}

	// Measure hands the lookup to the impact analysis.
	var seen []impact.CouplingRow
	e := &env{db: db, workspaceID: ws, p: Params{}.WithDefaults(), cochange: newCochange(db),
		deps: Deps{Git: g, Analyze: func(_ context.Context, _ *sql.DB, in impact.Input) (impact.Graph, error) {
			if in.Couplings == nil {
				t.Fatal("no co-change lookup")
			}
			seen, _ = in.Couplings("SRC:a.ts")
			return impact.Graph{Seeds: []impact.Node{node("be", "a.ts")}}, nil
		}}}
	pr.source, pr.files = "be", []FileChange{{"a.ts", 9}, {"b.ts", 1}}
	if _, ok, err := measurePR(ctx, e, pr, map[string]bool{"a.ts": true, "b.ts": true}); err != nil || !ok {
		t.Fatalf("measure: %v %v", ok, err)
	}
	if !reflect.DeepEqual(seen, rows) {
		t.Fatalf("analysis saw %+v", seen)
	}
}

// Same database, same params → the same impact numbers (co-change as of each merge included).
func TestImpactVersionAndDeterminism(t *testing.T) {
	db, deps := fixture(t)
	first, err := Measure(ctx, db, ws, testParams, deps)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{MImpactRecall, MImpactAt10, MImpactAt20} {
		if m := metricByKey(t, first, k); m.Version != ImpactVersion {
			t.Fatalf("%s version = %d", k, m.Version)
		}
	}
	again, err := Measure(ctx, db, ws, testParams, deps)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first.Metrics, again.Metrics) {
		t.Fatal("metrics differ between two runs")
	}
}
