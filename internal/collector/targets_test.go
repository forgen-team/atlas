//go:build witems

package collector

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestAddBranchesDefault: each folder goes up with its branches and its
// default branch (main here; none for a folder with only develop), so the
// Witems copy can fill the base the same way the Mac would.
func TestAddBranchesDefault(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	withMain, onlyDevelop := filepath.Join(root, "a"), filepath.Join(root, "b")
	initRepo(t, withMain, "")
	initRepo(t, onlyDevelop, "")
	if out, err := exec.Command("git", "-C", withMain, "branch", "main").CombinedOutput(); err != nil {
		t.Fatalf("branch: %v %s", err, out)
	}
	repos := []Repo{{Name: "a", Path: withMain}, {Name: "b", Path: onlyDevelop}}
	AddBranches(context.Background(), repos)
	if repos[0].DefaultBranch != "main" || len(repos[0].Branches) != 2 {
		t.Errorf("a = %+v", repos[0])
	}
	if repos[1].DefaultBranch != "" || len(repos[1].Branches) != 1 {
		t.Errorf("b = %+v", repos[1])
	}
}
