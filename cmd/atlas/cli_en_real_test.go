package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// TestEnglishLocaleRealBinary runs the built binary the way a newcomer does —
// LANG=en_US.UTF-8, no ATLAS_LANG — and checks what a person reads (oss-r4
// U1·S1·S2): every command's -h, a wrong call, an unknown command and the
// outputs of the first steps carry no Korean, an error has no log timestamp,
// and `<command> -h` prints that command only, not the whole list.
func TestEnglishLocaleRealBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "atlas")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	home, data := t.TempDir(), filepath.Join(t.TempDir(), "data")
	var env []string
	for _, kv := range os.Environ() {
		switch k, _, _ := strings.Cut(kv, "="); k {
		case "ATLAS_LANG", "LC_ALL", "LC_MESSAGES", "LANG", "HOME", "ATLAS_DATA_DIR", "ATLAS_LLM_PROVIDER", "ATLAS_OUTPUT_LANG":
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "LANG=en_US.UTF-8", "HOME="+home, "ATLAS_DATA_DIR="+data,
		"ATLAS_LLM_CLAUDE_BIN=/usr/bin/false", "ATLAS_OPEN_BROWSER=false")
	run := func(args ...string) (string, int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			t.Fatalf("atlas %v did not exit:\n%s", args, out)
		}
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
		return string(out), code
	}
	stamp := regexp.MustCompile(`(?m)^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d `)
	check := func(args []string, out string) {
		t.Helper()
		if i := strings.IndexFunc(out, isHangul); i >= 0 {
			t.Errorf("atlas %s: Korean at %q", strings.Join(args, " "), out[max(0, i-60):min(len(out), i+60)])
		}
		if stamp.MatchString(out) {
			t.Errorf("atlas %s: log timestamp in %q", strings.Join(args, " "), out)
		}
	}

	names := make([]string, 0, len(cliCommands))
	for n := range cliCommands {
		names = append(names, n)
	}
	sort.Strings(names)
	full, _ := run("-h")
	check([]string{"-h"}, full)
	for _, n := range names {
		for _, args := range [][]string{{n, "-h"}, {n, "x", "y", "z", "--no-such-flag"}} {
			out, _ := run(args...)
			check(args, out)
			// its own usage, not the list of every command (pull is documented under source)
			if cliCommands[n].usage != "" && strings.Count(out, "\n") >= strings.Count(full, "\n") {
				t.Errorf("atlas %s printed the whole usage (%d lines)", strings.Join(args, " "), strings.Count(out, "\n"))
			}
		}
	}
	if out, code := run("jobs"); code != 2 || !strings.Contains(out, `unknown command "jobs"`) || strings.Count(out, "\n") > 2 {
		t.Errorf("unknown command: exit %d\n%s", code, out)
	}

	repo := filepath.Join(t.TempDir(), "web-app")
	gitRun := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "src", "pay.ts"), []byte("export function calcPayment(amount: number) {\n  if (amount < 0) throw new Error('negative');\n  return amount * 1.1;\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun("init", "-q")
	gitRun("add", ".")
	gitRun("commit", "-q", "-m", "first")
	gone := filepath.Join(t.TempDir(), "gone")
	if out, err := exec.Command("git", "init", "-q", gone).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	for _, args := range [][]string{
		{"init", filepath.Dir(repo), "--name", "acme", "--no-open"},
		{"source", "add-git", "acme", gone},
	} {
		out, code := run(args...)
		if code != 0 {
			t.Fatalf("atlas %v: exit %d\n%s", args, code, out)
		}
		check(args, out)
	}
	if err := os.RemoveAll(gone); err != nil { // sync now skips it and says so
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"sync", "acme"},
		{"llm", "status"},
		{"egress", "acme"},
		{"llm", "consent", "acme"}, // no --yes and no terminal: preview, then stops
		{"ask", "acme", "where is the payment amount calculated", "--no-llm", "--no-save"},
		{"ask", "no-such-workspace", "x", "--no-llm"},
		{"source", "list"},
	} {
		out, _ := run(args...)
		check(args, out)
	}
}
