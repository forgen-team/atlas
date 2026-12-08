package viaclaude

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// The claude.ai Slack tools answer with a JSON object whose string fields
// ("messages", "pagination_info", "result") carry markdown-ish text, e.g.
//
//	Channel: #a_06_개발 (CLQCW83AL)
//
//	=== Message from 이름 <mail@x.com> (U0123) at 2026-11-25 20:51:10 KST ===
//	Message TS: 1795607470.349469
//	> 본문 첫 줄
//	> Reactions: +1 (8)
//	> Thread: 14 replies (latest: 2026-11-24 22:59:30 KST)
//	> Files: image.png (ID: F0…, image/png, 65.9 KB)
//
// and slack_read_thread uses "=== THREAD PARENT MESSAGE ===",
// "--- Reply 1 of 3 ---", "From: …", "Time: …" blocks. The parser keeps every
// line it does not know in the message body so nothing is silently lost.

// slackMsg is one message parsed from a tool result.
type slackMsg struct {
	TS          string
	Author      string
	AuthorID    string
	Body        string
	ReplyCount  int
	Reactions   string
	Files       []string
	ThreadReply bool // came from the replies part of slack_read_thread
}

// slackPage is one parsed slack_read_channel / slack_read_thread result.
type slackPage struct {
	ChannelName string
	Messages    []slackMsg
	NextCursor  string
}

// slackUnwrap joins the text parts of a tool result; a part that is a JSON
// object contributes its string fields in key order (messages first), so
// both the wrapped and the plain form parse the same way.
func slackUnwrap(parts []string) (body, pagination string) {
	var bodies, pages []string
	for _, p := range parts {
		var obj map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(p)), &obj) != nil {
			bodies = append(bodies, p)
			continue
		}
		for _, k := range []string{"messages", "result", "text"} {
			if s, ok := obj[k].(string); ok {
				bodies = append(bodies, s)
			}
		}
		if s, ok := obj["pagination_info"].(string); ok {
			pages = append(pages, s)
		}
	}
	return strings.Join(bodies, "\n"), strings.Join(pages, "\n")
}

var (
	reChannelLine = regexp.MustCompile(`^Channel:\s*#?(.*?)\s*\(([CGD][A-Z0-9]+)\)\s*$`)
	reMsgHeader   = regexp.MustCompile(`^===\s*Message from (.*?)(?: at (.+?))?\s*===\s*$`)
	reBlockStart  = regexp.MustCompile(`^(===\s*THREAD PARENT MESSAGE\s*===|---\s*Reply \d+ of \d+\s*---)\s*$`)
	reBlockSkip   = regexp.MustCompile(`^===\s*THREAD REPLIES.*===\s*$`)
	reTS          = regexp.MustCompile(`^Message TS:\s*(\d+\.\d+)\s*$`)
	reAuthor      = regexp.MustCompile(`^(.*?)(?:\s*<[^<>]*>)?(?:\s*\(([UBW][A-Z0-9]+)\))?\s*$`)
	reThread      = regexp.MustCompile(`^Thread:\s*(\d+)\s+repl`)
	// cursor: `abc` or cursor: "abc" in pagination_info.
	reCursor = regexp.MustCompile("cursor:\\s*[`\"]([^`\"\\s]+)[`\"]")
)

