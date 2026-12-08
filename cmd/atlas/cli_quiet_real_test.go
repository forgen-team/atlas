package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestQuietRealBinary runs the built binary the way a newcomer does and checks
// the short outputs oss-r5 S4·S5 asked for: -version is one line; a wrong flag
// or call is one error and a pointer to -h, not the 60-line list; a first run
// prints no migration lines; empty lists say so; consent without a provider
// stops before a preview with empty fields; the command list leaves out the
// dev tool and the footer explains <workspace> only where one is taken.
func TestQuietRealBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "atlas")
	if out, err := exec.Command("go", "build", "-ldflags", "-X main.version=1.2.3", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	var env []string
	for _, kv := range os.Environ() {
		switch k, _, _ := strings.Cut(kv, "="); k {
		case "ATLAS_LANG", "LC_ALL", "LC_MESSAGES", "LANG", "HOME", "ATLAS_DATA_DIR", "ATLAS_LLM_PROVIDER", "ATLAS_OUTPUT_LANG":
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "LANG=en_US.UTF-8", "HOME="+t.TempDir(), "ATLAS_DATA_DIR="+filepath.Join(t.TempDir(), "data"), "ATLAS_OPEN_BROWSER=false")
	run := func(args ...string) (stdout, stderr string, code int) {
		t.Helper()
		var o, e bytes.Buffer
		cmd := exec.Command(bin, args...)
		cmd.Env, cmd.Stdout, cmd.Stderr = env, &o, &e
		err := cmd.Run()
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
		return o.String(), e.String(), code
	}
	lines := func(s string) int { return strings.Count(s, "\n") }

	for _, flag := range []string{"-version", "--version"} {
		if out, _, code := run(flag); out != "atlas 1.2.3\n" || code != 0 {
			t.Errorf("%s: %q exit %d, want the version on one line", flag, out, code)
		}
	}
	if _, errOut, code := run("-port", "abc"); code != 2 || lines(errOut) > 3 || !strings.Contains(errOut, "atlas -h") {
		t.Errorf("-port abc: exit %d, %d lines:\n%s", code, lines(errOut), errOut)
	}
	for _, args := range [][]string{{"source", "list"}, {"pull"}, {"ws", "nope"}, {"mcp", "x"}} {
		out, errOut, code := run(args...)
		if code != 2 || out != "" || lines(errOut) != 1 || !strings.Contains(errOut, args[0]+" -h") {
			t.Errorf("atlas %v: exit %d, stdout %q, stderr %q, want one line pointing to -h", args, code, out, errOut)
		}
	}
	if out, _, code := run("pull", "-h"); code != 0 || !strings.Contains(out, "source add-git") || lines(out) > 12 {
		t.Errorf("pull -h: exit %d\n%s", code, out)
	}
	full, _, _ := run("-h")
	if strings.Contains(full, "seed-cards") || strings.Contains(full, "atlas [--data-dir DIR] dev") {
		t.Errorf("the dev tool is in the command list:\n%s", full)
	}
	if out, _, _ := run("dev", "-h"); !strings.Contains(out, "seed-cards") {
		t.Errorf("dev -h lost its own usage:\n%s", out)
	}
	for _, name := range []string{"init", "ws"} {
		if out, _, _ := run(name, "-h"); strings.Contains(out, "<workspace> is an id or a name") {
			t.Errorf("%s -h explains <workspace> it does not take:\n%s", name, out)
		}
	}
	if out, _, _ := run("ask", "-h"); !strings.Contains(out, "<workspace> is an id or a name") {
		t.Errorf("ask -h lost the <workspace> footer:\n%s", out)
	}

	// a first run: nothing about migrations, an empty list says so
	if out, errOut, code := run("ws", "list"); code != 0 || strings.Contains(out+errOut, "migration") || !strings.Contains(out, "No workspaces yet") {
		t.Errorf("ws list on a new data folder: exit %d\n%s%s", code, out, errOut)
	}
	if out, errOut, code := run("ws", "create", "acme"); code != 0 || strings.Contains(out+errOut, "migration") {
		t.Errorf("ws create: exit %d\n%s%s", code, out, errOut)
	}
	// -v brings the routine lines back
	if out, errOut, code := run("-v", "--data-dir", filepath.Join(t.TempDir(), "verbose"), "ws", "list"); code != 0 || !strings.Contains(out+errOut, "applied migration: 001_init.sql") {
		t.Errorf("-v ws list: exit %d\n%s%s", code, out, errOut)
	}
	if out, _, code := run("egress", "acme"); code != 0 || !strings.Contains(out, "Nothing has been sent out yet") || strings.Contains(out, "sha256") {
		t.Errorf("egress with nothing sent: exit %d\n%s", code, out)
	}
	out, errOut, code := run("llm", "consent", "acme")
	if code == 0 || strings.Contains(out, "destination") || !strings.Contains(errOut, "provider is none") {
		t.Errorf("consent without a provider: exit %d\nstdout %q\nstderr %q", code, out, errOut)
	}
}
