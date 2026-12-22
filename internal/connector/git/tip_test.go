package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func tgit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "protocol.file.allow=always"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// upstreamAndClone: a repository "up" and a clone of it whose main tracks origin/main.
func upstreamAndClone(t *testing.T) (up, clone string) {
	root := t.TempDir()
	up, clone = filepath.Join(root, "up"), filepath.Join(root, "clone")
	if err := os.MkdirAll(up, 0o755); err != nil {
		t.Fatal(err)
	}
	tgit(t, up, "init", "-q", "-b", "main")
	tgit(t, up, "commit", "-q", "--allow-empty", "-m", "one")
	tgit(t, root, "clone", "-q", up, clone)
	return up, clone
}

// TestTip: a main that origin moved past is read at origin's commit; a
// branch with its own commits, a detached HEAD and a repository without
// origin are read at HEAD.
func TestTip(t *testing.T) {
	ctx := context.Background()
	up, clone := upstreamAndClone(t)
	head := tgit(t, clone, "rev-parse", "HEAD")
	if got, _, err := Tip(ctx, clone, ""); err != nil || got != head {
		t.Fatalf("in step with origin: %s err=%v, want HEAD %s", got, err, head)
	}

	tgit(t, up, "commit", "-q", "--allow-empty", "-m", "two")
	tgit(t, clone, "fetch", "-q", "origin")
	remote := tgit(t, clone, "rev-parse", "origin/main")
	got, at, err := Tip(ctx, clone, "")
	if err != nil || got != remote || at == "" {
		t.Fatalf("stale main: %s %q err=%v, want origin/main %s", got, at, err, remote)
	}
	if tgit(t, clone, "rev-parse", "HEAD") != head {
		t.Fatal("Tip moved the local branch")
	}

	tgit(t, clone, "checkout", "-q", "--detach", "HEAD")
	if got, _, _ := Tip(ctx, clone, ""); got != head {
		t.Errorf("detached: %s, want HEAD", got)
	}
	tgit(t, clone, "checkout", "-q", "main")

	tgit(t, clone, "commit", "-q", "--allow-empty", "-m", "local only")
	apart := tgit(t, clone, "rev-parse", "HEAD")
	if got, _, _ := Tip(ctx, clone, ""); got != apart {
		t.Errorf("main with its own commit: %s, want HEAD %s", got, apart)
	}

	tgit(t, clone, "checkout", "-q", "-b", "feature", head)
	if got, _, _ := Tip(ctx, clone, ""); got != head {
		t.Errorf("branch origin does not have: %s, want HEAD", got)
	}

	if got, _, err := Tip(ctx, up, ""); err != nil || got != tgit(t, up, "rev-parse", "HEAD") {
		t.Errorf("no origin: %s err=%v", got, err)
	}
}

