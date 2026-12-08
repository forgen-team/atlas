package llm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const cliOK = `{"type":"result","subtype":"success","is_error":false,"result":"pong","total_cost_usd":0.0123,` +
	`"usage":{"input_tokens":7,"output_tokens":3,"cache_read_input_tokens":2,"cache_creation_input_tokens":1},` +
	`"modelUsage":{"claude-haiku-5-5":{}}}`

// fakeClaude writes a shell script standing in for `claude`. body runs after
// the script has stored its arguments (args.txt) and stdin (stdin.txt).
func fakeClaude(t *testing.T, dir, body string) string {
	t.Helper()
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + dir + "/args.txt'\ncat > '" + dir + "/stdin.txt'\n" + body + "\n"
	path := filepath.Join(dir, "claude")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func cliRouter(t *testing.T, bin string, extra func(*Config)) *Router {
	t.Helper()
	cfg := Config{Provider: ProviderClaudeCLI, ClaudeBin: bin, TempBase: filepath.Join(t.TempDir(), "tmp")}
	if extra != nil {
		extra(&cfg)
	}
	return newTestRouter(t, cfg)
}

func TestClaudeCLISuccess(t *testing.T) {
	dir := t.TempDir()
	r := cliRouter(t, fakeClaude(t, dir, "echo '"+cliOK+"'"), nil)
	res, err := r.Complete(context.Background(), Request{Point: L8, System: "SYS", User: "say ok", JSON: true})
	if err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args.txt"))
	stdin, _ := os.ReadFile(filepath.Join(dir, "stdin.txt"))
	a := string(args)
	for _, want := range []string{"-p\n", "--model\nclaude-haiku-5-5\n", "--output-format\njson\n", "--max-turns\n1\n",
		"--system-prompt\nSYS\n\n" + jsonInstruction + "\n", "--no-session-persistence\n"} {
		if !strings.Contains(a, want) {
			t.Errorf("args missing %q:\n%s", want, a)
		}
	}
	if string(stdin) != "say ok" {
		t.Errorf("stdin = %q", stdin)
	}
	c := res.Call
	if res.Text != "pong" || !c.OK || c.Provider != ProviderClaudeCLI || c.Model != "claude-haiku-5-5" ||
		c.InputTokens != 8 || c.OutputTokens != 3 || c.CacheReadTokens != 2 || c.CostUSD != 0.0123 || !strings.Contains(c.Raw, "pong") {
		t.Fatalf("result: %+v", res)
	}
}

func TestClaudeCLINotLoggedInIsUnavailable(t *testing.T) {
	dir := t.TempDir()
	bin := fakeClaude(t, dir, `echo '{"type":"result","subtype":"success","is_error":true,"result":"Invalid API key · Please run /login"}'; exit 1`)
	res, err := cliRouter(t, bin, nil).Complete(context.Background(), Request{Point: L6, User: "x"})
	if !errors.Is(err, ErrUnavailable) || res.Call.OK || res.Call.Error == "" {
		t.Fatalf("err=%v call=%+v", err, res.Call)
	}
}

func TestClaudeCLIOtherFailureIsPlainError(t *testing.T) {
	bin := fakeClaude(t, t.TempDir(), `echo "kaboom" >&2; exit 3`)
	_, err := cliRouter(t, bin, nil).Complete(context.Background(), Request{Point: L6, User: "x"})
	if err == nil || errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "kaboom") {
		t.Fatalf("err=%v", err)
	}
}

func TestClaudeCLIMissingBinaryIsUnavailable(t *testing.T) {
	r := cliRouter(t, filepath.Join(t.TempDir(), "no-such-claude"), nil)
	if _, err := r.Complete(context.Background(), Request{Point: L6, User: "x"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err=%v", err)
	}
}

func TestClaudeCLITimeoutKillsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	// The child shell sleeps; the group kill must also end the grandchild.
	bin := fakeClaude(t, dir, "sleep 30; echo late")
	start := time.Now()
	res, err := cliRouter(t, bin, nil).Complete(context.Background(), Request{Point: L6, User: "x", Timeout: 300 * time.Millisecond})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Fatalf("err=%v after %v", err, time.Since(start))
	}
	if res.Call.OK || res.Call.ID == "" {
		t.Fatalf("call: %+v", res.Call)
	}
}

func TestClaudeCLIConcurrencyLimit(t *testing.T) {
	dir := t.TempDir()
	// mkdir is atomic: a second concurrent process finds the lock and records an overlap.
	bin := fakeClaude(t, dir, "mkdir '"+dir+"/lock' 2>/dev/null || touch '"+dir+"/overlap'\nsleep 0.2\nrmdir '"+dir+"/lock' 2>/dev/null\necho '"+cliOK+"'")
	r := cliRouter(t, bin, func(c *Config) { c.CLIConcurrency = 1 })
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.Complete(context.Background(), Request{Point: L1, User: "x"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := os.Stat(filepath.Join(dir, "overlap")); err == nil {
		t.Fatal("processes overlapped despite CLIConcurrency=1")
	}
}

func TestClaudeCLIChildEnvHasNoAPIKeys(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-secret")
	t.Setenv("WITEMS_INTERNAL_TOKEN", "tok-secret")
	dir := t.TempDir()
	bin := fakeClaude(t, dir, "env > '"+dir+"/env.txt'\necho '"+cliOK+"'")
	if _, err := cliRouter(t, bin, nil).Complete(context.Background(), Request{Point: L1, User: "x"}); err != nil {
		t.Fatal(err)
	}
	env, _ := os.ReadFile(filepath.Join(dir, "env.txt"))
	if strings.Contains(string(env), "secret") {
		t.Fatalf("secret leaked into child env:\n%s", env)
	}
}

func TestClaudeCLIRejectsFlagLikeModel(t *testing.T) {
	bin := fakeClaude(t, t.TempDir(), "echo '"+cliOK+"'")
	_, err := cliRouter(t, bin, nil).Complete(context.Background(), Request{Point: L1, User: "x", Model: "--dangerous"})
	if err == nil || !strings.Contains(err.Error(), "invalid model") {
		t.Fatalf("err=%v", err)
	}
}
