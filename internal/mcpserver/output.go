package mcpserver

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Output limits. A tool answer is one summary line and one JSON object;
// lists keep their top items and the total.
const (
	defaultLimit = 10
	maxLimit     = 50
	// maxBytes bounds the JSON of one answer (~6–8k tokens). A larger answer
	// is rendered again with half the list size until it fits.
	maxBytes = 24000
	// quoteRunes bounds code or document excerpts.
	quoteRunes = 240
)

// list is the top items of a longer list.
type list[T any] struct {
	Total int `json:"total"`
	Items []T `json:"items"`
}

func topN[T any](all []T, n int) list[T] {
	if all == nil {
		all = []T{}
	}
	return list[T]{Total: len(all), Items: all[:min(len(all), max(n, 0))]}
}

func clampLimit(n int) int {
	if n <= 0 {
		return defaultLimit
	}
	return min(n, maxLimit)
}

// rendered is one answer: the summary line and the JSON body.
type rendered struct {
	summary string
	body    any
}

// fit renders with limit and halves it until the JSON is at most maxBytes.
func fit(limit int, render func(limit int) (rendered, error)) (*mcp.CallToolResult, error) {
	for {
		r, err := render(limit)
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(r.body)
		if err != nil {
			return nil, err
		}
		if len(b) <= maxBytes || limit <= 1 {
			if len(b) > maxBytes {
				b = []byte(fmt.Sprintf(`{"error":"answer too large (%d bytes) even with limit 1"}`, len(b)))
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: r.summary + "\n" + string(b)}}}, nil
		}
		limit /= 2
	}
}

// failure is a tool error Claude can read and act on (not a protocol error).
func failure(err error) *mcp.CallToolResult {
	r := &mcp.CallToolResult{}
	r.SetError(err)
	return r
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// where is "source:path" or "source:path:line".
func where(source, path string, line int) string {
	s := path
	if source != "" {
		s = source + ":" + path
	}
	if line > 0 {
		s += fmt.Sprintf(":%d", line)
	}
	return s
}

// gradeNames explain the evidence grades of cards and claims.
var gradeNames = map[string]string{
	"code":     "confirmed by code",
	"doc":      "matches documents",
	"inferred": "inferred",
	"unknown":  "no evidence",
}
