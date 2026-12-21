package crossrepo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOldRange(t *testing.T) {
	// Two lines added after line 1, line 5 changed, lines 8–9 removed.
	hs := parseHunks([]byte("@@ -1,0 +2,2 @@\n+a\n+b\n@@ -5 +7 @@\n-x\n+y\n@@ -8,2 +9,0 @@\n-p\n-q\n"))
	for _, c := range [][4]int{{1, 1, 1, 1}, {2, 3, 1, 1}, {4, 4, 2, 2}, {7, 7, 5, 5}, {9, 9, 7, 7}, {10, 10, 10, 10}, {4, 7, 2, 5}} {
		if s, e := oldRange(hs, c[0], c[1]); s != c[2] || e != c[3] {
			t.Errorf("new %d-%d → old %d-%d, want %d-%d", c[0], c[1], s, e, c[2], c[3])
		}
	}
}

func TestCheckoutHunks(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	file := filepath.Join(dir, "a.ts")
	_ = os.WriteFile(file, []byte("one\ntwo\nthree\n"), 0o600)
	run("init", "-q")
	run("add", ".")
	run("commit", "-qm", "x")
	sha := run("rev-parse", "HEAD")
	_ = os.WriteFile(file, []byte("zero\none\ntwo\nTHREE\n"), 0o600)
	hs, ok := checkoutHunks(context.Background(), dir, sha, "a.ts")
	if s, e := oldRange(hs, 4, 4); !ok || s != 3 || e != 3 {
		t.Errorf("line 4 of the checkout → %d-%d (ok %v), want 3", s, e, ok)
	}
	if _, ok := checkoutHunks(context.Background(), dir, "0000000000000000000000000000000000000000", "a.ts"); ok {
		t.Error("an unknown commit was diffed")
	}
	if _, ok := checkoutHunks(context.Background(), "orders-api", sha, "a.ts"); ok {
		t.Error("a name was taken for a folder")
	}
}
