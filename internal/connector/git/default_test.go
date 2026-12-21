package git

import (
	"context"
	"os/exec"
	"testing"
)

// TestDefaultBranch: origin/HEAD wins, then main, then master; a branch only
// on origin keeps its prefix; a repository with none of them has no default.
func TestDefaultBranch(t *testing.T) {
	ctx := context.Background()
	repo := func(branch string) (string, func(...string)) {
		dir := t.TempDir()
		g := func(args ...string) {
			t.Helper()
			cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		g("init", "-q", "-b", branch)
		g("commit", "-q", "--allow-empty", "-m", "x")
		return dir, g
	}

	dir, g := repo("trunk")
	if got := DefaultBranch(ctx, dir); got != "" {
		t.Errorf("no main/master: %q", got)
	}
	g("update-ref", "refs/remotes/origin/trunk", "HEAD")
	g("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	if got := DefaultBranch(ctx, dir); got != "trunk" {
		t.Errorf("origin/HEAD → trunk: %q", got)
	}

	dir, g = repo("feature")
	g("branch", "master")
	if got := DefaultBranch(ctx, dir); got != "master" {
		t.Errorf("master only: %q", got)
	}
	g("update-ref", "refs/remotes/origin/main", "HEAD")
	if got := DefaultBranch(ctx, dir); got != "origin/main" {
		t.Errorf("main on origin wins over master: %q", got)
	}
	g("branch", "main")
	if got := DefaultBranch(ctx, dir); got != "main" {
		t.Errorf("local main: %q", got)
	}
	// origin moved on and the local main was never pulled: compare with origin's
	g("commit", "-q", "--allow-empty", "-m", "newer")
	g("update-ref", "refs/remotes/origin/main", "HEAD")
	if got := DefaultBranch(ctx, dir); got != "origin/main" {
		t.Errorf("stale local main: %q", got)
	}
	// a local main with its own commits (ahead or apart) stays the local one
	g("update-ref", "refs/heads/main", "HEAD")
	g("checkout", "-q", "main")
	g("commit", "-q", "--allow-empty", "-m", "local only")
	if got := DefaultBranch(ctx, dir); got != "main" {
		t.Errorf("local main ahead: %q", got)
	}
}
