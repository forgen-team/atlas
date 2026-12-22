package changes

import (
	"context"
	"strings"

	"github.com/forgen-team/atlas/internal/impact"
)

// commentMask marks the lines of a file that hold only a comment or
// nothing: line comments (//, # , --) and block comments (/* */, <!-- -->)
// that open at the start of a line. A comment after code leaves the line code.
func commentMask(lines []string) []bool {
	out := make([]bool, len(lines))
	end := "" // the closing mark of the open block comment
	for i, l := range lines {
		s := strings.TrimSpace(l)
		for {
			if end != "" {
				at := strings.Index(s, end)
				if at < 0 {
					s = ""
					break
				}
				s, end = strings.TrimSpace(s[at+len(end):]), ""
				continue
			}
			switch {
			case strings.HasPrefix(s, "/*"):
				s, end = s[2:], "*/"
				continue
			case strings.HasPrefix(s, "<!--"):
				s, end = s[4:], "-->"
				continue
			}
			break
		}
		out[i] = s == "" || lineComment(s)
	}
	return out
}

func lineComment(s string) bool {
	switch {
	case strings.HasPrefix(s, "//"):
		return true
	case s == "#" || strings.HasPrefix(s, "# ") || strings.HasPrefix(s, "##") || strings.HasPrefix(s, "#!"):
		return true
	case s == "--" || strings.HasPrefix(s, "-- "):
		return true
	}
	return false
}

// onlyComments: every changed line is a comment or blank (by the masks of
// the file before and now). No changed line is only comments too.
func onlyComments(lines []Line, before, now []bool) bool {
	in := func(m []bool, n int) bool { return n >= 1 && n <= len(m) && m[n-1] }
	for _, l := range lines {
		if l.Op == "-" && !in(before, l.Old) || l.Op == "+" && !in(now, l.New) {
			return false
		}
	}
	return true
}

func (t *texts) mask(ctx context.Context, snapshotID, path string) ([]bool, error) {
	k := snapshotID + "\x00" + path
	if m, ok := t.masks[k]; ok {
		return m, nil
	}
	l, _, err := t.lines(ctx, snapshotID, path)
	if err != nil {
		return nil, err
	}
	m := commentMask(l)
	t.masks[k] = m
	return m, nil
}

// realFile: the file changed by more than comments and blank lines from
// the snapshot before to now (a file missing on either side, or unreadable, did).
func (t *texts) realFile(ctx context.Context, prev, now, path string) (bool, error) {
	if prev == "" || now == "" {
		return true, nil
	}
	a, ok, err := t.lines(ctx, prev, path)
	if err != nil || !ok {
		return true, err
	}
	b, ok, err := t.lines(ctx, now, path)
	if err != nil || !ok {
		return true, err
	}
	d := lineDiff(a, b, 1, 1)
	if len(d) == 0 {
		return false, nil
	}
	ma, err := t.mask(ctx, prev, path)
	if err != nil {
		return true, err
	}
	mb, err := t.mask(ctx, now, path)
	if err != nil {
		return true, err
	}
	return !onlyComments(d, ma, mb), nil
}

// dropQuiet keeps, of each changed feature, the files changed by more than
// comments; a feature left without any is not changed.
func (t *texts) dropQuiet(ctx context.Context, d Diff, repo, prev, now string) (Diff, error) {
	real := map[string]bool{}
	var kept []Feature
	for _, f := range d.Changed {
		var files []string
		for _, k := range f.Files {
			r, seen := real[k]
			if !seen {
				path, ok := strings.CutPrefix(k, repo+":")
				r = !ok
				if ok {
					var err error
					if r, err = t.realFile(ctx, prev, now, path); err != nil {
						return d, err
					}
				}
				real[k] = r
			}
			if r {
				files = append(files, k)
			}
		}
		if len(files) > 0 || len(f.Files) == 0 {
			f.Files = files
			kept = append(kept, f)
		}
	}
	d.Changed = kept
	return d.nonNil(), nil
}

