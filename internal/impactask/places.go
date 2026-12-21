package impactask

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/impact"
)

// Places is every place a done turn's change reaches, one row per file
// (2026-12-11 owner: "문제가 생길 수 있으면 그건 전부 확인하는게 맞아" and
// "결과 보여주는 양식도 전체 확인 + 개선 작업이 들어가기는 해야할듯해"): the
// changed code, every file the walk reached, and every file the answer cites
// that the walk did not reach. Tests are not places (a place says whether a
// test reaches it). Read, not stored: an older turn gets it while its run is
// kept.
type Places struct {
	List []Place `json:"list"`
	// Folded counts the files the walk reached but folded away (common
	// tables, read-only neighbours, low scores — Graph.More) that no answer
	// sentence cites; the full result lists them.
	Folded int `json:"folded"`
	// Said are the files saying the question's words that List does not name
	// (Answer.Said): to look at, not found to be reached.
	Said []SaidFile `json:"said,omitempty"`
}

// Place is one file of the change's reach.
type Place struct {
	Source string `json:"source"`
	Path   string `json:"path"`
	// Symbol is the first reached symbol of the file and API the route a
	// request reached it over ("POST /a → /a/:id"): the screen names it by
	// them (a named screen, the feature of the API or the code).
	Symbol string `json:"symbol,omitempty"`
	API    string `json:"api,omitempty"`
	Layer  string `json:"layer"` // LayerUI | LayerServer | LayerData
	// Other: the walk reached nothing in the file's repository — only the
	// answer names it (another repository's value place, another feature).
	Other bool `json:"other,omitempty"`
	// Fix: changed code, or code an answer sentence names as a place to
	// change (「고칠 곳」); the rest is to check only.
	Fix bool `json:"fix,omitempty"`
	// Reached: the walk reached it (else only the answer cites it).
	Reached bool `json:"reached,omitempty"`
	// Areas are the answer areas whose sentences cite the file.
	Areas []string `json:"areas,omitempty"`
	// Refs counts the answer's evidence pieces that point at the file.
	Refs int `json:"refs"`
	// Problems are the answer sentences (Answer.Items index) of decide or
	// risk that cite the file.
	Problems []int `json:"problems,omitempty"`
	// Tested: "yes" a test reaches it, "no" it is code no test reaches, ""
	// not code (a style, a dictionary …).
	Tested string  `json:"tested,omitempty"`
	Owners []Owner `json:"owners"`
}

// maxPlaceOwners is the people named on one place.
const maxPlaceOwners = 2

// loadGraph reads a turn's run graph once per run (follow-ups answer on the
// same run); nil when the turn has no run or the run is gone.
func loadGraph(ctx context.Context, db *sql.DB, t *Turn, graphs map[string]*impact.Graph) (*impact.Graph, error) {
	if t.State != StateDone || t.RunID == "" {
		return nil, nil
	}
	if g, ok := graphs[t.RunID]; ok {
		return g, nil
	}
	var g *impact.Graph
	r, err := impact.Get(ctx, db, t.RunID)
	switch {
	case errors.Is(err, impact.ErrNotFound):
	case err != nil:
		return nil, err
	default:
		g = r.Graph
	}
	graphs[t.RunID] = g
	return g, nil
}

// turnPlaces sets the places of a done turn with a run (with or without an
// answer: a turn the model could not answer still lists its reach).
func turnPlaces(ctx context.Context, db *sql.DB, t *Turn, graphs map[string]*impact.Graph) error {
	g, err := loadGraph(ctx, db, t, graphs)
	if err != nil || g == nil || g.NoCodeChange != nil {
		return err
	}
	p, err := placesOf(ctx, db, *g, t.Answer)
	if err != nil {
		return err
	}
	t.Places = p
	return nil
}

type placeAcc struct {
	Place
	order    int
	sourceID string
	refs     map[int]bool
}

