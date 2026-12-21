package flow

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/terms"
)

// RouteCallers are the client files whose http calls reach the route of key
// ("<source>:<METHOD> <path>"), as a trace lists them above its start (Sub
// "path:line"). None when the route is unknown.
func RouteCallers(ctx context.Context, db *sql.DB, key string) ([]Step, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	r := ix.findRoute(key)
	if r == nil {
		return nil, nil
	}
	t := &tracer{ctx: ctx, db: db, ix: ix, expanded: map[string]bool{}, useful: map[string]bool{}}
	out, _ := t.callers(r)
	return out, nil
}

// CalledSeeds are the server APIs the files of keys ("<source>:<path>")
// send requests to (a tracker script's POST /api/send), in the order of keys
// then of the calls: the API a question describes from its client side,
// whose path may say none of its words.
func CalledSeeds(ctx context.Context, db *sql.DB, keys []string) ([]Seed, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	var out []Seed
	seen := map[int64]bool{}
	for _, k := range keys {
		f := ix.findFile(k)
		if f == nil {
			continue
		}
		for _, h := range ix.httpByFile[f.id] {
			r := ix.routes[h.route]
			if r == nil || !r.server || seen[r.id] || ix.files[r.fileID] == nil {
				continue
			}
			seen[r.id] = true
			rf := ix.files[r.fileID]
			target := ix.fileKey(rf)
			if hs := ix.symbols[r.handler]; hs != nil && hs.fileID == r.fileID {
				target = ix.sourceName(rf.sourceID) + ":" + hs.path
			}
			out = append(out, Seed{Kind: SeedAPI, Target: target, FileID: r.fileID, Label: routeLabel(r), Via: ViaWord})
		}
	}
	return out, nil
}

// ActNamedSeeds are the server APIs sent to by the functions whose names say
// both an act and a thing ("deleteUserAccount": delete, account): the API a
// question about doing that to the thing starts from, whose path may name
// the thing otherwise (DELETE /users/:id). acts and things are lowercase
// code words; a name word matches a thing in its plural too.
func ActNamedSeeds(ctx context.Context, db *sql.DB, acts, things []string) ([]Seed, error) {
	if len(acts) == 0 || len(things) == 0 {
		return nil, nil
	}
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	var out []Seed
	seen := map[int64]bool{}
	for _, sid := range sortedIDs(ix.httpBySym) {
		s := ix.symbols[sid]
		if s == nil {
			continue
		}
		var words []string
		for _, w := range terms.SplitIdent(s.name) {
			words = append(words, strings.ToLower(w))
		}
		act, thing := false, false
		for _, w := range words {
			act = act || slices.Contains(acts, w)
			thing = thing || slices.Contains(things, w) || slices.Contains(things, strings.TrimSuffix(w, "s"))
		}
		if !act || !thing {
			continue
		}
		for _, h := range ix.httpBySym[sid] {
			r := ix.routes[h.route]
			if r == nil || !r.server || seen[r.id] || ix.files[r.fileID] == nil {
				continue
			}
			seen[r.id] = true
			rf := ix.files[r.fileID]
			target := ix.fileKey(rf)
			if hs := ix.symbols[r.handler]; hs != nil && hs.fileID == r.fileID {
				target = ix.sourceName(rf.sourceID) + ":" + hs.path
			}
			out = append(out, Seed{Kind: SeedAPI, Target: target, FileID: r.fileID, Label: routeLabel(r), Via: ViaWord, ActNamed: true})
		}
	}
	return out, nil
}
