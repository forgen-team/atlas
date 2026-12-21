package flow

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
)

// Place is a code place a graph rule found around a trace (not on its
// chain): where else the chain's rows are made, or what reacts to them.
type Place struct {
	Label  string `json:"label"` // function (or route) name
	Source string `json:"source"`
	Path   string `json:"path"`
	Line   int    `json:"line,omitempty"`
	Via    string `json:"via,omitempty"` // the table or the function it shares with the chain
	// Through are the files an entry's calls pass through down to the maker
	// (Makers: one place per way in), or a queue handler's calls go on into
	// (Consumers), each by the function reached there.
	Through []Hop `json:"through,omitempty"`
	// Routes are the keys of the routes an entry serves (Makers: the way in
	// is the handler of routes reaching a maker), none for the others.
	Routes []string `json:"routes,omitempty"`
	// Senders are where the requests of Routes come from: the clients and
	// the screens sending them, or code of another repository naming a path.
	Senders []Place `json:"senders,omitempty"`
}

// Hop is a file a way in passes through, by the function reached there.
type Hop struct {
	Path  string `json:"path"`
	Label string `json:"label,omitempty"`
	Line  int    `json:"line,omitempty"`
}

// Maker limits.
const (
	makerHops     = 5  // calls climbed from a writer to its entry
	makerPerTable = 12 // writers of one table looked at
	ruleFanIn     = 8  // callers past which a function is shared plumbing, not a rule of the feature
	makerTables   = 2  // tables of the main function whose other writers are looked at
)

