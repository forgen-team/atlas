package main

import "github.com/forgen-team/atlas/internal/i18n"

// Usage of `atlas mcp` (cli_mcp.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.mcp": {
			En: "  atlas [--data-dir DIR] mcp [--workspace <workspace>]\n" +
				"      (local MCP server for Claude Code, over stdio · read-only. Setup: claude mcp add atlas -- atlas mcp)",
			Ko: "  atlas [--data-dir DIR] mcp [--workspace <작업공간>]\n" +
				"      (Claude Code 용 로컬 MCP 서버, stdio · 읽기 전용. 설정: claude mcp add atlas -- atlas mcp)"},
	})
}