// TestFetch moves only origin's remote-tracking branch: the local branch,
// the index and the working tree stay as they were.
func TestFetch(t *testing.T) {
	ctx := context.Background()
	up, clone := upstreamAndClone(t)
	if err := os.WriteFile(filepath.Join(clone, "wip.txt"), []byte("uncommitted"), 0o644); err != nil {
		t.Fatal(err)
	}
	head := tgit(t, clone, "rev-parse", "HEAD")
	tgit(t, up, "commit", "-q", "--allow-empty", "-m", "two")
	want := tgit(t, up, "rev-parse", "HEAD")

	t.Setenv("ATLAS_NO_FETCH", "1")
	if err := Fetch(ctx, clone); err != nil || tgit(t, clone, "rev-parse", "origin/main") == want {
		t.Fatalf("ATLAS_NO_FETCH=1 still fetched (err=%v)", err)
	}
	t.Setenv("ATLAS_NO_FETCH", "")

	if err := Fetch(ctx, clone); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if got := tgit(t, clone, "rev-parse", "origin/main"); got != want {
		t.Errorf("origin/main = %s, want %s", got, want)
	}
	if got := tgit(t, clone, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved to %s", got)
	}
	if st := tgit(t, clone, "status", "--porcelain"); st != "?? wip.txt" {
		t.Errorf("working tree changed: %q", st)
	}
	if err := Fetch(ctx, up); err != nil {
		t.Errorf("no origin must be a no-op: %v", err)
	}

	tgit(t, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	var fe *FetchError
	if err := Fetch(ctx, clone); !errors.As(err, &fe) {
		t.Errorf("unreachable origin: %v, want *FetchError", err)
	}
}

// TestFetchPrunesRenamedBranch: origin deleted branch "release" and pushed
// "release/x". Without pruning, the stale refs/remotes/origin/release blocks
// the new ref and the whole fetch fails, so the source is never marked checked.
func TestFetchPrunesRenamedBranch(t *testing.T) {
	ctx := context.Background()
	up, clone := upstreamAndClone(t)
	tgit(t, up, "branch", "release")
	if err := Fetch(ctx, clone); err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	tgit(t, up, "branch", "-D", "release")
	tgit(t, up, "branch", "release/20261130")
	tgit(t, up, "commit", "-q", "--allow-empty", "-m", "two")
	want := tgit(t, up, "rev-parse", "HEAD")
	if err := Fetch(ctx, clone); err != nil {
		t.Fatalf("fetch after rename: %v", err)
	}
	if got := tgit(t, clone, "rev-parse", "origin/main"); got != want {
		t.Errorf("origin/main = %s, want %s", got, want)
	}
	if got := tgit(t, clone, "rev-parse", "origin/release/20261130"); got == "" {
		t.Error("origin/release/20261130 missing")
	}
}

// TestLocalDir finds a submodule's objects in the checked-out folder, then in
// .git/modules after deinit, and nowhere when it was never cloned (the empty
// folder must not be mistaken for the parent repository).
func TestLocalDir(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	lib, app := filepath.Join(root, "lib"), filepath.Join(root, "app")
	for _, d := range []string{lib, app} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		tgit(t, d, "init", "-q", "-b", "main")
		tgit(t, d, "commit", "-q", "--allow-empty", "-m", "init")
	}
	tgit(t, app, "submodule", "add", "-q", lib, "libs/lib")
	tgit(t, app, "commit", "-q", "-m", "add lib")
	sub := Submodule{Path: "libs/lib", Commit: tgit(t, lib, "rev-parse", "HEAD")}

	got := LocalDir(ctx, app, sub)
	if !samePath(got, filepath.Join(app, "libs", "lib")) || !HasCommit(ctx, got, sub.Commit) {
		t.Fatalf("checked out: %q", got)
	}

	tgit(t, app, "submodule", "deinit", "-q", "--force", "libs/lib")
	got = LocalDir(ctx, app, sub)
	if !strings.Contains(filepath.ToSlash(got), ".git/modules/libs/lib") || !HasCommit(ctx, got, sub.Commit) {
		t.Fatalf("after deinit: %q, want .git/modules/libs/lib", got)
	}

	moved := Submodule{Path: "apps/web/libs/lib", URL: lib, Commit: sub.Commit}
	got = LocalDir(ctx, app, moved)
	if !strings.Contains(filepath.ToSlash(got), ".git/modules/libs/lib") || !HasCommit(ctx, got, sub.Commit) {
		t.Fatalf("moved in the snapshot's commit: %q, want .git/modules/libs/lib found by its remote", got)
	}
	if got := LocalDir(ctx, app, Submodule{Path: "apps/web/libs/other", URL: filepath.Join(root, "other"), Commit: sub.Commit}); got != "" {
		t.Errorf("other remote: %q, want empty", got)
	}

	fresh := filepath.Join(root, "fresh")
	tgit(t, root, "clone", "-q", app, fresh) // no --recurse-submodules: empty folder
	if got := LocalDir(ctx, fresh, sub); got != "" {
		t.Errorf("never cloned: %q, want empty", got)
	}
}

func TestRepoKey(t *testing.T) {
	same := []string{
		"git@bitbucket.org:acme-team/internal-erp-utilities.git",
		"git@ssh.bitbucket.org:acme-team/internal-erp-utilities.git",
		"https://bitbucket.org/acme-team/internal-erp-utilities",
		"ssh://git@bitbucket.org/acme-team/internal-erp-utilities.git/",
	}
	for _, u := range same {
		if got := repoKey(u); got != "acme-team/internal-erp-utilities" {
			t.Errorf("repoKey(%q) = %q", u, got)
		}
	}
	if got := repoKey(""); got != "" {
		t.Errorf("empty: %q", got)
	}
}