// Makers are the other ways the rows of a route's chain get made: the other
// callers of its main function (a webhook, a trigger calling the same
// service) and the functions inserting into the tables the main function
// inserts into (when it writes none, the ones it reads: the rows it acts on)
// first, then the callers above them up to their entries
// (breadth first: every maker before the entries above any of them). The
// chain's own files and the files skip rejects are left out. Places come in
// a fixed order, limit at most.
func Makers(ctx context.Context, db *sql.DB, tr Trace, limit int, skip func(path string) bool) ([]Place, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	main, onChain := chainMain(tr)
	if main == 0 || ix.symbols[main] == nil {
		return nil, nil
	}
	up := ix.reverseCalls()
	seenFile := map[int64]bool{}
	for sym := range onChain {
		if s := ix.symbols[sym]; s != nil {
			seenFile[s.fileID] = true
		}
	}
	type cand struct {
		sym   int64
		via   string
		layer int // calls above the maker (0: the maker)
		depth int // calls climbed since the maker or the last message hand-off
		below int // the candidate it was reached from (-1: a maker)
	}
	var cands []cand
	seen := map[int64]bool{}
	visit := func(sym int64, via string, layer, depth, below int) {
		if seen[sym] || onChain[sym] || ix.symbols[sym] == nil {
			return
		}
		seen[sym] = true
		cands = append(cands, cand{sym, via, layer, depth, below})
	}
	// the other callers of the main function
	mainName := symLabel(ix.symbols[main])
	callers, err := ix.methodCallers(ctx, db, main, up)
	if err != nil {
		return nil, err
	}
	for _, c := range callers {
		visit(c, mainName, 0, 0, -1)
	}
	// the other writers of the tables the main function inserts into first
	// (the rows it makes; the later inserts are side records such as memos)
	// A main function writing no table acts on rows made elsewhere (the
	// answer to a logged call reads the log row): the writers of the table
	// it reads that the fewest functions read (its own rows, not a shared
	// table it joins) are the makers then.
	made, most := "insert", makerTables
	mainDB := ix.dbBySym[main]
	if !slices.ContainsFunc(mainDB, func(d dbEdge) bool { return d.op != "select" }) {
		made, most = "select", 1
		mainDB = slices.Clone(mainDB)
		slices.SortStableFunc(mainDB, func(a, b dbEdge) int { return cmp.Compare(ix.tableReaders(a), ix.tableReaders(b)) })
	}
	tables := map[string]bool{}
	for _, d := range mainDB {
		k := tableKey(strconv.FormatInt(d.tableFile, 10), d.table)
		if d.op != made || tables[k] || len(tables) >= most {
			continue
		}
		tables[k] = true
		var writers []int64
		for sym, edges := range ix.dbBySym {
			for _, e := range edges {
				if e.op == "insert" && e.table == d.table && e.tableFile == d.tableFile {
					writers = append(writers, sym)
					break
				}
			}
		}
		slices.Sort(writers)
		for _, w := range writers[:min(len(writers), makerPerTable)] {
			visit(w, d.table, 0, 0, -1)
		}
	}
	// the callers above them, breadth first; where nobody calls a declared
	// handler, the senders of its messages (queue.go) take the callers'
	// place and the climb starts over from them
	called := map[int64]bool{} // candidates something calls (a call edge or by name)
	for i := 0; i < len(cands); i++ {
		c := cands[i]
		callers, err := ix.methodCallers(ctx, db, c.sym, up)
		if err != nil {
			return nil, err
		}
		if len(callers) > 0 {
			called[c.sym] = true
			if c.depth < makerHops {
				for _, u := range callers {
					visit(u, c.via, c.layer+1, c.depth+1, i)
				}
			}
			continue
		}
		senders, err := ix.messageSenders(ctx, db, c.sym, up)
		if err != nil {
			return nil, err
		}
		for _, u := range senders {
			visit(u, c.via, c.layer+1, 0, i)
		}
	}
	handlers := map[int64]bool{}
	for _, r := range ix.routes {
		if r.server && r.handler != 0 {
			handlers[r.handler] = true
		}
	}
	// One place per way in: an entry (a route's handler, a function nobody
	// calls: where the request or event comes in) with the files its calls
	// pass through down to the maker; then the makers no entry was found
	// above, then the functions in between left over.
	keep := func(fileID int64) bool {
		f := ix.files[fileID]
		return f != nil && !seenFile[fileID] && (skip == nil || !skip(f.path))
	}
	var out []Place
	add := func(c cand, through []Hop) {
		s := ix.symbols[c.sym]
		f := ix.files[s.fileID]
		seenFile[s.fileID] = true
		pl := Place{Label: symLabel(s), Source: ix.sourceName(f.sourceID), Path: f.path, Line: s.line, Via: c.via, Through: through}
		if handlers[c.sym] && c.below >= 0 {
			for _, r := range ix.entryRoutes(ctx, db, c.sym, cands[c.below].sym, seen) {
				pl.Routes = append(pl.Routes, ix.routeKey(r))
			}
		}
		out = append(out, pl)
	}
	for _, c := range cands {
		if len(out) >= limit {
			break
		}
		if !(handlers[c.sym] || !called[c.sym]) || !keep(ix.symbols[c.sym].fileID) {
			continue
		}
		var through []Hop
		last := ix.symbols[c.sym].fileID
		var files []int64
		for j := c.below; j >= 0; j = cands[j].below {
			js := ix.symbols[cands[j].sym]
			fid := js.fileID
			if fid == last || onChainFile(ix, onChain, fid) || (skip != nil && skip(ix.files[fid].path)) {
				continue
			}
			last = fid
			files = append(files, fid)
			if !slices.ContainsFunc(through, func(h Hop) bool { return h.Path == ix.files[fid].path }) {
				through = append(through, Hop{Path: ix.files[fid].path, Label: symLabel(js), Line: js.line})
			}
		}
		add(c, through)
		for _, fid := range files {
			seenFile[fid] = true
		}
	}
	for _, pass := range []func(c cand) bool{
		func(c cand) bool { return c.layer == 0 },
		func(c cand) bool { return true },
	} {
		for _, c := range cands {
			if len(out) < limit && pass(c) && keep(ix.symbols[c.sym].fileID) {
				add(c, nil)
			}
		}
	}
	return out, nil
}

