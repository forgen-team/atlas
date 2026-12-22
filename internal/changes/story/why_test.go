package story

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/outlang"
)

// TestAddWhy: the week's commit messages that touched the item's files are
// evidence of the item; where the repository is not checked out, nothing.
func TestAddWhy(t *testing.T) {
	dir := t.TempDir()
	g := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	g("init", "-q", "-b", "main")
	put := func(body, msg string) {
		if err := os.WriteFile(filepath.Join(dir, "a.ts"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		g("add", "a.ts")
		g("commit", "-q", "-m", msg)
	}
	put("1", "start")
	from := g("rev-parse", "HEAD")
	put("2", "미리보기 계정 주문 차단을 없앤다")
	to := g("rev-parse", "HEAD")

	s := newSnaps(nil)
	s.dirs = map[string]string{"shop": dir}
	s.ranges["shop"] = [2]string{from, to}
	it := item{key: "feature:x"}
	addWhy(context.Background(), s, &it, "shop", []string{"a.ts"}, outlang.KO)
	if len(it.pieces) != 1 || !strings.Contains(it.pieces[0].ev.Quote, "미리보기 계정 주문 차단을 없앤다") || strings.Contains(it.pieces[0].ev.Quote, "start") {
		t.Fatalf("pieces = %+v", it.pieces)
	}
	other := item{key: "feature:y"}
	addWhy(context.Background(), s, &other, "elsewhere", []string{"a.ts"}, outlang.KO)
	if len(other.pieces) != 0 {
		t.Fatalf("a repository not checked out gave %+v", other.pieces)
	}
	// the week's first snapshot has no earlier commit: the range would be the
	// whole history, so no subjects are given
	s.ranges["shop"] = [2]string{"", to}
	first := item{key: "feature:z"}
	addWhy(context.Background(), s, &first, "shop", []string{"a.ts"}, outlang.KO)
	if len(first.pieces) != 0 {
		t.Fatalf("a range without its first commit gave %+v", first.pieces)
	}
}
