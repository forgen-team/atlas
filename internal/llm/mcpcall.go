package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// ToolCall asks the local, logged-in Claude Code CLI to call one MCP tool of
// the owner's connected connectors (claude.ai Slack/Notion, the Atlassian
// plugin, ...) exactly once with the given arguments, and returns the tool's
// raw result text — read from the stream-json transcript, never from what the
// model says. The model is only the hand that presses the button:
//   - only ToolSearch (MCP tools load lazily) and the one tool are allowed;
//   - the call must use exactly the requested arguments, or it is refused;
//   - the caller decides which tools are allowed at all (read-only lists).
//
// Unlike complete(), the user's settings and MCP servers stay on: that is
// where the connectors live.
type ToolCall struct {
	Tool string
	Args map[string]any
}

// ToolCaller runs ToolCalls through the claude CLI.
type ToolCaller struct {
	p       *claudeProvider
	model   string
	timeout time.Duration
}

// DefaultToolModel is small and cheap: it only has to issue the call.
const DefaultToolModel = "claude-haiku-5-5"

// NewToolCaller builds a caller; model "" = DefaultToolModel, timeout 0 = 180s.
func NewToolCaller(cfg Config, model string, timeout time.Duration) *ToolCaller {
	if model == "" {
		model = DefaultToolModel
	}
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	p := newClaudeCLI(cfg)
	// A connector page can be large (a Jira search page measured ~60k chars):
	// above the CLI's default MCP output cap the result is spilled to a file
	// instead of returned. Raise the cap; callers still shrink pages on
	// "exceeds maximum allowed tokens".
	p.extraEnv = []string{"MAX_MCP_OUTPUT_TOKENS=" + strconv.Itoa(MaxToolOutputTokens)}
	return &ToolCaller{p: p, model: model, timeout: timeout}
}

// MaxToolOutputTokens is the MCP tool output cap given to the child CLI.
const MaxToolOutputTokens = 100000

// ErrToolOutputTooLarge means the tool ran but the CLI replaced its result
// with a notice (over the output cap, or spilled to a file).
var ErrToolOutputTooLarge = errors.New("tool result too large (exceeds maximum allowed tokens)")

// IsOutputTooLarge reports a result text that is only the CLI's notice.
// Forms seen in real pulls (2026-11-26): "... exceeds maximum allowed
// tokens ..." and "<persisted-output> Output too large (61.8KB). Full output
// saved to: ..." (the saved file is gone once the call ends).
func IsOutputTooLarge(s string) bool {
	head := s[:min(len(s), 400)]
	return strings.Contains(head, "exceeds maximum allowed tokens") ||
		strings.HasPrefix(strings.TrimSpace(head), "<persisted-output>") || strings.Contains(head, "Output too large (")
}

// ErrToolRefused means the model did not make the exact call asked for.
var ErrToolRefused = errors.New("claude did not make the requested tool call")

// Call runs one tool call and returns the text parts of its result. A call
// the model did not make is tried once more: right after start a connector
// can still be connecting (seen once in 7 real runs).
func (t *ToolCaller) Call(ctx context.Context, call ToolCall) ([]string, error) {
	out, err := t.call(ctx, call)
	if errors.Is(err, ErrToolRefused) && ctx.Err() == nil {
		return t.call(ctx, call)
	}
	return out, err
}

func (t *ToolCaller) call(ctx context.Context, call ToolCall) ([]string, error) {
	if !cliModelPattern.MatchString(t.model) {
		return nil, fmt.Errorf("toolcall: invalid model %q", t.model)
	}
	if !toolNamePattern(call.Tool) {
		return nil, fmt.Errorf("toolcall: invalid tool name %q", call.Tool)
	}
	args := call.Args
	if args == nil {
		args = map[string]any{}
	}
	argJSON, err := json.Marshal(args)
	if err != nil {
		return nil, fmt.Errorf("toolcall: args: %w", err)
	}
	bin := resolveClaudeBin(t.p.bin)
	if bin == "" {
		return nil, fmt.Errorf("%w: claudecli: claude executable not found", ErrUnavailable)
	}
	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	if err := t.p.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-t.p.slots }()

	prompt := fmt.Sprintf("도구 %s 를 정확히 다음 JSON 인자로 한 번만 호출하라. 인자를 하나도 바꾸거나 더하지 마라.\n%s\n"+
		"호출이 끝나면 done 한 단어만 답하라. 다른 도구는 부르지 마라.", call.Tool, argJSON)
	stdout, stderr, runErr := t.p.run(ctx, bin, toolCallArgs(t.model, call.Tool, pluginSettings(call.Tool)), prompt)
	if ctx.Err() != nil {
		return nil, fmt.Errorf("toolcall %s: %w", call.Tool, ctx.Err())
	}
	out, perr := parseToolTranscript(stdout, call.Tool, argJSON)
	if perr == nil {
		for _, txt := range out {
			if IsOutputTooLarge(txt) {
				// The CLI kept only a notice, not the data: never hand that
				// on as content. Callers ask for a smaller page.
				return nil, fmt.Errorf("%w: %s: %s", ErrToolOutputTooLarge, call.Tool, truncateRunes(txt, 160))
			}
		}
		return out, nil
	}
	if runErr != nil && len(bytes.TrimSpace(stdout)) == 0 {
		return nil, classifyCLI(strings.TrimSpace(stderr + " " + runErr.Error()))
	}
	return nil, perr
}

