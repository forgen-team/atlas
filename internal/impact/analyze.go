package impact

import (
	"context"
	"database/sql"
	"sort"

	"github.com/forgen-team/atlas/internal/connector/git"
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
		return g, badInput("srv.impact.bad.not_found")
	}
	depth := in.Depth
	if depth <= 0 {
		depth = DefaultDepth
	}
	if err := w.sharedTables(); err != nil {
		return g, err
	}
	if err := w.walk(min(depth, MaxDepth)); err != nil {
		return g, err
	}
	if err := w.fold(min(depth, MaxDepth)); err != nil {
		return g, err
	}
	g.Seeds, g.Nodes, g.More = w.result()
	g.Truncated = w.trunc
	if g.Uses, err = w.uses(); err != nil {
		return g, err
	}
	if g.Related, err = w.related(g.Uses); err != nil {
		return g, err
	}
	g.Truncated = w.trunc
	if g.Coupled, err = w.coupled(); err != nil {
		return g, err
	}
	if g.Policies, err = w.policies(); err != nil {
		return g, err
	}
	g.Tests = tests(g.Seeds, g.Nodes)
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
