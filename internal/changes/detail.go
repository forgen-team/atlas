package changes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/impact"
)

// Symbol is a changed function, handler or other symbol of a changed feature
// (a change outside every symbol: its file), with its changed lines.
type Symbol struct {
	Name    string `json:"name"` // the symbol's own name, or the file name
	Kind    string `json:"kind,omitempty"`
	File    string `json:"file"` // "<repo>:<path>"
	Line    int    `json:"line,omitempty"`
	EndLine int    `json:"endLine,omitempty"`
	New     bool   `json:"new,omitempty"` // not in the snapshot before
	Lines   []Line `json:"lines"`         // at most ShownLines
	More    int    `json:"more,omitempty"`
}

// Reach is a place outside the change that uses a changed symbol: what it
// is, where, and how it gets there.
type Reach struct {
	File    string `json:"file"` // "<repo>:<path>"
	Line    int    `json:"line,omitempty"`
	Symbol  string `json:"symbol,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Via     string `json:"via"` // import, call_resolved, call_name_only, http, db, db_shared, submodule
	Detail  string `json:"detail,omitempty"`
	From    string `json:"from"`              // the changed symbol it goes back to
	Through string `json:"through,omitempty"` // the place it reaches it over, when not directly
	Depth   int    `json:"depth"`
}

const (
	// ShownSymbols is how many changed symbols a feature lists.
	ShownSymbols = 5
	// ShownLines is how many changed lines a symbol shows.
	ShownLines = 12
	// ShownReaches is how many places using the change a feature lists.
	ShownReaches = 8
	// reachDepth: places further than this from the change are left to the impact result.
	reachDepth = 2
	// shownFiles: the files kept on an added or removed feature.
	shownFiles = 3
)

// detail fills, for the row's features: an added one's files, a removed
// one's files, and a changed one's symbols (with their lines before and
// now) and the places that use them. A row without its impact run or
// snapshots keeps what it has.
func detail(ctx context.Context, db *sql.DB, c *Change) error {
	return detailOf(ctx, db, c, false)
}

// detailOf is detail; latest: the breaking changes are judged against the
// other repositories' newest snapshots (newUsageLatest), not those of the
// row's time.
func detailOf(ctx context.Context, db *sql.DB, c *Change, latest bool) error {
	if c.Kind != "change" {
		return nil
	}
	// copies: the row's diff may be shared (completed)
	d := &c.Features
	d.Added, d.Removed, d.Changed = slices.Clone(d.Added), slices.Clone(d.Removed), slices.Clone(d.Changed)
	t := newTexts(db)
	prev, err := judge(ctx, db, t, c, latest)
	if err != nil {
		return err
	}
	is := byID(c.features)
	for i, f := range c.Features.Added {
		x := &c.Features.Added[i]
		x.Files = firstFiles(is[f.ID])
		if x.Parts, x.MoreParts, err = t.parts(ctx, c.snapshotID, c.Repo, is[f.ID]); err != nil {
			return err
		}
	}
	before, err := featuresAt(ctx, db, c.SourceID, c.PrevCommit)
	if err != nil {
		return err
	}
	was := byID(before)
	for i, f := range c.Features.Removed {
		x := &c.Features.Removed[i]
		x.Files = firstFiles(was[f.ID])
		if x.Parts, x.MoreParts, err = t.parts(ctx, prev, c.Repo, was[f.ID]); err != nil {
			return err
		}
		x.Users, x.MoreUsers = usersOfRemoved(was[f.ID], c.Features.Breaking)
	}
	touched, err := touchedOfRun(ctx, db, c.Repo, c.ImpactRunID)
	if err != nil {
		return err
	}
	c.Files = len(touched)
	if c.ImpactRunID == "" || len(c.Features.Changed) == 0 {
		return nil
	}
	g, err := runGraph(ctx, db, c.ImpactRunID)
	if err != nil || g == nil {
		return err
	}
	for i := range c.Features.Changed {
		if err := t.fill(ctx, c.Repo, prev, g, &c.Features.Changed[i]); err != nil {
			return err
		}
	}
	return nil
}

// judge gives a copy of the row's breaking changes their users, still ones
// and code (Checked: both snapshots were there), and returns the row's
// snapshot before ("" when it is gone).
func judge(ctx context.Context, db *sql.DB, t *texts, c *Change, latest bool) (string, error) {
	c.Features.Breaking = slices.Clone(c.Features.Breaking)
	prev, err := snapshotAt(ctx, db, c.SourceID, c.PrevCommit)
	if err != nil || prev == "" || c.snapshotID == "" || len(c.Features.Breaking) == 0 {
		return prev, err
	}
	u, err := newUsageOf(ctx, db, t, c.SourceID, c.Repo, prev, c.snapshotID, latest)
	if err != nil {
		return prev, err
	}
	return prev, u.fill(ctx, c.Features.Breaking)
}

func byID(list []Feature) map[string][]string {
	out := map[string][]string{}
	for _, f := range list {
		out[f.ID] = f.Files
	}
	return out
}

func firstFiles(files []string) []string {
	if len(files) > shownFiles {
		return files[:shownFiles]
	}
	return files
}

// runGraph is the seeds, reached nodes and diff of an impact run (nil if it is gone or failed).
func runGraph(ctx context.Context, db *sql.DB, runID string) (*impact.Graph, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT graph_json FROM impact_runs WHERE id = ? AND state = 'done'`, runID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("impact run: %w", err)
	}
	var g struct {
		Seeds []impact.Node `json:"seeds"`
		Nodes []impact.Node `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(raw), &g); err != nil {
		return nil, fmt.Errorf("impact run %s: %w", runID, err)
	}
	return &impact.Graph{Seeds: g.Seeds, Nodes: g.Nodes}, nil
}

// texts reads file contents of snapshots, each once.
type texts struct {
	db    *sql.DB
	files map[string][]string
	masks map[string][]bool
}

func newTexts(db *sql.DB) *texts {
	return &texts{db: db, files: map[string][]string{}, masks: map[string][]bool{}}
}

func (t *texts) lines(ctx context.Context, snapshotID, path string) ([]string, bool, error) {
	k := snapshotID + "\x00" + path
	if l, ok := t.files[k]; ok {
		return l, l != nil, nil
	}
	var content string
	err := t.db.QueryRowContext(ctx, `SELECT b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.snapshot_id = ? AND f.path = ?`, snapshotID, path).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		t.files[k] = nil
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("file %s: %w", path, err)
	}
	l := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	t.files[k] = l
	return l, true, nil
}

// span is lines from–to (1-based, inclusive) of l, cut to what l has.
func span(l []string, from, to int) []string {
	from, to = max(from, 1), min(to, len(l))
	if from > to {
		return nil
	}
	return l[from-1 : to]
}

func shortName(symbolPath string) string {
	_, name, ok := strings.Cut(symbolPath, "#")
	if !ok {
		return ""
	}
	return name
}

func fileOf(path string) string { return path[strings.LastIndex(path, "/")+1:] }

// fill gives a changed feature its changed symbols and the places using
// them: seeds that changed only comments, or only inside other changed
// seeds, are neither.
func (t *texts) fill(ctx context.Context, repo, prev string, g *impact.Graph, f *Feature) error {
	in := map[string]bool{}
	for _, k := range f.Files {
		in[k] = true
	}
	key := func(n impact.Node) string { return n.Source + ":" + n.Path }
	var seeds []impact.Node
	for _, n := range g.Seeds {
		if n.Source == repo && in[key(n)] && !n.Test {
			seeds = append(seeds, n)
		}
	}
	sort.SliceStable(seeds, func(i, j int) bool {
		if seeds[i].Path != seeds[j].Path {
			return seeds[i].Path < seeds[j].Path
		}
		return seeds[i].Line < seeds[j].Line
	})
	kept, err := t.changes(ctx, prev, seeds)
	if err != nil {
		return err
	}
	seeds = seeds[:0]
	for i, c := range kept {
		seeds = append(seeds, c.n)
		if i >= ShownSymbols {
			f.MoreSymbols++
			continue
		}
		s := c.s
		s.Lines = c.lines
		if len(s.Lines) > ShownLines {
			s.More = len(s.Lines) - ShownLines
			s.Lines = s.Lines[:ShownLines]
		}
		if s.Lines == nil {
			s.Lines = []Line{}
		}
		f.Symbols = append(f.Symbols, s)
	}
	f.Reaches, f.MoreReaches = reaches(g, seeds, in)
	return nil
}

// change is a changed seed with its lines before and now: the same symbol
// (by its path) in the snapshot before, or the whole file for a change
// outside every symbol.
func (t *texts) change(ctx context.Context, prev string, n impact.Node) (change, error) {
	s := Symbol{Name: shortName(n.Symbol), Kind: n.SymbolKind, File: n.Source + ":" + n.Path, Line: n.Line, EndLine: n.EndLine}
	if s.Name == "" {
		s.Name = fileOf(n.Path)
	}
	c := change{n: n, s: s}
	now, ok, err := t.lines(ctx, n.SnapshotID, n.Path)
	if err != nil || !ok {
		return c, err
	}
	c.newFrom, c.newTo = 1, len(now)
	if n.Symbol != "" && n.Line > 0 {
		c.newFrom, c.newTo = n.Line, max(n.EndLine, n.Line)
	}
	var old []string
	if prev != "" {
		then, ok, err := t.lines(ctx, prev, n.Path)
		if err != nil {
			return c, err
		}
		switch {
		case !ok:
			c.s.New = true
		case n.Symbol == "":
			old, c.oldFrom, c.oldTo = then, 1, len(then)
		default:
			var from, to int
			err := t.db.QueryRowContext(ctx, `SELECT COALESCE(y.start_line, 0), COALESCE(y.end_line, 0) FROM symbols y
				JOIN files f ON f.id = y.file_id WHERE f.snapshot_id = ? AND f.path = ? AND y.symbol_path = ?
				ORDER BY y.start_line LIMIT 1`, prev, n.Path, n.Symbol).Scan(&from, &to)
			if errors.Is(err, sql.ErrNoRows) {
				c.s.New = true
				break
			}
			if err != nil {
				return c, fmt.Errorf("symbol before: %w", err)
			}
			old, c.oldFrom, c.oldTo = span(then, from, max(to, from)), from, max(to, from)
		}
	}
	c.lines = lineDiff(old, span(now, c.newFrom, c.newTo), max(c.oldFrom, 1), c.newFrom)
	c.known = true
	return c, nil
}

// reaches are the reached places (up to reachDepth) whose path goes back to
// one of the seeds, outside the changed files: nearest and surest first.
func reaches(g *impact.Graph, seeds []impact.Node, changed map[string]bool) ([]Reach, int) {
	byID := map[string]impact.Node{}
	for _, n := range g.Seeds {
		byID[n.ID] = n
	}
	for _, n := range g.Nodes {
		byID[n.ID] = n
	}
	mine := map[string]bool{}
	for _, n := range seeds {
		mine[n.ID] = true
	}
	name := func(n impact.Node) string {
		if s := shortName(n.Symbol); s != "" {
			return s
		}
		return fileOf(n.Path)
	}
	var out []Reach
	seen := map[string]bool{}
	for _, n := range g.Nodes {
		if n.Via == nil || n.Depth < 1 || n.Depth > reachDepth || n.Test || changed[n.Source+":"+n.Path] {
			continue
		}
		// back along the path to the seed it starts from
		from, ok := byID[n.Via.From]
		root := from
		for step := 0; ok && root.Via != nil && step < reachDepth*2; step++ {
			root, ok = byID[root.Via.From]
		}
		if !ok || !mine[root.ID] {
			continue
		}
		k := n.Source + ":" + n.Path + "#" + n.Symbol
		if seen[k] {
			continue
		}
		seen[k] = true
		r := Reach{File: n.Source + ":" + n.Path, Line: n.Line, Symbol: shortName(n.Symbol), Kind: n.SymbolKind,
			Via: n.Via.Kind, Detail: n.Via.Detail, From: name(root), Depth: n.Depth}
		if n.Via.Line > 0 {
			r.Line = n.Via.Line
		}
		if from.ID != root.ID {
			r.Through = name(from)
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Depth < out[j].Depth })
	if len(out) > ShownReaches {
		return out[:ShownReaches], len(out) - ShownReaches
	}
	return out, 0
}
