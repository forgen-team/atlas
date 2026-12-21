package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// claudeProvider runs the local, logged-in Claude Code CLI (`claude -p`),
// the way punisher's claudecli does: tools off, prompt on stdin, an empty
// temp dir per call, the whole process group killed on timeout, and a cap on
// parallel processes. API-key variables are never passed to the child, so it
// runs on the subscription login.
type claudeProvider struct {
	bin      string // explicit executable; "" = auto-detect on every call until found
	tempBase string
	slots    chan struct{}
	extraEnv []string // fixed extra variables for the child (ToolCaller)
}

func newClaudeCLI(cfg Config) *claudeProvider {
	n := cfg.CLIConcurrency
	if n <= 0 {
		n = 2
	}
	base := cfg.TempBase
	if base == "" {
		base = filepath.Join(os.TempDir(), "atlas-claude")
	}
	return &claudeProvider{bin: cfg.ClaudeBin, tempBase: base, slots: make(chan struct{}, n)}
}

var cliModelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\-]{0,79}$`)

// childEnvKeys are the only variables the child inherits (no API keys).
var childEnvKeys = []string{"HOME", "LANG", "USER", "LOGNAME", "TMPDIR", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME",
	"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "https_proxy", "http_proxy", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS"}

var cliDisallowedTools = "Bash,BashOutput,KillShell,Edit,MultiEdit,Write,Read,Glob,Grep," +
	"NotebookEdit,WebFetch,WebSearch,Task,Agent,TodoWrite,SlashCommand,Skill"

func (p *claudeProvider) complete(ctx context.Context, req Request) (reply, error) {
	if strings.TrimSpace(req.User) == "" {
		return reply{}, errors.New("claudecli: empty prompt")
	}
	if !cliModelPattern.MatchString(req.Model) {
		return reply{}, fmt.Errorf("claudecli: invalid model %q", req.Model)
	}
	bin := resolveClaudeBin(p.bin)
	if bin == "" {
		return reply{}, fmt.Errorf("%w: claudecli: claude executable not found", ErrUnavailable)
	}
	if err := p.acquire(ctx); err != nil {
		return reply{}, err
	}
	defer func() { <-p.slots }()

	stdout, stderr, runErr := p.run(ctx, bin, cliArgs(req), req.User)
	if ctx.Err() != nil {
		return reply{Raw: string(stdout)}, fmt.Errorf("claudecli: %w", ctx.Err())
	}
	return interpretCLI(stdout, stderr, runErr, req.Model)
}

func (p *claudeProvider) acquire(ctx context.Context) error {
	select {
	case p.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("claudecli: waiting for a free slot: %w", ctx.Err())
	}
}

// cliArgs builds the argument list; the prompt itself goes to stdin.
func cliArgs(req Request) []string {
	args := []string{"-p", "--model", req.Model, "--max-turns", "1", "--output-format", "json"}
	if req.System != "" {
		args = append(args, "--system-prompt", req.System)
	}
	return append(args, "--tools", "", "--disallowedTools", cliDisallowedTools,
		"--setting-sources", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--no-session-persistence")
}

func (p *claudeProvider) run(ctx context.Context, bin string, args []string, stdin string) ([]byte, string, error) {
	if err := os.MkdirAll(p.tempBase, 0o700); err != nil {
		return nil, "", fmt.Errorf("claudecli: temp dir: %w", err)
	}
	dir, err := os.MkdirTemp(p.tempBase, "call-*")
	if err != nil {
		return nil, "", fmt.Errorf("claudecli: temp dir: %w", err)
	}
	defer os.RemoveAll(dir)
	defer removeProjectDir(dir)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = append(childEnv(filepath.Dir(bin)), p.extraEnv...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &cappedWriter{w: &errBuf, n: 64 << 10}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return killGroup(cmd) }
	cmd.WaitDelay = 5 * time.Second // a grandchild holding the pipes cannot hang us
	runErr := cmd.Run()
	return out.Bytes(), errBuf.String(), runErr
}

// removeProjectDir drops the per-cwd folder the CLI leaves under
// ~/.claude/projects for our temp dir (empty with --no-session-persistence,
// one per call otherwise piles up). Only an empty folder is removed.
func removeProjectDir(dir string) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		real = dir
	}
	base := os.Getenv("CLAUDE_CONFIG_DIR")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return
		}
		base = filepath.Join(home, ".claude")
	}
	_ = os.Remove(filepath.Join(base, "projects", projectDirName(real))) // fails (kept) when not empty
}

// projectDirName is the CLI's folder name for a cwd: every character other
// than a letter or digit becomes '-'.
func projectDirName(p string) string {
	b := []byte(p)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			b[i] = '-'
		}
	}
	return string(b)
}

// childEnv: fixed switches + PATH (the binary's dir first, for #!/usr/bin/env node) + inherited keys.
func childEnv(binDir string) []string {
	env := []string{"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_TELEMETRY=1",
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH")}
	for _, k := range childEnvKeys {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func killGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	pgid := -cmd.Process.Pid
	if err := syscall.Kill(pgid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return cmd.Process.Kill()
	}
	// A process forked while the group signal is delivered can miss it
	// (seen on macOS ~1 in 10 under load) and keep the pipes open until
	// WaitDelay. Keep killing the group until it is gone.
	go func() {
		for i := 0; i < groupKillRetries; i++ {
			time.Sleep(groupKillInterval)
			if err := syscall.Kill(pgid, syscall.SIGKILL); errors.Is(err, syscall.ESRCH) {
				return
			}
		}
	}()
	return nil
}

const (
	groupKillRetries  = 20
	groupKillInterval = 50 * time.Millisecond
)

type cappedWriter struct {
	w *bytes.Buffer
	n int
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	if room := c.n - c.w.Len(); room > 0 {
		c.w.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// resolveClaudeBin finds the executable: explicit, then PATH, then the usual
// install locations (a GUI-launched process may have a minimal PATH).
func resolveClaudeBin(explicit string) string {
	if explicit != "" {
		if p, err := exec.LookPath(explicit); err == nil {
			return p
		}
		return ""
	}
	if p, err := exec.LookPath("claude"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, c := range []string{
		filepath.Join(home, ".local", "bin", "claude"), filepath.Join(home, ".claude", "local", "claude"),
		"/opt/homebrew/bin/claude", "/usr/local/bin/claude", filepath.Join(home, ".npm-global", "bin", "claude"),
		filepath.Join(home, ".volta", "bin", "claude"), filepath.Join(home, "bin", "claude"),
	} {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return c
		}
	}
	return ""
}

// cliResult is the `type:"result"` message of `--output-format json`.
type cliResult struct {
	Type       string         `json:"type"`
	Subtype    string         `json:"subtype"`
	IsError    bool           `json:"is_error"`
	Result     string         `json:"result"`
	TotalCost  float64        `json:"total_cost_usd"`
	ModelUsage map[string]any `json:"modelUsage"`
	Usage      *struct {
		InputTokens         int `json:"input_tokens"`
		OutputTokens        int `json:"output_tokens"`
		CacheReadTokens     int `json:"cache_read_input_tokens"`
		CacheCreationTokens int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

// interpretCLI turns the process outcome into a reply or a classified error.
// A failed CLI often still prints a JSON result saying why, so stdout wins.
func interpretCLI(stdout []byte, stderr string, runErr error, model string) (reply, error) {
	raw := string(stdout)
	if len(bytes.TrimSpace(stdout)) == 0 {
		if runErr != nil {
			return reply{}, classifyCLI(strings.TrimSpace(stderr + " " + runErr.Error()))
		}
		return reply{}, classifyCLI("empty output from claude")
	}
	res, ok := findCLIResult(stdout)
	if !ok {
		return reply{Raw: raw}, classifyCLI(strings.TrimSpace(raw + " " + stderr))
	}
	if res.IsError || (res.Subtype != "" && res.Subtype != "success") {
		return reply{Raw: raw}, classifyCLI(res.Result + " " + res.Subtype)
	}
	out := reply{Text: res.Result, Model: model, CostUSD: res.TotalCost, Raw: raw}
	if names := sortedKeys(res.ModelUsage); len(names) > 0 {
		out.Model = names[0]
	}
	if u := res.Usage; u != nil {
		out.InputTokens, out.OutputTokens, out.CacheReadTokens = u.InputTokens+u.CacheCreationTokens, u.OutputTokens, u.CacheReadTokens
	}
	return out, nil
}

// findCLIResult accepts a single object or an array of messages (the last
// result entry wins).
func findCLIResult(stdout []byte) (cliResult, bool) {
	trimmed := bytes.TrimSpace(stdout)
	var one cliResult
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var msgs []json.RawMessage
		if json.Unmarshal(trimmed, &msgs) != nil {
			return one, false
		}
		for i := len(msgs) - 1; i >= 0; i-- {
			if json.Unmarshal(msgs[i], &one) == nil && one.Type == "result" {
				return one, true
			}
		}
		return cliResult{}, false
	}
	if json.Unmarshal(trimmed, &one) != nil || one.Type != "result" {
		return cliResult{}, false
	}
	return one, true
}

func sortedKeys(m map[string]any) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

var cliAuthMarkers = []string{"not logged in", "please run /login", "/login", "invalid api key", "oauth token",
	"authentication_error", "authentication failed", "authentication required", "unauthorized", "credentials",
	"token has expired", "token expired", "invalid bearer"}

// classifyCLI: a usage limit is a LimitError, login problems are
// ErrUnavailable, everything else a plain error.
func classifyCLI(text string) error {
	// classify on the whole text (a limit line may come after a long preamble),
	// cut only what goes into the error
	if le := limitError(text, time.Now()); le != nil {
		return fmt.Errorf("%w (claudecli)", le)
	}
	lower := strings.ToLower(text)
	text = truncateRunes(text, 300)
	for _, m := range cliAuthMarkers {
		if strings.Contains(lower, m) {
			return fmt.Errorf("%w: claudecli: not logged in or credentials expired (run `claude` once to log in): %s", ErrUnavailable, text)
		}
	}
	return fmt.Errorf("claudecli: %s", text)
}

func truncateRunes(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
