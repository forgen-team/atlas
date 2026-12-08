package jira

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// node is one Atlassian Document Format node.
type node struct {
	Type    string         `json:"type"`
	Text    string         `json:"text"`
	Attrs   map[string]any `json:"attrs"`
	Marks   []mark         `json:"marks"`
	Content []node         `json:"content"`
}

type mark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs"`
}

// ADFToText turns an ADF document (or, defensively, a plain JSON string) into
// readable markdown-ish text: headings as #, lists as -, code kept fenced.
func ADFToText(raw json.RawMessage) string {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return ""
		}
		return strings.TrimSpace(s)
	}
	var doc node
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ""
	}
	return strings.TrimSpace(collapseBlank(block(doc, "")))
}

// collapseBlank limits runs of blank lines to one.
func collapseBlank(s string) string {
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return s
}

// block renders a block-level node; prefix is prepended to every line
// (blockquote and list continuation).
func block(n node, prefix string) string {
	switch n.Type {
	case "paragraph":
		return indent(inline(n), prefix) + "\n\n"
	case "heading":
		return prefix + strings.Repeat("#", level(n)) + " " + inline(n) + "\n\n"
	case "codeBlock":
		lang, _ := n.Attrs["language"].(string)
		return indent("```"+lang+"\n"+plain(n)+"\n```", prefix) + "\n\n"
	case "blockquote":
		return children(n, prefix+"> ")
	case "bulletList", "orderedList", "taskList", "decisionList":
		return list(n, prefix) + "\n"
	case "rule":
		return prefix + "---\n\n"
	case "table":
		return table(n, prefix) + "\n"
	case "mediaSingle", "mediaGroup", "media":
		return prefix + "[첨부 미디어]\n\n"
	case "expand", "nestedExpand":
		title, _ := n.Attrs["title"].(string)
		return indent(title, prefix) + "\n\n" + children(n, prefix)
	}
	return children(n, prefix)
}

func children(n node, prefix string) string {
	var b strings.Builder
	for _, c := range n.Content {
		if isInline(c) {
			b.WriteString(indent(inline(node{Content: []node{c}}), prefix))
			continue
		}
		b.WriteString(block(c, prefix))
	}
	return b.String()
}

func isInline(n node) bool {
	switch n.Type {
	case "text", "hardBreak", "mention", "emoji", "inlineCard", "status", "date":
		return true
	}
	return false
}

func level(n node) int {
	if f, ok := n.Attrs["level"].(float64); ok && f >= 1 && f <= 6 {
		return int(f)
	}
	return 1
}

func list(n node, prefix string) string {
	var b strings.Builder
	for i, item := range n.Content {
		marker := "- "
		switch n.Type {
		case "orderedList":
			marker = fmt.Sprintf("%d. ", i+1)
		case "taskList":
			marker = "- [ ] "
			if st, _ := item.Attrs["state"].(string); st == "DONE" {
				marker = "- [x] "
			}
		}
		body := strings.TrimPrefix(itemBody(item, prefix+"  "), prefix+"  ")
		b.WriteString(prefix + marker + body + "\n")
	}
	return b.String()
}

// itemBody renders a list item tightly: paragraphs and nested blocks follow
// each other without blank lines.
func itemBody(item node, prefix string) string {
	var lines []string
	for _, c := range item.Content {
		var s string
		if c.Type == "paragraph" {
			s = indent(inline(c), prefix)
		} else {
			s = block(c, prefix)
		}
		lines = append(lines, strings.TrimRight(s, "\n"))
	}
	return strings.Join(lines, "\n")
}

// table renders rows as "a | b | c" lines; the first row is the header.
func table(n node, prefix string) string {
	var b strings.Builder
	for r, row := range n.Content {
		cells := make([]string, 0, len(row.Content))
		for _, cell := range row.Content {
			cells = append(cells, strings.Join(strings.Fields(strings.ReplaceAll(children(cell, ""), "\n", " ")), " "))
		}
		b.WriteString(prefix + "| " + strings.Join(cells, " | ") + " |\n")
		if r == 0 {
			b.WriteString(prefix + "|" + strings.Repeat(" --- |", len(cells)) + "\n")
		}
	}
	return b.String()
}

// inline renders the inline children of n.
func inline(n node) string {
	var b strings.Builder
	for _, c := range n.Content {
		switch c.Type {
		case "text":
			b.WriteString(markText(c))
		case "hardBreak":
			b.WriteString("\n")
		case "mention":
			b.WriteString(attr(c, "text", "@멘션"))
		case "emoji":
			b.WriteString(attr(c, "text", attr(c, "shortName", "")))
		case "inlineCard":
			b.WriteString(attr(c, "url", ""))
		case "status":
			b.WriteString("[" + attr(c, "text", "") + "]")
		case "date":
			b.WriteString(dateText(attr(c, "timestamp", "")))
		default:
			b.WriteString(inline(c))
		}
	}
	return b.String()
}

func markText(n node) string {
	s := n.Text
	for _, m := range n.Marks {
		switch m.Type {
		case "code":
			s = "`" + s + "`"
		case "link":
			if href, _ := m.Attrs["href"].(string); href != "" && href != s {
				s = s + " (" + href + ")"
			}
		}
	}
	return s
}

// plain concatenates the raw text below n (code blocks keep it verbatim).
func plain(n node) string {
	var b strings.Builder
	for _, c := range n.Content {
		b.WriteString(c.Text)
		b.WriteString(plain(c))
	}
	return b.String()
}

func attr(n node, key, def string) string {
	if v, ok := n.Attrs[key].(string); ok && v != "" {
		return v
	}
	return def
}

func dateText(ms string) string {
	var v int64
	if _, err := fmt.Sscan(ms, &v); err != nil {
		return ms
	}
	return time.UnixMilli(v).UTC().Format("2006-01-02")
}

func indent(s, prefix string) string {
	if prefix == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}