// entryRoutes are the routes a handler serves when it calls into the
// makers: its only route, or of the routes its plugin registers, the ones
// whose registration calls a function the climb reached (reached), else the
// ones calling into the file of next (the function below it), in order.
func (ix *index) entryRoutes(ctx context.Context, db *sql.DB, handler, next int64, reached map[int64]bool) []*route {
	var mine []*route
	for _, id := range ix.fileRoutes[ix.symbols[handler].fileID] {
		if r := ix.routes[id]; r != nil && r.server && r.handler == handler {
			mine = append(mine, r)
		}
	}
	ns := ix.symbols[next]
	if len(mine) <= 1 || ns == nil {
		return mine
	}
	text, err := ix.content(ctx, db, ix.symbols[handler].fileID)
	if err != nil || text == "" {
		return nil
	}
	spans := ix.matchSpans(ix.symbols[handler].fileID, text)
	for _, want := range []func(to int64) bool{
		func(to int64) bool { return reached[to] && to != handler },
		func(to int64) bool { ts := ix.symbols[to]; return ts != nil && ts.fileID == ns.fileID },
	} {
		var out []*route
		for _, r := range mine {
			sp, ok := spans[r.id]
			if !ok {
				continue
			}
			for _, site := range ix.callSites[handler] {
				if sp.has(site.line) && want(site.to) {
					out = append(out, r)
					break
				}
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

// onChainFile reports whether a file holds a function of the chain.
func onChainFile(ix *index, onChain map[int64]bool, fileID int64) bool {
	for sym := range onChain {
		if s := ix.symbols[sym]; s != nil && s.fileID == fileID {
			return true
		}
	}
	return false
}

// methodCallers are the symbols calling a method: by a resolved edge, or by
// one resolved to its class on a line that calls the method on it
// (`new AppointmentsService(db).postAppointments(…)`).
func (ix *index) methodCallers(ctx context.Context, db *sql.DB, sym int64, up map[int64][]int64) ([]int64, error) {
	out := slices.Clone(up[sym])
	s := ix.symbols[sym]
	file, member, ok := strings.Cut(s.path, "#")
	owner, method, isMember := strings.Cut(member, ".")
	if !ok || !isMember || method == "" {
		return out, nil
	}
	var class int64
	for _, id := range ix.fileSyms[s.fileID] {
		if ix.symbols[id].path == file+"#"+owner {
			class = id
			break
		}
	}
	if class == 0 {
		return out, nil
	}
	for _, c := range up[class] {
		cs := ix.symbols[c]
		if cs == nil || slices.Contains(out, c) {
			continue
		}
		text, err := ix.content(ctx, db, cs.fileID)
		if err != nil {
			return nil, err
		}
		lines := strings.Split(text, "\n")
		for _, site := range ix.callSites[c] {
			if site.to == class && site.line >= 1 && site.line <= len(lines) && strings.Contains(lines[site.line-1], "."+method+"(") {
				out = append(out, c)
				break
			}
		}
	}
	if len(out) == 0 {
		var err error
		if out, err = ix.injectedCallers(ctx, db, s, owner, method); err != nil {
			return nil, err
		}
	}
	slices.Sort(out)
	return out, nil
}

// injectedCallers are the functions calling a method on an instance handed
// to them (`opts.ringService.recordAccepted(…)` in a plugin given the
// service): in the files importing the method's file and naming its class,
// the function declared nearest above each line calling the method by name
// — the reverse of the route's calls by name (spans.go routeCalls).
func (ix *index) injectedCallers(ctx context.Context, db *sql.DB, s *symbol, class, method string) ([]int64, error) {
	call := "." + method + "("
	var out []int64
	for _, fid := range ix.importersOf(s.fileID) {
		text, err := ix.content(ctx, db, fid)
		if err != nil {
			return nil, err
		}
		if !strings.Contains(text, call) || !strings.Contains(text, class) {
			continue
		}
		for n, l := range strings.Split(text, "\n") {
			if !strings.Contains(l, call) {
				continue
			}
			var best *symbol
			for _, id := range ix.fileSyms[fid] {
				if c := ix.symbols[id]; (c.kind == "function" || c.kind == "method") && c.line <= n+1 && (best == nil || c.line > best.line) {
					best = c
				}
			}
			if best != nil && best.id != s.id && !slices.Contains(out, best.id) {
				out = append(out, best.id)
			}
		}
	}
	return out, nil
}

// tableReaders counts the functions reading the table of d.
func (ix *index) tableReaders(d dbEdge) int {
	n := 0
	for _, edges := range ix.dbBySym {
		if slices.ContainsFunc(edges, func(e dbEdge) bool { return e.op == "select" && e.table == d.table && e.tableFile == d.tableFile }) {
			n++
		}
	}
	return n
}

// importersOf are the files importing a file.
func (ix *index) importersOf(fileID int64) []int64 {
	ix.importersOnce.Do(func() {
		ix.importers = map[int64][]int64{}
		for from, tos := range ix.fileImports {
			for _, to := range tos {
				ix.importers[to] = append(ix.importers[to], from)
			}
		}
		for _, v := range ix.importers {
			slices.Sort(v)
		}
	})
	return ix.importers[fileID]
}

// chainMain is the main function of a route's trace (MainStep) and the
// symbols on the chain.
func chainMain(tr Trace) (int64, map[int64]bool) {
	on := map[int64]bool{}
	for _, st := range tr.Steps {
		if sym := stepSym(st); sym != 0 {
			on[sym] = true
		}
	}
	var main int64
	if i := MainStep(tr); i >= 0 {
		main = stepSym(tr.Steps[i])
	}
	return main, on
}

// MainStep is the index of the main function of a route's trace (-1 when
// there is none): of the functions the handler calls itself, the one writing
// the most tables itself, the first called on a tie. A handler often first
// calls a helper preparing the request (links, attachments, checks), then
// the service making the feature's rows; the rows' other makers, the
// service's rules and the events it publishes are looked up from the
// latter. Without a handler, the first function of level 2 at most.
func MainStep(tr Trace) int {
	handler := ""
	best, bestWrites := -1, -1
	for i, st := range tr.Steps {
		switch {
		case st.Kind == "handler" && handler == "":
			handler = st.ID
		case st.Kind == "function" && handler != "" && st.Parent == handler:
			if w := ownWrites(tr.Steps, st.ID); w > bestWrites {
				best, bestWrites = i, w
			}
		}
	}
	if best >= 0 || handler != "" {
		return best
	}
	for i, st := range tr.Steps {
		if st.Kind == "function" && st.Level <= 2 {
			return i
		}
	}
	return -1
}

// ownWrites counts the tables a step writes itself (its table children of a
// write op, each table once).
func ownWrites(steps []Step, id string) int {
	tables := map[string]bool{}
	for _, st := range steps {
		if st.Kind == "table" && st.Parent == id && st.Op != "" && st.Op != "select" {
			tables[st.Ref] = true
		}
	}
	return len(tables)
}

// stepSym is the symbol of a function or handler step (0 for the others).
func stepSym(st Step) int64 {
	if (st.Kind != "function" && st.Kind != "handler") || !strings.HasPrefix(st.Ref, "s") {
		return 0
	}
	n, err := strconv.ParseInt(st.Ref[1:], 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// reverseCalls maps a symbol to the symbols calling it (sorted).
func (ix *index) reverseCalls() map[int64][]int64 {
	ix.upOnce.Do(func() {
		up := map[int64][]int64{}
		for from, tos := range ix.calls {
			for _, to := range tos {
				up[to] = append(up[to], from)
			}
		}
		for k := range up {
			slices.Sort(up[k])
			up[k] = slices.Compact(up[k])
		}
		ix.up = up
	})
	return ix.up
}

// FileCallees are the files of its own module the functions of one file
// ("<source>:<path>") call: in its folder or named like it, the same folder
// first, then the most called. Where a trigger's entry hands the event on
// (index.ts → appointmentService.ts).
func FileCallees(ctx context.Context, db *sql.DB, key string, limit int) ([]Place, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	f := ix.findFile(key)
	if f == nil {
		return nil, nil
	}
	count := map[int64]int{}
	first := map[int64]int64{}
	syms := slices.Concat(ix.fileSyms[f.id], ix.fileCalls[f.id])
	for _, s := range ix.fileSyms[f.id] {
		syms = append(syms, ix.calls[s]...)
	}
	for _, to := range syms {
		s := ix.symbols[to]
		if s == nil || s.fileID == f.id {
			continue
		}
		count[s.fileID]++
		if first[s.fileID] == 0 {
			first[s.fileID] = to
		}
	}
	dir, stem := pathDir(f.path), fileStem(f.path)
	files := make([]int64, 0, len(count))
	for id := range count {
		// the entry's own module: its folder, or a file of its name
		// (lambdas/ingest.ts → services/ingest.service.ts), not shared helpers
		if g := ix.files[id]; g != nil && g.sourceID == f.sourceID && (pathDir(g.path) == dir || fileStem(g.path) == stem) {
			files = append(files, id)
		}
	}
	slices.SortFunc(files, func(a, b int64) int {
		sa, sb := pathDir(ix.files[a].path) == dir, pathDir(ix.files[b].path) == dir
		switch {
		case sa != sb && sa:
			return -1
		case sa != sb:
			return 1
		case count[a] != count[b]:
			return count[b] - count[a]
		}
		return strings.Compare(ix.files[a].path, ix.files[b].path)
	})
	var out []Place
	for _, id := range files[:min(len(files), limit)] {
		s := ix.symbols[first[id]]
		out = append(out, Place{Label: symLabel(s), Source: ix.sourceName(f.sourceID), Path: ix.files[id].path, Line: s.line, Via: fileName(f.path)})
	}
	return out, nil
}

func pathDir(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i]
	}
	return ""
}

// fileStem is a file name without its extensions ("ingest.service.ts" → "ingest").
func fileStem(p string) string {
	name := fileName(p)
	if i := strings.Index(name, "."); i > 0 {
		return name[:i]
	}
	return name
}

// RuleCalls are the steps of the functions of other files the main function
// of a route's trace calls that the trace left out: they reach no table nor
// http (a shared calculation or rule: 과납원천배분), so the walk dropped
// them, yet they decide what the feature does. Each is a child of the main
// function's step, in call order, limit at most.
func RuleCalls(ctx context.Context, db *sql.DB, tr Trace, limit int) ([]Step, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	main, onChain := chainMain(tr)
	ms := ix.symbols[main]
	if ms == nil {
		return nil, nil
	}
	var parent Step
	for _, st := range tr.Steps {
		if stepSym(st) == main && !st.Repeat {
			parent = st
			break
		}
	}
	up := ix.reverseCalls()
	var out []Step
	seen := map[int64]bool{}
	for _, site := range ix.callSites[main] {
		s := ix.symbols[site.to]
		if len(out) >= limit || s == nil || seen[site.to] || onChain[site.to] || s.fileID == ms.fileID || (s.kind != "function" && s.kind != "method") {
			continue
		}
		if len(up[site.to]) > ruleFanIn {
			continue // a helper called from everywhere (setSchema, putEvents) is plumbing, not this feature's rule
		}
		seen[site.to] = true
		st := t0(ix).symStep(site.to, "function")
		st.ID = parent.ID + "r" + strconv.Itoa(len(out))
		st.Parent, st.Level = parent.ID, parent.Level+1
		out = append(out, st)
	}
	return out, nil
}

// t0 is a tracer reading ix without policies (a step's label and place only).
func t0(ix *index) *tracer { return &tracer{ix: ix} }

// MainCalls are more functions of other files the main function of a
// chain calls that the chain does not show: shared rules and helpers past
// the ones RuleCalls put on it, by name and place only. Helpers called from
// everywhere are left out (ruleFanIn), limit at most. (The other chain
// functions' calls are not listed: measured, they bring helpers, not rules.)
func MainCalls(ctx context.Context, db *sql.DB, tr Trace, limit int) ([]Place, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	main, onChain := chainMain(tr)
	ms := ix.symbols[main]
	up := ix.reverseCalls()
	var out []Place
	seen := map[int64]bool{}
	add := func(to int64, via *symbol) {
		s := ix.symbols[to]
		if len(out) >= limit || s == nil || seen[to] || onChain[to] || s.fileID == via.fileID || (s.kind != "function" && s.kind != "method") || len(up[to]) > ruleFanIn {
			return
		}
		f := ix.files[s.fileID]
		if f == nil {
			return
		}
		seen[to] = true
		out = append(out, Place{Label: symLabel(s), Source: ix.sourceName(f.sourceID), Path: f.path, Line: s.line, Via: symLabel(via)})
	}
	if ms != nil {
		for _, site := range ix.callSites[main] {
			add(site.to, ms)
		}
	}
	// a handler doing the work itself (Next.js route functions, Express
	// callbacks) calls its helpers on its route's own lines: the password
	// check and the token it signs are as much the feature as the main
	// function's calls
	if r := ix.findRoute(tr.Key); tr.Kind == "route" && r != nil && ix.symbols[r.handler] != nil {
		calls, _, err := ix.routeCalls(ctx, db, r)
		if err != nil {
			return nil, err
		}
		for _, c := range calls {
			add(c.sym, ix.symbols[r.handler])
		}
	}
	return out, nil
}
