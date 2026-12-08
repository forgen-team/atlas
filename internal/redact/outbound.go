package redact

import (
	"errors"
	"fmt"
	"strings"
)

// MaxOutboundBytes is the default upper bound of one outbound request body.
const MaxOutboundBytes = 512 << 10

var (
	// ErrDenied: the text refers to something on the user's "do not send" list.
	ErrDenied = errors.New("redact: text matches the do-not-send list")
	// ErrTooLarge: the text is over the request size limit.
	ErrTooLarge = errors.New("redact: text exceeds the request size limit")
)

// Denylist is the user's "do not send" list (design §8.2). The evidence text
// refers to its sources by path, Slack channel and Jira key, so entries are
// matched against the text itself.
type Denylist struct {
	Paths       []string // path prefix by components: "hr/" or "apps/payroll" hits "apps/payroll/a.go", not "apps/payroll2"
	Channels    []string // Slack channel name, with or without '#', case-insensitive: hits "#hr-private"
	ProjectKeys []string // Jira project key: "HR" hits "HR-123"
	MaxBytes    int      // request size limit; 0 means MaxOutboundBytes
}

// Report counts the replacements of one Outbound call by kind; it never
// holds a value.
type Report struct {
	Counts  map[string]int // newly masked by this call, by kind
	Total   int            // sum of Counts
	Markers int            // «SECRET:…»/«PII:…» in the result, including masks from collection time
	Bytes   int            // size of the result
}

// Outbound is the last filter before a request leaves the machine: it checks
// the size limit and the do-not-send list, then re-applies every masking rule
// (rules may have changed since collection). On error the text must not be sent.
func Outbound(text string, deny Denylist) (out string, report Report, err error) {
	limit := deny.MaxBytes
	if limit <= 0 {
		limit = MaxOutboundBytes
	}
	if len(text) > limit {
		return "", Report{}, fmt.Errorf("%w: %d > %d bytes", ErrTooLarge, len(text), limit)
	}
	if kind, entry, hit := deny.match(text); hit {
		return "", Report{}, fmt.Errorf("%w: %s %q", ErrDenied, kind, entry)
	}
	out, counts := scan(text)
	report = Report{Counts: counts, Bytes: len(out), Markers: strings.Count(out, "«SECRET:") + strings.Count(out, "«PII:")}
	for _, c := range counts {
		report.Total += c
	}
	return out, report, nil
}

// match returns the first deny entry the text refers to.
func (d Denylist) match(text string) (kind, entry string, hit bool) {
	for _, p := range d.Paths {
		if p = strings.TrimLeft(strings.TrimPrefix(strings.TrimSpace(p), "./"), "/"); p != "" && mentionsPath(text, p) {
			return "path", p, true
		}
	}
	lower := strings.ToLower(text)
	for _, c := range d.Channels {
		if c = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(c), "#")); c != "" && mentionsChannel(lower, "#"+c) {
			return "channel", c, true
		}
	}
	for _, k := range d.ProjectKeys {
		if k = strings.TrimSpace(k); k != "" && mentionsKey(text, k) {
			return "project_key", k, true
		}
	}
	return "", "", false
}

func isPathChar(c byte) bool { return isWord(c) || c == '.' || c == '-' || c == '/' }

// mentionsPath: p starts a path token (not the middle of another path) and
// ends at a component boundary unless p itself ends with '/'.
func mentionsPath(text, p string) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], p)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(p)
		if startsPath(text, start) && (strings.HasSuffix(p, "/") || end == len(text) || !isPathChar(text[end]) || text[end] == '/') {
			return true
		}
		from = start + 1
	}
}

// startsPath: the token before start is not a path character, ignoring one leading '/'.
func startsPath(text string, start int) bool {
	if start > 0 && text[start-1] == '/' {
		start--
	}
	return start == 0 || !isPathChar(text[start-1])
}

func mentionsChannel(lower, name string) bool {
	for from := 0; ; {
		i := strings.Index(lower[from:], name)
		if i < 0 {
			return false
		}
		end := from + i + len(name)
		if end == len(lower) || !(isWord(lower[end]) || lower[end] == '-' || lower[end] >= 0x80) {
			return true
		}
		from += i + 1
	}
}

// mentionsKey: KEY-<digits> not glued to a longer word on the left.
func mentionsKey(text, key string) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], key+"-")
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(key) + 1
		if (start == 0 || !isWord(text[start-1])) && end < len(text) && isDigit(text[end]) {
			return true
		}
		from = start + 1
	}
}
