package evidence

import "fmt"

// LocationText is a one-line, human-openable place of an evidence
// (path:lines @commit, PR #n, issue key, URL, heading, #channel).
func LocationText(ev Evidence) string {
	l := ev.Locator
	switch {
	case ev.Kind == KindCodeSpan && l.Path != "":
		s := l.Path
		if l.StartLine > 0 {
			s += fmt.Sprintf(":%d", l.StartLine)
			if l.EndLine > l.StartLine {
				s += fmt.Sprintf("-%d", l.EndLine)
			}
		}
		if l.Commit != "" {
			s += " @" + l.Commit[:min(7, len(l.Commit))]
		}
		return s
	case l.PRNumber > 0:
		return fmt.Sprintf("PR #%d", l.PRNumber)
	case l.IssueKey != "":
		return l.IssueKey
	case l.URL != "":
		return l.URL
	case l.Heading != "":
		return l.Heading
	case l.Channel != "":
		return "#" + l.Channel
	}
	return ev.Kind
}
