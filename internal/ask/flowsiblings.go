package ask

import (
	"context"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/flow"
)

// maxSiblings bounds the other write APIs of the feature a question names
// that the pack quotes ("수금" is taking a payment, and also changing,
// refunding and deleting one).
const maxSiblings = 4

// siblingItems adds the handler of each other write API (POST, PUT, PATCH,
// DELETE) of the features holding the chain's API, and lists them on pf.
func (s searcher) siblingItems(ctx context.Context, items *[]Item, byPlace map[string]int, snaps map[string]string, features []flow.Feature, pf *PackFlow, matched []string) error {
	seen := map[string]bool{pf.Start: true}
	for _, f := range features {
		if !f.Named || !holdsRoute(f, pf.Start) {
			continue
		}
		for _, r := range f.Routes {
			if len(pf.Siblings) >= maxSiblings {
				return nil
			}
			method, _, _ := strings.Cut(r.Label, " ")
			if seen[r.Key] || method == "GET" {
				continue
			}
			seen[r.Key] = true
			sp, ok, err := flow.RouteSpan(ctx, s.db, r.Key)
			if err != nil {
				return err
			}
			sib := FlowStart{Start: r.Key, Label: r.Label}
			if ok && snaps[sp.Source] != "" {
				idx, err := s.siblingItem(ctx, items, byPlace, snaps[sp.Source], sp, matched)
				if err != nil {
					return err
				}
				if idx >= 0 {
					sib.Ref = "#" + strconv.Itoa(idx)
				}
			}
			pf.Siblings = append(pf.Siblings, sib)
		}
	}
	return nil
}

func holdsRoute(f flow.Feature, key string) bool {
	for _, r := range f.Routes {
		if r.Key == key {
			return true
		}
	}
	return false
}

// siblingItem quotes a route's registration lines as they are (not widened
// to the plugin function holding every route of the file).
func (s searcher) siblingItem(ctx context.Context, items *[]Item, byPlace map[string]int, snap string, sp flow.StepSpan, matched []string) (int, error) {
	place := snap + ":" + sp.Path + ":" + strconv.Itoa(sp.Start)
	if i, ok := byPlace[place]; ok {
		return i, nil
	}
	ev, ok, err := s.codeSpan(ctx, snap, sp.Path, sp.Start, sp.End, "")
	if err != nil || !ok {
		return -1, err
	}
	i := len(*items)
	*items = append(*items, Item{Source: SourceFlow, Score: flowScore - i, Matched: matched, Evidence: ev})
	byPlace[place] = i
	return i, nil
}
