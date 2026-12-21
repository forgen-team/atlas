package flow

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
)

// Upstream limits.
const (
	upstreamHops    = 6  // calls climbed from a sender to its entry
	upstreamReached = 48 // functions climbed in all
	upstreamTables  = 2  // tables the climbed functions read whose writers are looked at
	upstreamWriters = 4  // writers of one such table climbed
)

// Upstream is where the requests of the route of key ("<source>:<METHOD>
// <path>") come from when only code of other repositories sends them, no
// screen (a job of another back end): the functions sending them and the callers above them up to their
// entries (a scheduled job, a queue's handler; where nobody calls a
// declared handler, the senders of its messages take the callers' place,
// as Makers climbs), then the tables those functions and the functions they
// call read — the rows a job picks up — with the reading function and the
// table, and the functions inserting into them, climbed the same way to
// their entries (what schedules the rows). None when a screen file or the
// route's own repository sends the request. Each file once, in that order,
// limit at most; the files skip rejects are left out.
func Upstream(ctx context.Context, db *sql.DB, key string, limit int, skip func(path string) bool) ([]Place, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	r := ix.findRoute(key)
	if r == nil || ix.files[r.fileID] == nil {
		return nil, nil
	}
	own := ix.files[r.fileID].sourceID
	var starts []int64
	for _, h := range ix.httpByRt[r.id] {
		f := ix.files[h.fromFile]
		if f == nil {
			continue
		}
		if ix.screens[h.fromFile] || f.sourceID == own {
			return nil, nil // a screen or the repository itself sends it: the chain's caller tells
		}
		if h.fromSym != 0 && ix.symbols[h.fromSym] != nil && !slices.Contains(starts, h.fromSym) {
			starts = append(starts, h.fromSym)
		}
	}
	if len(starts) == 0 {
		return nil, nil
	}
	up := ix.reverseCalls()
	type reached struct {
		sym int64
		via string
	}
	var order []reached
	seen := map[int64]bool{}
	climb := func(from []int64, via string) error {
		type hop struct {
			sym   int64
			depth int
		}
		var queue []hop
		for _, s := range from {
			if !seen[s] {
				seen[s] = true
				order = append(order, reached{s, via})
				queue = append(queue, hop{s, 0})
			}
		}
		for i := 0; i < len(queue) && len(order) < upstreamReached; i++ {
			c := queue[i]
			if c.depth >= upstreamHops {
				continue
			}
			next, err := ix.methodCallers(ctx, db, c.sym, up)
			if err != nil {
				return err
			}
			if len(next) == 0 {
				if next, err = ix.messageSenders(ctx, db, c.sym, up); err != nil {
					return err
				}
			}
			if len(next) > ruleFanIn {
				continue // shared plumbing: its callers are not this request's way in
			}
			for _, n := range next {
				if !seen[n] && ix.symbols[n] != nil {
					seen[n] = true
					order = append(order, reached{n, via})
					queue = append(queue, hop{n, c.depth + 1})
				}
			}
		}
		return nil
	}
	if err := climb(starts, ""); err != nil {
		return nil, err
	}
	// the tables the senders' side reads (itself or one call down) and
	// does not insert into: the rows it picks up
	type table struct {
		name   string
		file   int64
		reader int64
	}
	var tables []table
	inserts := map[string]bool{}
	var readers []int64
	for _, c := range order {
		readers = append(readers, c.sym)
		readers = append(readers, ix.calls[c.sym]...)
	}
	for _, sym := range readers {
		for _, d := range ix.dbBySym[sym] {
			if d.op == "insert" {
				inserts[tableKey(strconv.FormatInt(d.tableFile, 10), d.table)] = true
			}
		}
	}
	for _, sym := range readers {
		for _, d := range ix.dbBySym[sym] {
			k := tableKey(strconv.FormatInt(d.tableFile, 10), d.table)
			if d.op != "select" || inserts[k] || len(tables) >= upstreamTables || slices.ContainsFunc(tables, func(t table) bool { return t.name == d.table && t.file == d.tableFile }) {
				continue
			}
			tables = append(tables, table{d.table, d.tableFile, sym})
		}
	}
	senders := len(order)
	for _, t := range tables {
		var writers []int64
		for sym, edges := range ix.dbBySym {
			if seen[sym] {
				continue
			}
			for _, e := range edges {
				if e.op == "insert" && e.table == t.name && e.tableFile == t.file {
					writers = append(writers, sym)
					break
				}
			}
		}
		slices.Sort(writers)
		if err := climb(writers[:min(len(writers), upstreamWriters)], t.name); err != nil {
			return nil, err
		}
	}
	var out []Place
	files := map[int64]bool{}
	add := func(sym int64, via string) {
		s := ix.symbols[sym]
		if s == nil || len(out) >= limit {
			return
		}
		f := ix.files[s.fileID]
		if f == nil || files[f.id] || (skip != nil && skip(f.path)) {
			return
		}
		files[f.id] = true
		out = append(out, Place{Label: symLabel(s), Source: ix.sourceName(f.sourceID), Path: f.path, Line: s.line, Via: via})
	}
	for _, c := range order[:senders] {
		add(c.sym, c.via)
	}
	for _, t := range tables {
		add(t.reader, t.name)
		if f := ix.files[t.file]; f != nil && !files[f.id] && len(out) < limit && (skip == nil || !skip(f.path)) {
			files[f.id] = true
			out = append(out, Place{Label: t.name, Source: ix.sourceName(f.sourceID), Path: f.path, Via: "table"})
		}
	}
	for _, c := range order[senders:] {
		add(c.sym, c.via)
	}
	return out, nil
}
