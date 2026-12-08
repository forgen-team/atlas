package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/config"
)

func TestCLIHistory(t *testing.T) {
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
	run("source", "add-git", "acme", repo)
	if out := run("history", "acme"); !strings.Contains(out, "rev-list") || !strings.Contains(out, filepath.Base(repo)) {
		t.Errorf("history: %s", out)
	}
	if out := run("history", "acme", "--owners", "a.ts"); !strings.Contains(out, "t 100%(1)") {
		t.Errorf("owners: %s", out)
	}
	for _, args := range [][]string{{"history", "acme", "--people"}, {"history", "acme", "--hotspots", "3"}, {"history", "acme", "--couplings", "a.ts"}} {
		run(args...)
	}
	if err := runCLI(cfg, []string{"history", "acme", "--nope"}, &bytes.Buffer{}); err != errUsage {
		t.Errorf("bad flag: %v", err)
	}
}
