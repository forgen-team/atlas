package flow

import (
	"context"
	"database/sql"
)

// EventSources are where the events a handler file receives come from: the
// functions publishing the detail types the deploy files run it on
// (events.go), then the callers above them up to their entries (a route's
// handler, a function nobody calls), breadth first and climbed as Makers
// climbs (by call or by method name; past ruleFanIn callers a function is
// shared plumbing). fileKey is "<source>:<path>". Each file once, the
// publishers first, limit at most; the files skip rejects are left out.
func EventSources(ctx context.Context, db *sql.DB, fileKey string, limit int, skip func(path string) bool) ([]Place, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	f := ix.findFile(fileKey)
	if f == nil {
		return nil, nil
	}
	ev, err := ix.eventHandoffs(ctx, db)
	if err != nil {
		return nil, err
	}
	senders := ev.eventSenders(ix, f.id)
	if len(senders) == 0 {
		return nil, nil
	}
	via := ""
	if ts := ev.receives[f.id]; len(ts) > 0 {
		via = ts[0]
	}
	up := ix.reverseCalls()
	type hop struct {
		sym   int64
		depth int
	}
	seen := map[int64]bool{}
	var queue []hop
	for _, s := range senders {
		seen[s] = true
		queue = append(queue, hop{s, 0})
	}
	for i := 0; i < len(queue) && len(queue) < upstreamReached; i++ {
		c := queue[i]
		if c.depth >= upstreamHops {
			continue
		}
		next, err := ix.methodCallers(ctx, db, c.sym, up)
		if err != nil {
			return nil, err
		}
		if len(next) > ruleFanIn {
			continue
		}
		for _, n := range next {
			if !seen[n] && ix.symbols[n] != nil {
				seen[n] = true
				queue = append(queue, hop{n, c.depth + 1})
			}
		}
	}
	var out []Place
	files := map[int64]bool{f.id: true}
	for _, c := range queue {
		s := ix.symbols[c.sym]
		if s == nil || len(out) >= limit {
			continue
		}
		sf := ix.files[s.fileID]
		if sf == nil || files[sf.id] || (skip != nil && skip(sf.path)) {
			continue
		}
		files[sf.id] = true
		out = append(out, Place{Label: symLabel(s), Source: ix.sourceName(sf.sourceID), Path: sf.path, Line: s.line, Via: via})
	}
	return out, nil
}
