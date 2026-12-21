package impact

import (
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/i18n"
)

// Markdown renders a finished run for copying (결과 내보내기).
func Markdown(r Run) string {
	var b strings.Builder
	b.WriteString(i18n.T("srv.impact.md.title", r.Label, r.CreatedAt, r.State))
	if r.Graph == nil {
		if _, msg := DescribeError(r.Error); msg != "" {
			b.WriteString(i18n.T("srv.impact.md.error", msg))
		}
		return b.String()
	}
	g := r.Graph
	if nc := g.NoCodeChange; nc != nil { // nothing was walked: the changed files are the whole result
		roles := []string{}
		for _, role := range []string{"doc", "config", "data", "test", "generated", "asset", "submodule"} {
			if nc.Roles[role] > 0 {
				roles = append(roles, fmt.Sprintf("%s %d", i18n.T("srv.impact.role."+role), nc.Roles[role]))
			}
		}
		if nc.Unread > 0 { // code changed, but none the map has read
			b.WriteString(i18n.T("srv.impact.md.unread", nc.Files, nc.Unread))
		} else {
			b.WriteString(i18n.T("srv.impact.md.no_code", nc.Files, strings.Join(roles, " · ")))
		}
		if g.Diff != nil {
			for _, f := range g.Diff.Files {
				fmt.Fprintf(&b, "- %s `%s`\n", f.Status, f.Path)
			}
		}
		return b.String()
	}
	b.WriteString(i18n.T("srv.impact.md.stats", g.Stats.Seeds, g.Stats.Nodes, g.Stats.Files, g.Stats.Sources))
	if g.Truncated {
		b.WriteString(i18n.T("srv.impact.md.truncated", MaxNodes))
	}
	writeSummaryMD(&b, r.Summary)
	b.WriteString(i18n.T("srv.impact.md.seeds"))
	for _, n := range g.Seeds {
		fmt.Fprintf(&b, "- `%s`\n", nodeText(n))
	}
	writeNodesMD(&b, g.Nodes)
	if len(g.Related) > 0 {
		b.WriteString(i18n.T("srv.impact.md.related"))
		for _, n := range g.Related {
			fmt.Fprintf(&b, "- `%s` — %s · %s\n", nodeText(n), label("srv.impact.kind.", n.Via.Kind), n.Via.Detail)
		}
	}
	if len(g.Coupled) > 0 {
		b.WriteString(i18n.T("srv.impact.md.coupled"))
		for _, c := range g.Coupled {
			static := i18n.T("srv.impact.md.static_none")
			if c.StaticAlso {
				static = i18n.T("srv.impact.md.static_also")
			}
			b.WriteString(i18n.T("srv.impact.md.coupled_row", c.Source, c.Path, c.Support, c.With, c.Confidence, static))
		}
	}
	if len(g.Policies) > 0 {
		b.WriteString(i18n.T("srv.impact.md.policies"))
		for _, p := range g.Policies {
			fmt.Fprintf(&b, "- %s (%s · %s)\n", p.Title, p.Status, p.Grade)
		}
	}
	if len(g.AskPeople) > 0 {
		b.WriteString(i18n.T("srv.impact.md.people"))
		for _, p := range g.AskPeople {
			b.WriteString(i18n.T("srv.impact.md.person", p.DisplayName, p.Files, p.Share*100, p.Window))
		}
	}
	b.WriteString(i18n.T("srv.impact.md.tests", len(g.Tests.Files), len(g.Tests.Untested)))
	writeUnseenMD(&b, g.Unseen)
	return b.String()
}

func nodeText(n Node) string {
	if n.Symbol != "" {
		return n.Source + "/" + n.Symbol
	}
	return n.Source + "/" + n.Path
}

func writeSummaryMD(b *strings.Builder, s *Summary) {
	if s == nil || len(s.Items) == 0 {
		return
	}
	b.WriteString(i18n.T("srv.impact.md.summary"))
	for _, it := range s.Items {
		fmt.Fprintf(b, "- %s [%s · %s]\n", it.Text, it.Grade, strings.Join(it.Nodes, ", "))
	}
}

func writeNodesMD(b *strings.Builder, nodes []Node) {
	depth := -1
	for _, n := range nodes {
		if n.Depth != depth {
			depth = n.Depth
			b.WriteString(i18n.T("srv.impact.md.depth", depth))
		}
		v := n.Via
		b.WriteString(i18n.T("srv.impact.md.node", nodeText(n), label("srv.impact.kind.", v.Kind), label("srv.impact.certainty.", v.Certainty), n.Score))
		if v.Detail != "" {
			fmt.Fprintf(b, " · %s", v.Detail)
		}
		b.WriteString("\n")
	}
}

func writeUnseenMD(b *strings.Builder, u Unseen) {
	b.WriteString(i18n.T("srv.impact.md.unseen"))
	for k, n := range u.Counts {
		b.WriteString(i18n.T("srv.impact.md.unseen_count", k, n))
	}
	for _, a := range u.Always {
		b.WriteString(i18n.T("srv.impact.md.undetectable", a))
	}
}
