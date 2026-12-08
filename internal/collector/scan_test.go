package collector

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initRepo(t *testing.T, dir, origin string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmds := [][]string{{"init", "-q", "-b", "develop"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "x"}}
	if origin != "" {
		cmds = append(cmds, []string{"remote", "add", "origin", origin})
	}
	for _, args := range cmds {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

// TestScan: git folders at depth 1..3 under each root, with their metadata;
// not deeper, not inside a repository, not hidden or node_modules folders, not
// worktrees (.git file); a token in an https origin is dropped.
func TestScan(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	initRepo(t, filepath.Join(root, "atlas"), "git@bitbucket.org:team/atlas.git")
	initRepo(t, filepath.Join(root, "shop", "acme-shop-backend"), "https://user:secret-token@bitbucket.org/team/be.git")
	initRepo(t, filepath.Join(root, "shop", "group", "deep"), "")
	initRepo(t, filepath.Join(root, "shop", "group", "x", "too-deep"), "")
	initRepo(t, filepath.Join(root, "shop", "acme-shop-backend", "nested"), "")
	initRepo(t, filepath.Join(root, ".hidden", "r"), "")
	initRepo(t, filepath.Join(root, "web", "node_modules", "pkg"), "")
	if err := os.MkdirAll(filepath.Join(root, "wt", "feature"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "wt", "feature", ".git"), []byte("gitdir: /elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	other, _ := filepath.EvalSymlinks(t.TempDir())
	initRepo(t, filepath.Join(other, "market", "api"), "")

	repos := Scan(context.Background(), []string{root, other, root})
	var paths []string
	for _, r := range repos {
		paths = append(paths, strings.TrimPrefix(strings.TrimPrefix(r.Path, root), other))
	}
	if got := strings.Join(paths, ","); got != "/atlas,/shop/acme-shop-backend,/shop/group/deep,/market/api" && got != "/market/api,/atlas,/shop/acme-shop-backend,/shop/group/deep" {
		t.Fatalf("found %s", got)
	}
	for _, r := range repos {
		if r.Branch != "develop" || r.LastCommitAt == "" || r.Name != filepath.Base(r.Path) {
			t.Errorf("metadata %+v", r)
		}
		if strings.Contains(r.Origin, "secret") || strings.Contains(r.Origin, "user") {
			t.Errorf("origin kept credentials: %s", r.Origin)
		}
		if r.Name == "acme-shop-backend" && r.Origin != "https://bitbucket.org/team/be.git" {
			t.Errorf("origin %s", r.Origin)
		}
		if r.Name == "atlas" && r.Origin != "git@bitbucket.org:team/atlas.git" {
			t.Errorf("origin %s", r.Origin)
		}
	}
}

func TestExpandRoots(t *testing.T) {
	got, err := ExpandRoots(nil, "/Users/me")
	if err != nil || strings.Join(got, ",") != "/Users/me/repo" {
		t.Fatalf("default %v %v", got, err)
	}
	got, err = ExpandRoots([]string{"~/work/", "/opt/src", "~/work"}, "/Users/me")
	if err != nil || strings.Join(got, ",") != "/Users/me/work,/opt/src" {
		t.Fatalf("%v %v", got, err)
	}
	if _, err := ExpandRoots([]string{"repo"}, "/Users/me"); err == nil {
		t.Fatal("a relative root was accepted")
	}
}
