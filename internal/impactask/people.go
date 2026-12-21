package impactask

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/impact"
)

// Owners is whom to talk to about a done turn's answer (2026-12-11 owner:
// "내가 이걸 바꾸면 누구누구랑 얘길 해봐야 하지?"): for each problem
// sentence (decide, risk) the owners of the code it cites, and everyone
// named there with the areas they are named for. Read, not stored: an older
// answer gets it too while its run is kept.
type Owners struct {
	// ByItem is parallel to Answer.Items: the owners of a decide or risk
	// sentence's cited code (empty for other sections, or no owner found).
	ByItem [][]Owner `json:"byItem"`
	// People are the owners named in ByItem, the most sentences first, with
	// the sentences' areas; the run's askPeople (no areas) when no sentence
	// has an owner.
	People []OwnerAreas `json:"people"`
}

// Owner is one person.
type Owner struct {
	IdentityID  string `json:"identityId"`
	DisplayName string `json:"displayName"`
}

// OwnerAreas is a person with the answer areas whose problems they own.
type OwnerAreas struct {
	Owner
	Areas []string `json:"areas"`
	Items int      `json:"items"` // problem sentences they are named for
}

// maxItemOwners is the people named on one problem line.
const maxItemOwners = 2

// problem: the sections listed as problems to check.
func problem(section string) bool {
	return section == impact.SectionDecide || section == impact.SectionRisk
}

// turnOwners sets the owners of a done turn with an answer and a run (the
// run's graph from graphs, as turnFlow caches it).
func turnOwners(ctx context.Context, db *sql.DB, t *Turn, graphs map[string]*impact.Graph) error {
	if t.State != StateDone || t.RunID == "" || t.Answer == nil || t.Answer.Status != impact.SummaryOK {
		return nil
	}
	g := graphs[t.RunID]
	if g == nil {
		return nil
	}
	o, err := ownersOf(ctx, db, *g, t.Answer)
	if err != nil {
		return err
	}
	t.Owners = o
	return nil
}

// ownersOf finds, per problem sentence, the owners of the files its evidence
// points to (a graph node, else the file of its label, the way the flow
// finds an area's code).
func ownersOf(ctx context.Context, db *sql.DB, g impact.Graph, a *Answer) (*Owners, error) {
	f := newFlowGraph(g)
	sourceID := map[string]string{} // repository name → source id
	for _, n := range f.idx {
		if n.SourceID != "" && sourceID[n.Source] == "" {
			sourceID[n.Source] = n.SourceID
		}
	}
	ref := map[int]Ref{}
	for _, r := range a.Evidence {
		ref[r.N] = r
	}
	out := &Owners{ByItem: make([][]Owner, len(a.Items)), People: []OwnerAreas{}}
	byID := map[string]*OwnerAreas{}
	var order []string
	for i, x := range a.Items {
		out.ByItem[i] = []Owner{}
		if !problem(x.Section) {
			continue
		}
		var subjects []string
		for _, n := range x.Refs {
			r, ok := ref[n]
			if !ok {
				continue
			}
			src, p := "", ""
			if node, in := f.idx[r.Node]; in {
				src, p = node.Source, node.Path
			} else if s, fp, ok := f.splitLabel(r.Label); ok {
				src, p = s, fp
			}
			id := sourceID[src]
			if id == "" || p == "" {
				continue
			}
			if k := id + ":" + p; !slices.Contains(subjects, k) {
				subjects = append(subjects, k)
			}
		}
		if len(subjects) == 0 {
			continue
		}
		sort.Strings(subjects)
		people, err := impact.OwnersOf(ctx, db, subjects, maxItemOwners)
		if err != nil {
			return nil, err
		}
		area := strings.TrimSpace(x.Area)
		for _, p := range people {
			o := Owner{IdentityID: p.IdentityID, DisplayName: p.DisplayName}
			out.ByItem[i] = append(out.ByItem[i], o)
			pa := byID[o.IdentityID]
			if pa == nil {
				pa = &OwnerAreas{Owner: o, Areas: []string{}}
				byID[o.IdentityID] = pa
				order = append(order, o.IdentityID)
			}
			pa.Items++
			if area != "" && !slices.Contains(pa.Areas, area) {
				pa.Areas = append(pa.Areas, area)
			}
		}
	}
	for _, id := range order {
		out.People = append(out.People, *byID[id])
	}
	sort.SliceStable(out.People, func(i, j int) bool { return out.People[i].Items > out.People[j].Items })
	if len(out.People) == 0 {
		for _, p := range g.AskPeople {
			out.People = append(out.People, OwnerAreas{Owner: Owner{IdentityID: p.IdentityID, DisplayName: p.DisplayName}, Areas: []string{}})
		}
	}
	return out, nil
}
