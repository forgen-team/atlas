package flow

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
)

// updaterHops is how many calls are climbed from a function updating the
// chain's rows to the declared handler it runs under.
const updaterHops = 3

// Updaters are what changes the chain's rows after they are made without a
// request: the handlers a deploy file declares (a delivery result callback,
// a dead-letter reprocessor, a scheduler) whose calls reach a function
// updating a table the main function inserts into. One place per handler
// file, with the files its calls pass through down to the update: the ones
// updating more of those tables first, then the ones reaching more updating
// functions (the rows' status callback), then the fewest calls away. The
// chain's own files and the files of known ("<source>:<path>") are left
// out, limit at most.
func Updaters(ctx context.Context, db *sql.DB, tr Trace, limit int, known map[string]bool) ([]Place, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	main, onChain := chainMain(tr)
	if main == 0 || ix.symbols[main] == nil {
		return nil, nil
	}
	handlers, err := ix.declaredHandlers(ctx, db)
	if err != nil {
		return nil, err
	}
	chainFiles := map[int64]bool{}
	for sym := range onChain {
		if s := ix.symbols[sym]; s != nil {
			chainFiles[s.fileID] = true
		}
	}
	var tables []string
	for _, d := range ix.dbBySym[main] {
		if k := tableKey(strconv.FormatInt(d.tableFile, 10), d.table); d.op == "insert" && !slices.Contains(tables, k) {
			tables = append(tables, k)
		}
	}
	type cand struct {
		place   Place
		tables  map[string]bool
		writers int // update functions its calls reach
		hops    int
	}
	byFile := map[int64]*cand{}
	var order []int64
	up := ix.reverseCalls()
	for _, t := range tables {
		var writers []int64
		for sym, edges := range ix.dbBySym {
			if onChain[sym] {
				continue
			}
			for _, e := range edges {
				if e.op == "update" && tableKey(strconv.FormatInt(e.tableFile, 10), e.table) == t {
					writers = append(writers, sym)
					break
				}
			}
		}
		slices.Sort(writers)
		_, name, _ := strings.Cut(t, "\x00")
		for _, w := range writers {
			entry, path, err := ix.handlerAbove(ctx, db, w, handlers, up)
			if err != nil {
				return nil, err
			}
			if entry == 0 {
				continue
			}
			es := ix.symbols[entry]
			f := ix.files[es.fileID]
			if chainFiles[es.fileID] || known[ix.sourceName(f.sourceID)+":"+f.path] {
				continue
			}
			if c := byFile[es.fileID]; c != nil {
				c.tables[t] = true
				c.writers++
				c.hops = min(c.hops, len(path))
				continue
			}
			pl := Place{Label: symLabel(es), Source: ix.sourceName(f.sourceID), Path: f.path, Line: es.line, Via: name}
			for _, id := range path {
				s := ix.symbols[id]
				if s.fileID != es.fileID && !slices.ContainsFunc(pl.Through, func(h Hop) bool { return h.Path == ix.files[s.fileID].path }) {
					pl.Through = append(pl.Through, Hop{Path: ix.files[s.fileID].path, Label: symLabel(s), Line: s.line})
				}
			}
			byFile[es.fileID] = &cand{place: pl, tables: map[string]bool{t: true}, writers: 1, hops: len(path)}
			order = append(order, es.fileID)
		}
	}
	slices.SortStableFunc(order, func(a, b int64) int {
		ca, cb := byFile[a], byFile[b]
		switch {
		case len(ca.tables) != len(cb.tables):
			return len(cb.tables) - len(ca.tables)
		case ca.writers != cb.writers:
			return cb.writers - ca.writers
		}
		return ca.hops - cb.hops
	})
	var out []Place
	for _, id := range order[:min(len(order), limit)] {
		out = append(out, byFile[id].place)
	}
	return out, nil
}

// handlerAbove is the first function of a declared handler file found
// climbing the calls above sym (sym itself first, breadth first; a method
// also by the calls on its class), with the
// functions from it down to sym. 0 when none is within updaterHops.
func (ix *index) handlerAbove(ctx context.Context, db *sql.DB, sym int64, handlers map[int64]bool, up map[int64][]int64) (int64, []int64, error) {
	type node struct {
		sym   int64
		below int
		depth int
	}
	nodes := []node{{sym, -1, 0}}
	seen := map[int64]bool{sym: true}
	for i := 0; i < len(nodes); i++ {
		n := nodes[i]
		if s := ix.symbols[n.sym]; s != nil && handlers[s.fileID] {
			var path []int64
			for j := n.below; j >= 0; j = nodes[j].below {
				path = append(path, nodes[j].sym)
			}
			return n.sym, path, nil
		}
		if n.depth >= updaterHops {
			continue
		}
		callers, err := ix.methodCallers(ctx, db, n.sym, up)
		if err != nil {
			return 0, nil, err
		}
		for _, u := range callers {
			if !seen[u] {
				seen[u] = true
				nodes = append(nodes, node{u, i, n.depth + 1})
			}
		}
	}
	return 0, nil, nil
}

// SymbolWrites are the tables the function holding a line of a file (key
// "<source>:<path>") writes (inserts, updates, deletes) itself or through
// the functions of its repository it calls (writeHops down, breadth first),
// each by the file declaring it: where code calling another repository
// records the outcome. In order of the writes, limit at most.
func SymbolWrites(ctx context.Context, db *sql.DB, key string, line, limit int) ([]Place, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	f := ix.findFile(key)
	if f == nil {
		return nil, nil
	}
	var at int64
	for _, id := range ix.fileSyms[f.id] {
		if s := ix.symbols[id]; s.line <= line && (s.kind == "function" || s.kind == "method") {
			at = id
		}
	}
	if at == 0 {
		return nil, nil
	}
	var out []Place
	seen := map[string]bool{}
	level, visited := []int64{at}, map[int64]bool{at: true}
	for hop := 0; hop <= writeHops && len(level) > 0 && len(out) < limit; hop++ {
		var next []int64
		for _, sym := range level {
			for _, d := range ix.dbBySym[sym] {
				tf := ix.files[d.tableFile]
				if d.op == "select" || d.op == "" || tf == nil || seen[d.table] || len(out) >= limit {
					continue
				}
				seen[d.table] = true
				out = append(out, Place{Label: d.table, Source: ix.sourceName(tf.sourceID), Path: tf.path, Via: symLabel(ix.symbols[sym])})
			}
			for _, c := range ix.calls[sym] {
				if cs := ix.symbols[c]; cs != nil && !visited[c] && ix.files[cs.fileID].sourceID == f.sourceID {
					visited[c] = true
					next = append(next, c)
				}
			}
		}
		level = next
	}
	return out, nil
}

// writeHops is how many calls below a function its writes are looked for.
const writeHops = 2
