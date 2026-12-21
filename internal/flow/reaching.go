package flow

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strings"
)

// ReachingSeeds limits.
const (
	reachUpHops   = 4 // calls climbed from a function to the route handlers calling it
	reachDownHops = 2 // calls followed from a client function to the requests it sends
	// reachFanMax: a function reaching more APIs than this is shared code
	// (a phone number formatter): it tells no one feature
	reachFanMax = 4
)

// ReachingSeeds are the server APIs whose chains run through the code of
// keys ("<source>:<path>#<symbol path>" or "<source>:<path>", the nearest
// first): the APIs a client function sends to, itself or through the
// functions it calls (reachDownHops), and the APIs whose handler calls the
// function within reachUpHops calls on the route's own lines. Code reaching
// more than reachFanMax APIs is left out; the APIs reached from more of the
// keys, then from nearer ones, come first; at most limit. The start points of
// the code a question reads like, whose paths may say none of its words.
func ReachingSeeds(ctx context.Context, db *sql.DB, keys []string, limit int) ([]Seed, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	type hit struct {
		r     *route
		keys  int
		score float64
		first int
	}
	byRoute := map[int64]*hit{}
	for i, k := range keys {
		routes, err := ix.reachingRoutes(ctx, db, k)
		if err != nil {
			return nil, err
		}
		if len(routes) == 0 || len(routes) > reachFanMax {
			continue
		}
		for _, r := range routes {
			h := byRoute[r.id]
			if h == nil {
				h = &hit{r: r, first: i}
				byRoute[r.id] = h
			}
			h.keys++
			h.score += 1 / float64(i+1)
		}
	}
	list := make([]*hit, 0, len(byRoute))
	for _, h := range byRoute {
		list = append(list, h)
	}
	slices.SortFunc(list, func(a, b *hit) int {
		return cmp.Or(cmp.Compare(b.keys, a.keys), cmp.Compare(b.score, a.score), cmp.Compare(a.first, b.first), cmp.Compare(a.r.id, b.r.id))
	})
	var out []Seed
	for _, h := range list[:min(len(list), limit)] {
		r := h.r
		rf := ix.files[r.fileID]
		target := ix.fileKey(rf)
		if hs := ix.symbols[r.handler]; hs != nil && hs.fileID == r.fileID {
			target = ix.sourceName(rf.sourceID) + ":" + hs.path
		}
		out = append(out, Seed{Kind: SeedAPI, Target: target, FileID: r.fileID, Label: routeLabel(r), Via: ViaWord})
	}
	return out, nil
}

// reachingRoutes are the server routes the code of key reaches (see
// ReachingSeeds), each once, in the order found.
func (ix *index) reachingRoutes(ctx context.Context, db *sql.DB, key string) ([]*route, error) {
	starts := ix.keySymbols(key)
	if len(starts) == 0 {
		return nil, nil
	}
	var out []*route
	seen := map[int64]bool{}
	add := func(r *route) {
		if r != nil && r.server && !seen[r.id] && ix.files[r.fileID] != nil {
			seen[r.id] = true
			out = append(out, r)
		}
	}
	// down: the requests the function sends, or the functions it calls
	frontier := slices.Clone(starts)
	down := map[int64]bool{}
	for _, s := range frontier {
		down[s] = true
	}
	for hop := 0; hop <= reachDownHops && len(frontier) > 0; hop++ {
		var next []int64
		for _, s := range frontier {
			for _, h := range ix.httpBySym[s] {
				add(ix.routes[h.route])
			}
			for _, c := range ix.calls[s] {
				if !down[c] {
					down[c] = true
					next = append(next, c)
				}
			}
		}
		frontier = next
	}
	// up: the route handlers calling the function on their route's lines
	up := ix.reverseCalls()
	reach := map[int64]bool{}
	frontier = slices.Clone(starts)
	for _, s := range frontier {
		reach[s] = true
	}
	handlers := slices.Clone(starts)
	for hop := 0; hop < reachUpHops && len(frontier) > 0; hop++ {
		var next []int64
		for _, s := range frontier {
			callers, err := ix.methodCallers(ctx, db, s, up)
			if err != nil {
				return nil, err
			}
			for _, c := range callers {
				if !reach[c] {
					reach[c] = true
					next = append(next, c)
					handlers = append(handlers, c)
				}
			}
		}
		frontier = next
	}
	for _, h := range handlers {
		hs := ix.symbols[h]
		if hs == nil {
			continue
		}
		for _, id := range ix.fileRoutes[hs.fileID] {
			r := ix.routes[id]
			if r == nil || r.handler != h || seen[r.id] {
				continue
			}
			calls, whole, err := ix.routeCalls(ctx, db, r)
			if err != nil {
				return nil, err
			}
			// a handler standing for a whole router reaches the code only
			// through the calls made on its route's own lines: one with no
			// span counts only when it is the file's one route
			ok := whole && len(ix.fileRoutes[r.fileID]) == 1
			for _, c := range calls {
				ok = ok || reach[c.sym] && !slices.Contains(starts, h)
			}
			if ok {
				add(r)
			}
		}
	}
	return out, nil
}

// keySymbols are the symbols key names: the symbol of "<source>:<path>#<symbol
// path>", or every symbol of the file of "<source>:<path>".
func (ix *index) keySymbols(key string) []int64 {
	fileKey, sym, named := strings.Cut(key, "#")
	f := ix.findFile(fileKey)
	if f == nil {
		return nil
	}
	if named {
		for _, id := range ix.fileSyms[f.id] {
			if s := ix.symbols[id]; s != nil && strings.HasSuffix(s.path, "#"+sym) {
				return []int64{id}
			}
		}
	}
	return slices.Clone(ix.fileSyms[f.id])
}
