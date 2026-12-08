package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/config"
)

func TestCLICreateAddSync(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "a.ts"), []byte("export const a = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	cfg := config.Config{DataDir: t.TempDir()}
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := runCLI(cfg, args, &out); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out.String())
		}
		return out.String()
	}
	run("ws", "create", "acme")
	if out := run("ws", "list"); !strings.Contains(out, "acme") {
		t.Errorf("ws list: %s", out)
	}
	run("source", "add-git", "acme", repo)
	if out := run("sync", "acme"); !strings.Contains(out, "새 스냅샷") {
		t.Errorf("first sync: %s", out)
	}
	if out := run("sync", "acme"); !strings.Contains(out, "건너뜀") {
		t.Errorf("second sync must skip: %s", out)
	}
	if err := runCLI(cfg, []string{"ws"}, &bytes.Buffer{}); !errors.Is(err, errUsage) {
		t.Errorf("bad args: %v", err)
	}
}
