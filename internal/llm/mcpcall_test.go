package llm

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

const transcriptOK = `{"type":"system","subtype":"init"}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t0","name":"ToolSearch","input":{"query":"x"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t0","content":[{"type":"tool_reference","tool_name":"mcp__a__b"}]}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"mcp__a__b","input":{"limit":2,"q":"한글"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"{\"ok\":1}"}]}]}}
{"type":"result","subtype":"success","is_error":false,"result":"done"}
`

func TestParseToolTranscript(t *testing.T) {
	got, err := parseToolTranscript([]byte(transcriptOK), "mcp__a__b", []byte(`{"q":"한글","limit":2}`))
	if err != nil || len(got) != 1 || got[0] != `{"ok":1}` {
		t.Fatalf("got %v %v", got, err)
	}
	// changed arguments are refused, even though the tool ran
	_, err = parseToolTranscript([]byte(transcriptOK), "mcp__a__b", []byte(`{"q":"한글","limit":3}`))
	if !errors.Is(err, ErrToolRefused) {
		t.Fatalf("want refused, got %v", err)
	}
	// string content and tool errors
	tr := strings.Replace(transcriptOK, `"content":[{"type":"text","text":"{\"ok\":1}"}]`, `"is_error":true,"content":"boom"`, 1)
	if _, err := parseToolTranscript([]byte(tr), "mcp__a__b", []byte(`{"q":"한글","limit":2}`)); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("want tool error, got %v", err)
	}
	// model answered without calling
	if _, err := parseToolTranscript([]byte(`{"type":"result","subtype":"success","result":"done"}`), "mcp__a__b", []byte(`{}`)); !errors.Is(err, ErrToolRefused) {
		t.Fatalf("want refused, got %v", err)
	}
}

func TestToolNamePattern(t *testing.T) {
	for _, s := range []string{"Bash", "mcp__a b", "mcp__x;rm"} {
		if toolNamePattern(s) {
			t.Errorf("%q accepted", s)
		}
	}
	if !toolNamePattern("mcp__claude_ai_Notion__notion-search") {
		t.Error("notion rejected")
	}
}

// ATLAS_TOOLCALL_SMOKE=1 runs one real call through the logged-in CLI.
func TestToolCallSmoke(t *testing.T) {
	if os.Getenv("ATLAS_TOOLCALL_SMOKE") == "" {
		t.Skip("set ATLAS_TOOLCALL_SMOKE=1")
	}
	tc := NewToolCaller(Config{}, "", 0)
	got, err := tc.Call(context.Background(), ToolCall{Tool: "mcp__plugin_atlassian_atlassian__getAccessibleAtlassianResources"})
	if err != nil || len(got) == 0 || !strings.Contains(got[0], "cloudId") {
		t.Fatalf("got %v %v", got, err)
	}
	// a claude.ai connector (no plugin) through the same lean start
	got, err = tc.Call(context.Background(), ToolCall{Tool: "mcp__claude_ai_Notion__notion-get-self"})
	if err != nil || len(got) == 0 {
		t.Fatalf("notion: %v %v", got, err)
	}
}

func TestToolCallerRaisesMCPOutputCap(t *testing.T) {
	tc := NewToolCaller(Config{}, "", 0)
	found := false
	for _, e := range tc.p.extraEnv {
		if e == "MAX_MCP_OUTPUT_TOKENS=100000" {
			found = true
		}
	}
	if !found {
		t.Fatalf("extraEnv = %v", tc.p.extraEnv)
	}
}

func TestIsOutputTooLarge(t *testing.T) {
	for _, s := range []string{
		"<persisted-output>\nOutput too large (61.8KB). Full output saved to: /x",
		"Error: result (59,624 characters across 1 line) exceeds maximum allowed tokens. Output has been saved to /y",
	} {
		if !IsOutputTooLarge(s) {
			t.Errorf("not recognized: %q", s)
		}
	}
	if IsOutputTooLarge(`{"data":{"issues":[{"fields":{"summary":"Output too large 처리"}}]}}`) {
		t.Error("normal content taken as notice")
	}
}

func TestProjectDirName(t *testing.T) {
	got := projectDirName("/private/var/folders/w7/T/atlas-claude/call-854864308")
	if got != "-private-var-folders-w7-T-atlas-claude-call-854864308" {
		t.Fatal(got)
	}
}

func TestPluginSettings(t *testing.T) {
	old := userEnabledPlugins
	userEnabledPlugins = func() []string { return []string{"atlassian@claude-plugins-official", "figma@x"} }
	t.Cleanup(func() { userEnabledPlugins = old })
	if got := pluginSettings("mcp__plugin_atlassian_atlassian__searchJiraIssuesUsingJql"); got != `{"enabledPlugins":{"atlassian@claude-plugins-official":true}}` {
		t.Fatal(got)
	}
	if got := pluginSettings("mcp__claude_ai_Slack__slack_read_channel"); got != `{"enabledPlugins":{"atlassian@claude-plugins-official":true,"figma@x":true}}` {
		t.Fatal(got)
	}
	args := strings.Join(toolCallArgs("m", "mcp__x", "{}"), " ")
	if !strings.Contains(args, "--setting-sources  --settings {}") {
		t.Fatal(args)
	}
}
