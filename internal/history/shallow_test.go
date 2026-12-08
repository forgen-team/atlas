package history

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
)

// R4-U2: a depth-1 clone whose only commit is "fix: …" made every file a
// hotfix. The boundary commit of a shallow clone (its parents were not
// fetched) must not count as a change; deepening the clone later must
// bring the real history in even though HEAD did not move.
func TestShallowBoundaryIsNotAChange(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	up := repo{t: t, dir: t.TempDir(), now: now}
	up.git(nil, "init", "-q", "-b", "main")
	up.commit(alice, 30, "init", map[string]int{"src/a.ts": 3, "src/b.ts": 3, ".github/ci.yml": 1})
	up.commit(bob, 20, "fix: a rounding", map[string]int{"src/a.ts": 1})
	up.commit(alice, 10, "fix: demo environment", map[string]int{"src/b.ts": 1})

	clone := repo{t: t, dir: filepath.Join(t.TempDir(), "clone"), now: now}
	if out, err := exec.Command("git", "clone", "-q", "--depth", "1", "file://"+up.dir, clone.dir).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	db := openDB(t)
	ctx := t.Context()
	src, _, err := git.Register(ctx, db, "ws", clone.dir)
	if err != nil {
		t.Fatal(err)
	}
	addSnapshot(t, db, src.ID, map[string]int{"src/a.ts": 4, "src/b.ts": 4, ".github/ci.yml": 1})

	// depth 1: the only commit is the boundary — no history metrics at all, and the source says why.
	res, err := Run(ctx, db, src.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Shallow || res.ShallowBoundary != 1 || res.Commits != 1 {
		t.Fatalf("depth 1: shallow=%v boundary=%d commits=%d, want true 1 1", res.Shallow, res.ShallowBoundary, res.Commits)
	}
	for _, p := range []string{"src/b.ts", "src", ".github"} {
		for _, name := range []string{"hotfix", "churn", "ownership"} {
			if v, ok := metric(t, db, src.ID, p, name, "365d"); ok {
				t.Errorf("depth 1: %s %s = %v, want none (boundary commit counted as a change)", p, name, v)
			}
		}
	}
	if v, ok := metric(t, db, src.ID, "", ShallowMetric, "all"); !ok || v != 0 {
		t.Errorf("depth 1: %s = %v %v, want 0 commits", ShallowMetric, v, ok)
	}
	list, err := ShallowSources(ctx, db)
	if err != nil || len(list) != 1 || list[0].Commits != 0 || list[0].Source != src.Name {
		t.Errorf("ShallowSources = %+v %v", list, err)
	}

	// depth 2: the boundary is "fix: a rounding"; only the newest commit counts.
	clone.git(nil, "fetch", "-q", "--depth", "2", "origin")
	res, err = Run(ctx, db, src.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Commits != 2 || res.RevList != 2 || res.ShallowBoundary != 1 {
		t.Fatalf("depth 2: commits=%d revlist=%d boundary=%d, want 2 2 1", res.Commits, res.RevList, res.ShallowBoundary)
	}
	if v, ok := metric(t, db, src.ID, "src/b.ts", "hotfix", "365d"); !ok || v != 1 {
		t.Errorf("depth 2: b.ts hotfix = %v %v, want 1", v, ok)
	}
	if v, ok := metric(t, db, src.ID, "src/a.ts", "churn", "365d"); ok {
		t.Errorf("depth 2: a.ts churn = %v, want none (only touched by the boundary commit)", v)
	}
	if v, _ := metric(t, db, src.ID, "", ShallowMetric, "all"); v != 1 {
		t.Errorf("depth 2: %s = %v, want 1 commit", ShallowMetric, v)
	}

	// whole history: nothing is left out and the marker is gone.
	clone.git(nil, "fetch", "-q", "--unshallow", "origin")
	res, err = Run(ctx, db, src.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Shallow || res.Commits != 3 || res.RevList != 3 {
		t.Fatalf("unshallow: shallow=%v commits=%d revlist=%d, want false 3 3", res.Shallow, res.Commits, res.RevList)
	}
	if v, ok := metric(t, db, src.ID, "src/a.ts", "hotfix", "365d"); !ok || v != 1 {
		t.Errorf("unshallow: a.ts hotfix = %v %v, want 1", v, ok)
	}
	if v, ok := metric(t, db, src.ID, "src/a.ts", "churn", "365d"); !ok || v != 2 {
		t.Errorf("unshallow: a.ts churn = %v %v, want 2", v, ok)
	}
	if _, ok := metric(t, db, src.ID, "", ShallowMetric, "all"); ok {
		t.Error("unshallow: shallow marker still there")
	}
}