// placesOf lists the reach file by file: changed code first, then the files
// with problems (most first), the files the answer cites (most first), and
// the rest in the walk's order (nearest, highest score first).
func placesOf(ctx context.Context, db *sql.DB, g impact.Graph, a *Answer) (*Places, error) {
	f := newFlowGraph(g)
	walked := map[string]bool{}
	for _, ns := range [][]impact.Node{g.Seeds, g.Nodes, g.More} {
		for _, n := range ns {
			walked[n.Source] = true
		}
	}
	byKey := map[string]*placeAcc{}
	var keys []string
	add := func(source, sourceID, p string, n *impact.Node, reached bool) *placeAcc {
		if p == "" || filerole.Of(p) == filerole.Test || (n != nil && n.Test) {
			return nil
		}
		k := source + "\x00" + p
		pl := byKey[k]
		if pl == nil {
			pl = &placeAcc{Place: Place{Source: source, Path: p, Layer: f.layerOf(source, p), Other: !walked[source], Owners: []Owner{}},
				order: len(keys), sourceID: sourceID, refs: map[int]bool{}}
			byKey[k] = pl
			keys = append(keys, k)
		}
		if pl.sourceID == "" {
			pl.sourceID = sourceID
		}
		if reached {
			pl.Reached = true
		}
		if n != nil {
			if pl.Symbol == "" && n.Symbol != "" {
				pl.Symbol = n.Symbol
			}
			if pl.API == "" && n.Via != nil && n.Via.Kind == "http" {
				pl.API = n.Via.Detail
			}
		}
		return pl
	}
	for _, n := range g.Seeds {
		if pl := add(n.Source, n.SourceID, n.Path, &n, true); pl != nil {
			pl.Fix = true
		}
	}
	for _, n := range g.Nodes {
		add(n.Source, n.SourceID, n.Path, &n, true)
	}
	more := map[string]impact.Node{}
	for _, n := range g.More {
		if k := n.Source + "\x00" + n.Path; more[k].ID == "" {
			more[k] = n
		}
	}
	if a != nil {
		ref := map[int]Ref{}
		for _, r := range a.Evidence {
			ref[r.N] = r
		}
		for i, x := range a.Items {
			if x.Section == impact.SectionPeople {
				continue
			}
			area := strings.TrimSpace(x.Area)
			for _, n := range x.Refs {
				r, ok := ref[n]
				if !ok {
					continue
				}
				var node *impact.Node
				src, p := "", ""
				if nd, in := f.idx[r.Node]; in {
					node, src, p = &nd, nd.Source, nd.Path
				} else if s, fp, ok := f.splitLabel(r.Label); ok {
					src, p = s, fp
				}
				if src == "" {
					continue
				}
				sourceID := ""
				if node != nil {
					sourceID = node.SourceID
				}
				_, folded := more[src+"\x00"+p]
				pl := add(src, sourceID, p, node, folded)
				if pl == nil {
					continue
				}
				pl.refs[n] = true
				if area != "" && x.Section != impact.SectionSummary && !slices.Contains(pl.Areas, area) {
					pl.Areas = append(pl.Areas, area)
				}
				if x.Section == impact.SectionImpact {
					pl.Fix = true
				}
				if problem(x.Section) && !slices.Contains(pl.Problems, i) {
					pl.Problems = append(pl.Problems, i)
				}
			}
		}
	}
	folded := 0
	for k := range more {
		if byKey[k] == nil && filerole.Of(more[k].Path) != filerole.Test && !more[k].Test {
			folded++
		}
	}
	// a repository's id for the files only a label names (the owners' subject)
	sourceID := map[string]string{}
	for _, n := range f.idx {
		if n.SourceID != "" && sourceID[n.Source] == "" {
			sourceID[n.Source] = n.SourceID
		}
	}
	covered := testedFiles(g, f)
	var subjects []string
	for _, k := range keys {
		pl := byKey[k]
		pl.Refs = len(pl.refs)
		if pl.sourceID == "" {
			pl.sourceID = sourceID[pl.Source]
		}
		switch {
		case covered[k]:
			pl.Tested = "yes"
		case filerole.Of(pl.Path) == filerole.Code && !filerole.IsDictionary(pl.Path):
			pl.Tested = "no"
		}
		if pl.sourceID != "" {
			subjects = append(subjects, pl.sourceID+":"+pl.Path)
		}
	}
	sort.Strings(subjects)
	owners, err := impact.FileOwners(ctx, db, slices.Compact(subjects), maxPlaceOwners)
	if err != nil {
		return nil, err
	}
	list := make([]*placeAcc, 0, len(keys))
	for _, k := range keys {
		pl := byKey[k]
		for _, p := range owners[pl.sourceID+":"+pl.Path] {
			pl.Owners = append(pl.Owners, Owner{IdentityID: p.IdentityID, DisplayName: p.DisplayName})
		}
		list = append(list, pl)
	}
	sort.SliceStable(list, func(i, j int) bool {
		p, q := list[i], list[j]
		if p.Fix != q.Fix {
			return p.Fix
		}
		if len(p.Problems) != len(q.Problems) {
			return len(p.Problems) > len(q.Problems)
		}
		if p.Refs != q.Refs {
			return p.Refs > q.Refs
		}
		return p.order < q.order
	})
	out := &Places{List: make([]Place, 0, len(list)), Folded: folded}
	for _, pl := range list {
		out.List = append(out.List, pl.Place)
	}
	if a != nil {
		for _, x := range a.Said {
			if byKey[x.Source+"\x00"+x.Path] == nil {
				out.Said = append(out.Said, x)
			}
		}
	}
	return out, nil
}

// testedFiles are the files (source + "\x00" + path) a test file's chain
// leads back through — the way the run marks a seed tested (impact tests).
func testedFiles(g impact.Graph, f *flowGraph) map[string]bool {
	out := map[string]bool{}
	for _, tf := range g.Tests.Files {
		if !filerole.IsTestCode(tf.Path) {
			continue
		}
		seen := map[string]bool{}
		for cur := tf; cur.Via != nil && !seen[cur.Via.From]; {
			seen[cur.Via.From] = true
			next, ok := f.idx[cur.Via.From]
			if !ok {
				break
			}
			out[next.Source+"\x00"+next.Path] = true
			cur = next
		}
	}
	return out
}
