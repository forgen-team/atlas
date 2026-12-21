package impact

import (
	"context"
	"database/sql"
	"path"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/filerole"
)

// unseenItemLimit bounds the unseen items kept in a result (counts are complete).
const unseenItemLimit = 100

// Analyze builds the deterministic impact graph of in (no LLM, no writes).
func Analyze(ctx context.Context, db *sql.DB, in Input) (Graph, error) {
	g := Graph{Notes: []string{}}
	w, err := newWalker(ctx, db)
	if err != nil {
		return g, err
	}
	w.lookup = in.Couplings
	if err := seed(ctx, db, w, in, &g); err != nil {
		return g, err
	}
	if len(w.order) == 0 {
		if g.NoCodeChange = noCodeChange(g.Diff); g.NoCodeChange == nil {
			g.NoCodeChange = unreadChange(g.Diff) // code changed, but none of it is in the map
		}
		if g.NoCodeChange != nil {
			return emptyResult(g), nil
		}
		return g, badInput("srv.impact.bad.not_found")
	}
	depth := in.Depth
	if depth <= 0 {
		depth = DefaultDepth
	}
	if err := w.altPaths(); err != nil {
		return g, err
	}
	if err := w.columnUsers(); err != nil {
		return g, err
	}
	if err := w.sharedTables(); err != nil {
		return g, err
	}
	if err := w.walk(min(depth, MaxDepth)); err != nil {
		return g, err
	}
	if err := w.serviceCallers(min(depth, MaxDepth)); err != nil {
		return g, err
	}
	if err := w.fold(min(depth, MaxDepth)); err != nil {
		return g, err
	}
	if err := w.hints(in.HintSymbolIDs, min(depth, MaxDepth)); err != nil {
		return g, err
	}
	g.Seeds, g.Nodes, g.More = w.result()
	g.Nodes, g.More = stemKin(g.Seeds, g.Nodes, g.More)
	pages, err := w.clientPages(g.Nodes)
	if err != nil {
		return g, err
	}
	for _, n := range pages {
		w.nodes[n.ID] = &n
		w.order = append(w.order, n.ID)
	}
	g.Nodes = append(g.Nodes, pages...)
	g.Truncated = w.trunc
	if g.Uses, err = w.uses(); err != nil {
		return g, err
	}
	if g.Related, err = w.related(g.Uses); err != nil {
		return g, err
	}
	g.Truncated = w.trunc
	if g.Parts, err = w.screenParts(g.Nodes); err != nil {
		return g, err
	}
	if g.SharedUses, err = w.sharedUses(g.Nodes, g.Uses); err != nil {
		return g, err
	}
	if g.Forks, err = w.forks(g.Uses); err != nil {
		return g, err
	}
	if g.Coupled, err = w.coupled(); err != nil {
		return g, err
	}
	if g.Policies, err = w.policies(); err != nil {
		return g, err
	}
	viaHTTP, err := w.httpTests(g.Seeds, g.Nodes)
	if err != nil {
		return g, err
	}
	g.Tests = tests(g.Seeds, g.Nodes, viaHTTP)
	g.NoiseIncluded = in.IncludeNoise
	if !in.IncludeNoise {
		if err := hideNoise(ctx, db, &g); err != nil {
			return g, err
		}
	}
	if g.AskPeople, err = askPeople(ctx, db, g); err != nil {
		return g, err
	}
	if g.ChangePeople, err = changePeople(ctx, db, g); err != nil {
		return g, err
	}
	if g.AreaPeople, err = areaPeople(ctx, db, g); err != nil {
		return g, err
	}
	if g.DeclaredOwners, err = declaredOwners(ctx, db, g.Seeds); err != nil {
		return g, err
	}
	if g.Unseen, err = w.unseenOnPath(unseenItemLimit); err != nil {
		return g, err
	}
	if g.churn, err = w.churnOf(g); err != nil {
		return g, err
	}
	g.Ranked = Rank(g)
	if len(g.Ranked) > RankedKept {
		g.Ranked = g.Ranked[:RankedKept]
	}
	g.Stats = stats(g)
	return g, nil
}

// assetExts are files that are not code even though no other role claims
// them (images, fonts, media, documents).
var assetExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".webp": true, ".avif": true,
	".ico": true, ".bmp": true, ".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".eot": true, ".mp4": true, ".webm": true,
	".mov": true, ".mp3": true, ".wav": true, ".pdf": true}

// dataExts are data files a change carries (tables, exports, payloads):
// read by code, never code that atlas could follow.
var dataExts = map[string]bool{".json": true, ".jsonl": true, ".ndjson": true, ".csv": true, ".tsv": true,
	".xml": true, ".xlsx": true, ".xls": true, ".parquet": true}

