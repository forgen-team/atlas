package slack

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// tsMicro parses a Slack ts ("1700000000.000100") into microseconds so
// timestamps compare as numbers.
func tsMicro(ts string) (int64, error) {
	sec, frac, _ := strings.Cut(ts, ".")
	s, err := strconv.ParseInt(sec, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("bad slack ts %q", ts)
	}
	var f int64
	if frac != "" {
		frac = (frac + "000000")[:6]
		if f, err = strconv.ParseInt(frac, 10, 64); err != nil {
			return 0, fmt.Errorf("bad slack ts %q", ts)
		}
	}
	return s*1_000_000 + f, nil
}

func microTs(m int64) string { return fmt.Sprintf("%d.%06d", m/1_000_000, m%1_000_000) }

func tsTime(ts string) string {
	m, err := tsMicro(ts)
	if err != nil {
		return ""
	}
	return time.UnixMicro(m).UTC().Format(time.RFC3339)
}

// token matches Slack's <...> markup: <url|label>, <@U1>, <#C1|name>, <!here>.
var token = regexp.MustCompile(`<([^<>|]+)(?:\|([^<>]*))?>`)

var unescape = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")

// readable turns Slack mrkdwn into plain markdown-ish text. Links become
// [label](url) (or the bare url), user mentions become @name, and code
// blocks / inline code pass through unchanged. user resolves a user id to a
// display name; its error aborts the conversion.
func readable(text string, user func(id string) (string, error)) (string, error) {
	var firstErr error
	out := token.ReplaceAllStringFunc(text, func(m string) string {
		parts := token.FindStringSubmatch(m)
		target, label := parts[1], parts[2]
		switch {
		case strings.HasPrefix(target, "@"):
			name, err := user(target[1:])
			if err != nil && firstErr == nil {
				firstErr = err
			}
			return "@" + name
		case strings.HasPrefix(target, "#"):
			if label != "" {
				return "#" + label
			}
			return target
		case strings.HasPrefix(target, "!"):
			return special(target, label)
		case label != "":
			return "[" + label + "](" + target + ")"
		}
		return target
	})
	return unescape.Replace(out), firstErr
}

// special renders <!here>, <!subteam^S1|@group>, <!date^..|fallback>.
func special(target, label string) string {
	if label != "" {
		return label
	}
	name, _, _ := strings.Cut(target[1:], "^")
	return "@" + name
}