// change is a changed seed with all its changed lines (old/new: its line
// spans before and now, 0 when it has none there).
type change struct {
	n                              impact.Node
	s                              Symbol
	lines                          []Line
	oldFrom, oldTo, newFrom, newTo int
	known                          bool // its text now and before (if any) was read
}

// changes are the seeds that changed more than comments, each with its own
// lines: a symbol (or file) holding other changed seeds keeps only its
// lines outside them, and leaves when none are left.
func (t *texts) changes(ctx context.Context, prev string, seeds []impact.Node) ([]change, error) {
	all := make([]change, 0, len(seeds))
	for _, n := range seeds {
		c, err := t.change(ctx, prev, n)
		if err != nil {
			return nil, err
		}
		all = append(all, c)
	}
	var out []change
	for i, c := range all {
		if !c.known {
			out = append(out, c)
			continue
		}
		lines := c.lines
		for j, in := range all {
			if i == j || in.n.Path != c.n.Path || !inside(in, c) {
				continue
			}
			lines = outside(lines, in)
		}
		if len(lines) == 0 {
			continue
		}
		if prev != "" {
			before, err := t.mask(ctx, prev, c.n.Path)
			if err != nil {
				return nil, err
			}
			now, err := t.mask(ctx, c.n.SnapshotID, c.n.Path)
			if err != nil {
				return nil, err
			}
			if !c.s.New && onlyComments(lines, before, now) {
				continue
			}
		}
		c.lines = lines
		out = append(out, c)
	}
	return out, nil
}

// inside: in is a seed within c's span now (and not c's own span).
func inside(in, c change) bool {
	if in.newFrom == 0 || c.newFrom == 0 {
		return false
	}
	if in.newFrom == c.newFrom && in.newTo == c.newTo {
		return false
	}
	return c.newFrom <= in.newFrom && in.newTo <= c.newTo
}

// outside are the lines not in the spans of in (now, and before if it had one).
func outside(lines []Line, in change) []Line {
	var out []Line
	cut := false
	for _, l := range lines {
		if l.Op == "+" && l.New >= in.newFrom && l.New <= in.newTo || l.Op == "-" && in.oldFrom > 0 && l.Old >= in.oldFrom && l.Old <= in.oldTo {
			cut = true
			continue
		}
		if cut && len(out) > 0 {
			l.Gap = true
		}
		cut = false
		out = append(out, l)
	}
	return out
}

// quietSeeds are the ids of the graph's seeds that changed only comments
// (or only inside other changed seeds).
func (t *texts) quietSeeds(ctx context.Context, prev string, g *impact.Graph) (map[string]bool, error) {
	quiet := map[string]bool{}
	if g == nil {
		return quiet, nil
	}
	kept, err := t.changes(ctx, prev, g.Seeds)
	if err != nil {
		return nil, err
	}
	live := map[string]bool{}
	for _, c := range kept {
		live[c.n.ID] = true
	}
	for _, n := range g.Seeds {
		if !live[n.ID] {
			quiet[n.ID] = true
		}
	}
	return quiet, nil
}

// withoutQuiet is the graph without the quiet seeds and the places reached
// only from them.
func withoutQuiet(g *impact.Graph, quiet map[string]bool) *impact.Graph {
	if g == nil || len(quiet) == 0 {
		return g
	}
	byID := map[string]impact.Node{}
	for _, n := range g.Nodes {
		byID[n.ID] = n
	}
	root := func(n impact.Node) string {
		for step := 0; n.Via != nil && step < 64; step++ {
			from, ok := byID[n.Via.From]
			if !ok {
				return n.Via.From
			}
			n = from
		}
		return n.ID
	}
	out := *g
	out.Seeds, out.Nodes = nil, nil
	for _, n := range g.Seeds {
		if !quiet[n.ID] {
			out.Seeds = append(out.Seeds, n)
		}
	}
	for _, n := range g.Nodes {
		if !quiet[root(n)] {
			out.Nodes = append(out.Nodes, n)
		}
	}
	return &out
}