// parseSlack parses one tool result; messages after the "THREAD REPLIES"
// header (or a "--- Reply" block) are marked ThreadReply.
func parseSlack(parts []string) slackPage {
	text, pag := slackUnwrap(parts)
	var pg slackPage
	if m := reCursor.FindStringSubmatch(pag); m != nil {
		pg.NextCursor = m[1]
	} else if m := reCursor.FindStringSubmatch(text); m != nil && strings.Contains(text, "more") {
		pg.NextCursor = m[1]
	}
	var cur *slackMsg
	var body []string
	inReplies := false
	flush := func() {
		if cur != nil && cur.TS != "" {
			cur.Body = strings.TrimSpace(strings.Join(body, "\n"))
			pg.Messages = append(pg.Messages, *cur)
		}
		cur, body = nil, nil
	}
	start := func() { flush(); cur = &slackMsg{ThreadReply: inReplies} }
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimRight(line, " \r")
		switch {
		case reChannelLine.MatchString(t) && cur == nil:
			pg.ChannelName = reChannelLine.FindStringSubmatch(t)[1]
		case reMsgHeader.MatchString(t):
			start()
			cur.Author, cur.AuthorID = splitAuthor(reMsgHeader.FindStringSubmatch(t)[1])
		case reBlockSkip.MatchString(t):
			flush()
			inReplies = true
		case reBlockStart.MatchString(t):
			if strings.HasPrefix(t, "---") {
				inReplies = true
			}
			start()
		case cur == nil:
			// preamble outside any message (pagination hints, headers)
		case strings.HasPrefix(t, "From:") && cur.TS == "":
			cur.Author, cur.AuthorID = splitAuthor(strings.TrimSpace(strings.TrimPrefix(t, "From:")))
		case strings.HasPrefix(t, "Time:") && cur.TS == "":
		case reTS.MatchString(t) && cur.TS == "":
			cur.TS = reTS.FindStringSubmatch(t)[1]
		case strings.HasPrefix(t, ">"):
			addBodyLine(cur, &body, strings.TrimPrefix(strings.TrimPrefix(t, ">"), " "))
		default:
			body = append(body, t) // unknown line: keep it
		}
	}
	flush()
	return pg
}

// addBodyLine routes the known metadata lines to fields; the rest is text.
func addBodyLine(m *slackMsg, body *[]string, l string) {
	switch {
	case strings.HasPrefix(l, "Reactions:"):
		m.Reactions = strings.TrimSpace(strings.TrimPrefix(l, "Reactions:"))
	case reThread.MatchString(l):
		m.ReplyCount, _ = strconv.Atoi(reThread.FindStringSubmatch(l)[1])
	case strings.HasPrefix(l, "Files:"):
		m.Files = append(m.Files, strings.TrimSpace(strings.TrimPrefix(l, "Files:")))
		*body = append(*body, l)
	default:
		*body = append(*body, l)
	}
}

// splitAuthor turns `이름 <mail> (U0123)` into ("이름", "U0123").
func splitAuthor(s string) (name, id string) {
	m := reAuthor.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return strings.TrimSpace(s), ""
	}
	name = strings.TrimSpace(m[1])
	if name == "" {
		name = m[2]
	}
	return name, m[2]
}

// slackToken matches Slack markup: <url|label>, <@U1|name>, <#C1|name>, <!here>.
var slackToken = regexp.MustCompile(`<([^<>|\s]+)(?:\|([^<>]*))?>`)

var slackUnescape = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")

// slackReadable mirrors slack.readable without user lookups: the connector
// already gives the label (<@U1|이름>), else the id stays.
func slackReadable(text string) string {
	out := slackToken.ReplaceAllStringFunc(text, func(s string) string {
		p := slackToken.FindStringSubmatch(s)
		target, label := p[1], p[2]
		switch {
		case strings.HasPrefix(target, "@"):
			return "@" + slackFirst(strings.TrimPrefix(label, "@"), target[1:])
		case strings.HasPrefix(target, "#"):
			return "#" + slackFirst(label, target[1:])
		case strings.HasPrefix(target, "!"):
			if label != "" {
				return label
			}
			name, _, _ := strings.Cut(target[1:], "^")
			return "@" + name
		case label != "" && label != target:
			return "[" + label + "](" + target + ")"
		}
		if strings.HasPrefix(target, "mailto:") {
			return strings.TrimPrefix(target, "mailto:")
		}
		return target
	})
	return slackUnescape.Replace(out)
}

func slackFirst(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}
