// Package viaclaude collects Jira, Confluence, Slack and Notion through the
// connectors the owner already connected to Claude (claude.ai Slack/Notion,
// the Atlassian plugin) instead of API tokens. Each read is one MCP tool call
// made by the local `claude -p` (llm.ToolCaller): atlas chooses the tool and
// the exact arguments, the model only issues the call, and atlas parses the
// tool's raw result from the transcript — so the data is the connector's, not
// the model's words.
//
// Rules every connector here keeps:
//   - only tools in ReadOnlyTools may be called (enforced in Call);
//   - items use the same kinds as the token connectors (issue, issue_comment,
//     doc, slack_msg, ...) so linkchain, cards and eval treat them the same;
//   - no secret: the source has no credential, the login is Claude's;
//   - the content passes through Claude (Anthropic) — the sources screen says
//     so when such a source is added (the owner's choice, 2026-11-26).
package viaclaude

import (
	"context"
	"fmt"
	"time"

	"github.com/forgen-team/atlas/internal/llm"
)

// Kinds registered by this package.
const (
	KindJira       = "jira-claude"
	KindConfluence = "confluence-claude"
	KindSlack      = "slack-claude"
	KindNotion     = "notion-claude"
)

// Caller makes one MCP tool call and returns its raw result text parts.
// llm.ToolCaller implements it; tests use a fake.
type Caller interface {
	Call(ctx context.Context, call llm.ToolCall) ([]string, error)
}

// ReadOnlyTools are the only tools this package may call. Anything that can
// write (send_message, create*, update*, edit*, transition*, execute*) is
// absent on purpose.
var ReadOnlyTools = map[string]bool{
	// Atlassian plugin
	"mcp__plugin_atlassian_atlassian__getAccessibleAtlassianResources": true,
	"mcp__plugin_atlassian_atlassian__atlassianUserInfo":               true,
	"mcp__plugin_atlassian_atlassian__searchJiraIssuesUsingJql":        true,
	"mcp__plugin_atlassian_atlassian__getJiraIssue":                    true,
	"mcp__plugin_atlassian_atlassian__listJiraIssueComments":           true,
	"mcp__plugin_atlassian_atlassian__searchConfluence":                true,
	"mcp__plugin_atlassian_atlassian__executeRead":                     true, // name 은 bitbucket.go 의 허용 목록(bbReadOps)으로 다시 제한
	"mcp__plugin_atlassian_atlassian__getConfluenceContent":            true,
	// claude.ai Slack
	"mcp__claude_ai_Slack__slack_list_user_channels":        true,
	"mcp__claude_ai_Slack__slack_search_channels":           true,
	"mcp__claude_ai_Slack__slack_read_channel":              true,
	"mcp__claude_ai_Slack__slack_read_thread":               true,
	"mcp__claude_ai_Slack__slack_search_public_and_private": true,
	"mcp__claude_ai_Slack__slack_read_user_profile":         true,
	// claude.ai Notion
	"mcp__claude_ai_Notion__notion-search":    true,
	"mcp__claude_ai_Notion__notion-fetch":     true,
	"mcp__claude_ai_Notion__notion-get-self":  true,
	"mcp__claude_ai_Notion__notion-get-users": true,
}

// call refuses tools outside ReadOnlyTools before anything runs.
func call(ctx context.Context, c Caller, tool string, args map[string]any) ([]string, error) {
	if !ReadOnlyTools[tool] {
		return nil, fmt.Errorf("viaclaude: tool %s is not on the read-only list", tool)
	}
	return c.Call(ctx, llm.ToolCall{Tool: tool, Args: args})
}

// newCaller is the real caller; tests replace it.
var newCaller = func() Caller {
	return llm.NewToolCaller(llm.Config{CLIConcurrency: 4}, "", 240*time.Second)
}