// toolCallArgs: the user's settings are NOT loaded (--setting-sources "")
// — their hooks and plugins cost ~40s per start (measured 45-53s vs 7s for
// the same call, 2026-11-26) — and only the plugin owning the tool is
// switched back on. claude.ai connectors load either way.
func toolCallArgs(model, tool, settings string) []string {
	return []string{"-p", "--model", model, "--max-turns", "4", "--output-format", "stream-json", "--verbose",
		"--tools", "ToolSearch", "--allowedTools", "ToolSearch," + tool,
		"--disallowedTools", cliDisallowedTools, "--no-session-persistence",
		"--setting-sources", "", "--settings", settings}
}

// pluginSettings picks the plugins to switch back on. A plugin tool
// ("mcp__plugin_<name>_<server>__op") gets just its plugin. Any other tool
// (claude.ai connectors) gets all of the user's enabled plugins: measured
// 2026-11-26, claude.ai connectors do not load at all when no plugin is on,
// and with plugins on (hooks still off) a call takes ~10s instead of ~45s.
func pluginSettings(tool string) string {
	enabled := map[string]bool{}
	name, isPlugin := pluginName(tool)
	for _, key := range userEnabledPlugins() {
		if !isPlugin || strings.HasPrefix(key, name+"@") {
			enabled[key] = true
		}
	}
	b, _ := json.Marshal(map[string]any{"enabledPlugins": enabled})
	return string(b)
}

func pluginName(tool string) (string, bool) {
	rest, ok := strings.CutPrefix(tool, "mcp__plugin_")
	if !ok {
		return "", false
	}
	name, _, ok := strings.Cut(rest, "_")
	return name, ok && name != ""
}

// userEnabledPlugins reads enabledPlugins of the user's settings.json.
var userEnabledPlugins = func() []string {
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		dir = filepath.Join(home, ".claude")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return nil
	}
	var st struct {
		EnabledPlugins map[string]bool `json:"enabledPlugins"`
	}
	if json.Unmarshal(raw, &st) != nil {
		return nil
	}
	out := []string{}
	for k, on := range st.EnabledPlugins {
		if on {
			out = append(out, k)
		}
	}
	return out
}

func toolNamePattern(s string) bool {
	if !strings.HasPrefix(s, "mcp__") || len(s) > 200 {
		return false
	}
	for _, r := range s {
		if !(r == '_' || r == '-' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// transcript lines of `--output-format stream-json --verbose`.
type streamLine struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type contentBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
	Text      string          `json:"text"`
}

// parseToolTranscript finds the tool_use of `tool` whose input equals want
// and returns the text of its tool_result.
func parseToolTranscript(stdout []byte, tool string, want []byte) ([]string, error) {
	var wantV any
	if err := json.Unmarshal(want, &wantV); err != nil {
		return nil, err
	}
	callID, other := "", ""
	var final *streamLine
	sc := bufio.NewScanner(bytes.NewReader(stdout))
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var l streamLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		switch l.Type {
		case "result":
			ll := l
			final = &ll
		case "assistant":
			for _, b := range blocks(l.Message.Content) {
				if b.Type != "tool_use" || b.Name == "ToolSearch" {
					continue
				}
				var got any
				if b.Name == tool && json.Unmarshal(b.Input, &got) == nil && reflect.DeepEqual(got, wantV) {
					callID = b.ID
				} else {
					other = b.Name + " " + string(b.Input)
				}
			}
		case "user":
			for _, b := range blocks(l.Message.Content) {
				if b.Type != "tool_result" || callID == "" || b.ToolUseID != callID {
					continue
				}
				texts := resultTexts(b.Content)
				if b.IsError {
					return nil, fmt.Errorf("toolcall %s: tool error: %s", tool, truncateRunes(strings.Join(texts, " "), 300))
				}
				return texts, nil
			}
		}
	}
	if other != "" {
		return nil, fmt.Errorf("%w: %s (got %s)", ErrToolRefused, tool, truncateRunes(other, 200))
	}
	if final != nil && (final.IsError || final.Subtype != "success") {
		return nil, classifyCLI(final.Result + " " + final.Subtype)
	}
	return nil, fmt.Errorf("%w: %s", ErrToolRefused, tool)
}

func blocks(raw json.RawMessage) []contentBlock {
	var bs []contentBlock
	if json.Unmarshal(raw, &bs) != nil {
		return nil
	}
	return bs
}

func resultTexts(raw json.RawMessage) []string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []string{s}
	}
	var parts []contentBlock
	_ = json.Unmarshal(raw, &parts)
	out := []string{}
	for _, p := range parts {
		if p.Type == "text" {
			out = append(out, p.Text)
		}
	}
	return out
}