// diffRole is the role of a changed file on the impact screens: the file
// role, with media files as "asset", data files as "data" and submodule
// pointers as "submodule" in place of code.
func diffRole(f DiffFile) string {
	if f.Submodule {
		return "submodule"
	}
	role := filerole.Of(f.Path)
	if role != filerole.Code {
		return role
	}
	switch ext := strings.ToLower(path.Ext(f.Path)); {
	case assetExts[ext]:
		return "asset"
	case dataExts[ext]:
		return "data"
	}
	return role
}

// noCodeChange is the file count of a diff none of whose files is code (nil
// when one is, or for an input that is not a diff).
func noCodeChange(d *DiffInfo) *NoCodeChange {
	if d == nil {
		return nil
	}
	nc := &NoCodeChange{Files: len(d.Files), Roles: map[string]int{}}
	for _, f := range d.Files {
		role := diffRole(f)
		if role == filerole.Code {
			return nil
		}
		nc.Roles[role]++
	}
	return nc
}

// unreadChange is the file count of a diff whose code files are all outside
// the code that was read (nil for an input that is not a diff).
func unreadChange(d *DiffInfo) *NoCodeChange {
	if d == nil || len(d.Files) == 0 {
		return nil
	}
	nc := &NoCodeChange{Files: len(d.Files), Roles: map[string]int{}}
	for _, f := range d.Files {
		role := diffRole(f)
		if role == filerole.Code {
			nc.Unread++
		}
		nc.Roles[role]++
	}
	return nc
}

// emptyResult is a finished graph with nothing reached (every list empty,
// never null, as the screen reads them).
func emptyResult(g Graph) Graph {
	g.Seeds, g.Nodes, g.More, g.Uses, g.Related = []Node{}, []Node{}, []Node{}, []Node{}, []Node{}
	g.Coupled, g.Ranked, g.Policies = []Coupled{}, []Ranked{}, []Policy{}
	g.Tests = Tests{Files: []Node{}, Untested: []string{}}
	g.AskPeople, g.ChangePeople, g.AreaPeople = []AskPerson{}, []AskPerson{}, []AreaPeople{}
	g.Unseen = Unseen{Counts: map[string]int{}, Items: []UnseenItem{}, Always: unseenAlwaysText()}
	g.Stats = stats(g)
	return g
}

func seed(ctx context.Context, db *sql.DB, w *walker, in Input, g *Graph) error {
	switch in.Kind {
	case KindSymbols:
		notes, err := w.seedSymbols(in)
		g.Notes = append(g.Notes, notes...)
		return err
	case KindDiff, KindPR:
		return seedFromGit(ctx, db, w, in, g)
	}
	return badInput("srv.impact.bad.kind", in.Kind)
}

func seedFromGit(ctx context.Context, db *sql.DB, w *walker, in Input, g *Graph) error {
	var pr *PRInfo
	base, head := in.Base, in.Head
	src, err := findSourceOrPR(ctx, db, in, &pr, &base, &head)
	if err != nil {
		return err
	}
	if base == "" {
		if base = git.DefaultBranch(ctx, src.Path); base == "" {
			return badInput("srv.impact.bad.no_default_base", src.Name)
		}
	}
	d, err := gitDiff(ctx, src, base, head)
	if err != nil {
		return err
	}
	d.PR = pr
	g.Diff = d
	notes, err := w.seedDiff(src, d)
	g.Notes = append(g.Notes, notes...)
	return err
}

func findSourceOrPR(ctx context.Context, db *sql.DB, in Input, pr **PRInfo, base, head *string) (src git.Source, err error) {
	if in.Kind == KindPR {
		s, p, b, h, err := resolvePR(ctx, db, in)
		*pr, *base, *head = p, b, h
		return s, err
	}
	if in.Source == "" {
		return src, badInput("srv.impact.bad.diff_source")
	}
	return findSource(ctx, db, in.Source)
}

// stats counts the graph for lists and the summary line.
func stats(g Graph) GraphStats {
	s := GraphStats{Seeds: len(g.Seeds), Nodes: len(g.Nodes), Folded: len(g.More), ByDepth: map[int]int{}, ByCertainty: map[string]int{}, Components: []string{}}
	files, sources, comps := map[int64]bool{}, map[string]bool{}, map[string]bool{}
	for _, n := range append(append([]Node{}, g.Seeds...), g.Nodes...) {
		files[n.FileID], sources[n.SourceID] = true, true
		if n.Component != "" {
			comps[n.Source+" · "+n.Component] = true
		}
		if n.Via == nil {
			continue
		}
		s.ByDepth[n.Depth]++
		s.ByCertainty[n.Via.Certainty]++
		if n.Via.Cross {
			s.CrossSources++
		}
	}
	s.Files, s.Sources = len(files), len(sources)
	for c := range comps {
		s.Components = append(s.Components, c)
	}
	sort.Strings(s.Components)
	return s
}