// TestTipBase: with a base branch the tip is origin/<base> even while HEAD
// sits on another branch; a local-only base is read locally; a base that
// exists nowhere is an error, never HEAD.
func TestTipBase(t *testing.T) {
	ctx := context.Background()
	up, clone := upstreamAndClone(t)
	tgit(t, up, "checkout", "-q", "-b", "develop")
	tgit(t, up, "commit", "-q", "--allow-empty", "-m", "dev one")
	dev := tgit(t, up, "rev-parse", "HEAD")
	tgit(t, clone, "fetch", "-q", "origin")
	tgit(t, clone, "checkout", "-q", "-b", "mine")
	tgit(t, clone, "commit", "-q", "--allow-empty", "-m", "my work")
	if got, _, err := Tip(ctx, clone, "develop"); err != nil || got != dev {
		t.Fatalf("base develop: %s err=%v, want origin/develop %s", got, err, dev)
	}
	if got, _, err := Tip(ctx, clone, "origin/develop"); err == nil {
		t.Errorf("origin/ prefix is stored without it (SetBase) — Tip got %s", got)
	}
	tgit(t, clone, "branch", "only-here")
	if got, _, err := Tip(ctx, clone, "only-here"); err != nil || got != tgit(t, clone, "rev-parse", "only-here") {
		t.Errorf("local base: %s err=%v", got, err)
	}
	var nb *NoBaseError
	if _, _, err := Tip(ctx, clone, "nowhere"); !errors.As(err, &nb) {
		t.Errorf("missing base: err=%v, want NoBaseError", err)
	}
	if _, _, err := Tip(ctx, clone, "-x"); err == nil {
		t.Error("an option-looking base must be refused")
	}
}

// TestFetchTags brings origin's tags under TagsRef, never into refs/tags
// (a local tag of the same name on another commit must not fail the fetch),
// drops the ones deleted on origin, and Releases reads them.
func TestFetchTags(t *testing.T) {
	ctx := context.Background()
	up, clone := upstreamAndClone(t)
	from := tgit(t, up, "rev-parse", "HEAD")
	tgit(t, up, "commit", "-q", "--allow-empty", "-m", "two")
	tgit(t, up, "tag", "v1.2.0")
	tgit(t, up, "tag", "dev-123")
	tgit(t, clone, "tag", "v1.2.0", from) // the user's own tag of the same name elsewhere
	if err := Fetch(ctx, clone); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	want := tgit(t, up, "rev-parse", "v1.2.0")
	if got := tgit(t, clone, "rev-parse", TagsRef+"v1.2.0"); got != want {
		t.Errorf("%sv1.2.0 = %q, want %s", TagsRef, got, want)
	}
	if got := tgit(t, clone, "rev-parse", "refs/tags/v1.2.0"); got != from {
		t.Errorf("the user's tag moved to %s", got)
	}
	to := tgit(t, clone, "rev-parse", "origin/main")
	list, err := Releases(ctx, clone, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0] != (Release{Name: "v1.2.0", Kind: "tag"}) {
		t.Errorf("releases = %+v, want v1.2.0 only (dev-123 is a deploy tag)", list)
	}
	tgit(t, up, "tag", "-d", "v1.2.0")
	if err := Fetch(ctx, clone); err != nil {
		t.Fatalf("second fetch: %v", err)
	}
	if out, err := exec.Command("git", "-C", clone, "show-ref", "--verify", TagsRef+"v1.2.0").CombinedOutput(); err == nil {
		t.Errorf("tag deleted on origin kept: %s", out)
	}
}

// A tag that cannot be stored (on macOS: tags differing only in case) must not
// fail the fetch: the branches still arrive and the source is marked checked.
func TestFetchTagFailureKeepsBranches(t *testing.T) {
	ctx := context.Background()
	up, clone := upstreamAndClone(t)
	tgit(t, up, "commit", "-q", "--allow-empty", "-m", "two")
	tgit(t, up, "tag", "v2.0.0")
	// a held lock makes storing the tag fail on any disk
	gitDir := tgit(t, clone, "rev-parse", "--absolute-git-dir")
	lock := filepath.Join(gitDir, filepath.FromSlash(TagsRef), "v2.0.0.lock")
	if err := os.MkdirAll(filepath.Dir(lock), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Fetch(ctx, clone); err != nil {
		t.Fatalf("fetch failed for a tag it could not store: %v", err)
	}
	if got, want := tgit(t, clone, "rev-parse", "origin/main"), tgit(t, up, "rev-parse", "HEAD"); got != want {
		t.Errorf("origin/main = %s, want %s (branches must still arrive)", got, want)
	}
}
