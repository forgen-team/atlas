package flow

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"github.com/forgen-team/atlas/internal/i18n"
	"slices"
	"strings"
)

// Trace limits.
const (
	DefaultDepth = 3
	MaxDepth     = 6
	maxSteps     = 300  // steps shown in one trace (truncated past it)
	maxExplore   = 6000 // nodes explored before the walk stops
	maxCallers   = 20
	httpHops     = 2 // http calls followed from one service into the next
	searchLimit  = 20
	cutHops      = 3 // calls looked ahead to tell a cut chain (Step.Cut) from a leaf
)

// Trace follows one feature: a screen file (its functions → http calls →
// routes → handlers → called functions → tables and other services) or a
// route (its handler onward, with the screens that call it). Steps are in
// pre-order; Level is the nesting and Parent the step above.
type Trace struct {
	Kind        string `json:"kind"` // file | route
	Key         string `json:"key"`
	Depth       int    `json:"depth"`
	Steps       []Step `json:"steps"`
	Callers     []Step `json:"callers"`
	MoreCallers int    `json:"moreCallers"`
	Truncated   bool   `json:"truncated"`
}

type Step struct {
	ID        string `json:"id"`
	Parent    string `json:"parent,omitempty"`
	Ref       string `json:"ref"` // f<file> | s<symbol> | r<route> | h<file>:<line>:<route> | t<source>:<table>
	Level     int    `json:"level"`
	Kind      string `json:"kind"` // screen | file | function | http | route | handler | table
	Label     string `json:"label"`
	Sub       string `json:"sub,omitempty"`
	Source    string `json:"source"`
	Op        string `json:"op,omitempty"`
	Policies  int    `json:"policies"`
	ByName    bool   `json:"byName,omitempty"` // reached by method name in the route text
	Repeat    bool   `json:"repeat,omitempty"` // shown above, not expanded again
	Cut       bool   `json:"cut,omitempty"`    // the walk stopped here at the depth limit although the chain goes on
	Trace     string `json:"trace,omitempty"`
	Component string `json:"component,omitempty"`
	Impact    string `json:"impact,omitempty"`
}

type tnode struct {
	step Step
	kids []*tnode
}

type tracer struct {
	ctx      context.Context
	db       *sql.DB
	ix       *index
	pol      policies
	depth    int
	expanded map[string]bool
	useful   map[string]bool // ref → had something to show when expanded
	count    int
	cut      bool
}

// TraceFeature traces a file ("<source>:<path>") or a route
// ("<source>:<METHOD> <path>"); exactly one of file and route is given.
func TraceFeature(ctx context.Context, db *sql.DB, fileKey, routeKey string, depth int) (Trace, error) {
	if (fileKey == "") == (routeKey == "") {
		return Trace{}, ErrBadInput
	}
	if depth <= 0 {
		depth = DefaultDepth
	}
	depth = min(depth, MaxDepth)
	ix, err := load(ctx, db)
	if err != nil {
		return Trace{}, err
	}
	pol, err := loadPolicies(ctx, db)
	if err != nil {
		return Trace{}, err
	}
	return ix.trace(ctx, db, pol, fileKey, routeKey, depth)
}

// trace is TraceFeature over an index and policies already read (the
// feature list traces every feature with the same ones).
func (ix *index) trace(ctx context.Context, db *sql.DB, pol policies, fileKey, routeKey string, depth int) (Trace, error) {
	var err error
	t := &tracer{ctx: ctx, db: db, ix: ix, pol: pol, depth: depth, expanded: map[string]bool{}, useful: map[string]bool{}}
	out := Trace{Depth: depth, Steps: []Step{}, Callers: []Step{}}
	var root *tnode
	if fileKey != "" {
		f := ix.findFile(fileKey)
		if f == nil {
			return Trace{}, fmt.Errorf("file %s: %w", fileKey, ErrNotFound)
		}
		out.Kind, out.Key = "file", ix.fileKey(f)
		root, err = t.fileRoot(f)
	} else {
		r := ix.findRoute(routeKey)
		if r == nil {
			return Trace{}, fmt.Errorf("route %s: %w", routeKey, ErrNotFound)
		}
		out.Kind, out.Key = "route", ix.routeKey(r)
		root, _, err = t.route(r, httpHops)
		out.Callers, out.MoreCallers = t.callers(r)
	}
	if err != nil {
		return Trace{}, err
	}
	flatten(root, "", 0, &out.Steps)
	out.Truncated = t.cut || len(out.Steps) > maxSteps
	out.Steps = out.Steps[:min(len(out.Steps), maxSteps)]
	return out, nil
}

func flatten(n *tnode, parent string, level int, out *[]Step) {
	s := n.step
	s.ID, s.Parent, s.Level = fmt.Sprintf("n%d", len(*out)), parent, level
	*out = append(*out, s)
	for _, k := range n.kids {
		flatten(k, s.ID, level+1, out)
	}
}

// findFile resolves "<source name or id>:<path>".
func (ix *index) findFile(key string) *file {
	src, p, ok := strings.Cut(key, ":")
	if !ok {
		return nil
	}
	s := ix.srcByName[src]
	if s == nil {
		s = ix.srcByID[src]
	}
	if s == nil {
		return nil
	}
	return ix.files[ix.fileByPath[pathKey(s.id, p)]]
}

// findRoute resolves "<source name or id>:<METHOD> <path>" (ANY = no method).
func (ix *index) findRoute(key string) *route {
	src, rest, ok := strings.Cut(key, ":")
	if !ok {
		return nil
	}
	method, p, ok := strings.Cut(strings.TrimSpace(rest), " ")
	if !ok {
		return nil
	}
	method = strings.ToUpper(method)
	if method == "ANY" {
		method = ""
	}
	// two routes of one label (an internal API and its public twin): the
	// one the apps call is the feature's; called alike, the shallower file
	// (a public copy sits in its own deeper folder)
	var best *route
	depth := func(r *route) int { return strings.Count(ix.files[r.fileID].path, "/") }
	for _, rid := range sortedIDs(ix.routes) {
		r := ix.routes[rid]
		f := ix.files[r.fileID]
		if r.method != method || r.path != p || (ix.sourceName(f.sourceID) != src && f.sourceID != src) {
			continue
		}
		if best == nil || r.callers > best.callers || r.callers == best.callers && depth(r) < depth(best) {
			best = r
		}
	}
	return best
}

func (t *tracer) node(s Step) *tnode {
	t.count++
	return &tnode{step: s}
}

func (t *tracer) full() bool {
	if t.count >= maxExplore {
		t.cut = true
	}
	return t.cut
}

func (t *tracer) fileStep(f *file, kind string) Step {
	ix := t.ix
	set := cardSet{}
	ix.fileCards(t.pol, set, f.id)
	return Step{Ref: fmt.Sprintf("f%d", f.id), Kind: kind, Label: fileName(f.path), Sub: f.path, Source: ix.sourceName(f.sourceID),
		Policies: len(set), Trace: "file=" + ix.fileKey(f), Component: f.comp, Impact: ix.fileKey(f)}
}

func (t *tracer) symStep(sym int64, kind string) Step {
	ix := t.ix
	s := ix.symbols[sym]
	f := ix.files[s.fileID]
	set := cardSet{}
	ix.symCards(t.pol, set, sym)
	return Step{Ref: fmt.Sprintf("s%d", sym), Kind: kind, Label: symLabel(s), Sub: fmt.Sprintf("%s:%d", f.path, s.line), Source: ix.sourceName(f.sourceID),
		Policies: len(set), Trace: "file=" + ix.fileKey(f), Component: f.comp, Impact: ix.fileKey(f)}
}

func (t *tracer) routeStep(r *route) Step {
	ix := t.ix
	f := ix.files[r.fileID]
	set := cardSet{}
	if r.handler != 0 {
		ix.symCards(t.pol, set, r.handler)
	}
	return Step{Ref: fmt.Sprintf("r%d", r.id), Kind: "route", Label: routeLabel(r), Sub: f.path, Source: ix.sourceName(f.sourceID),
		Policies: len(set), Trace: "route=" + ix.routeKey(r), Component: f.comp, Impact: ix.fileKey(f)}
}

func (t *tracer) tableStep(d dbEdge) Step {
	ix := t.ix
	f := ix.files[d.tableFile]
	set := cardSet{}
	for _, sym := range ix.fileSyms[f.id] {
		if ix.symbols[sym].name == d.table {
			ix.symCards(t.pol, set, sym)
		}
	}
	return Step{Ref: "t" + f.sourceID + ":" + d.table, Kind: "table", Label: d.table, Sub: f.path, Source: ix.sourceName(f.sourceID),
		Op: d.op, Policies: len(set), Component: f.comp, Impact: ix.fileKey(f)}
}

// fileRoot is a file with its symbols (only those that lead to http or a
// table) plus its file-level http calls, calls and table uses.
func (t *tracer) fileRoot(f *file) (*tnode, error) {
	ix := t.ix
	kind := "file"
	if ix.fileRole(f) == "fe" {
		kind = "screen"
	}
	root := t.node(t.fileStep(f, kind))
	t.expanded[root.step.Ref] = true
	for _, h := range ix.httpByFile[f.id] {
		if h.fromSym == 0 && !t.full() {
			n, err := t.http(h, httpHops)
			if err != nil {
				return nil, err
			}
			root.kids = append(root.kids, n)
		}
	}
	for _, d := range ix.dbByFile[f.id] {
		if d.fromSym == 0 && !t.full() {
			root.kids = append(root.kids, t.node(t.tableStep(d)))
		}
	}
	syms := slices.Concat(ix.fileSyms[f.id], ix.fileCalls[f.id])
	for _, sym := range syms {
		if t.full() || t.expanded[fmt.Sprintf("s%d", sym)] {
			continue
		}
		n, ok, err := t.fn(sym, t.depth, "function", httpHops)
		if err != nil {
			return nil, err
		}
		if ok {
			root.kids = append(root.kids, n)
		}
	}
	return root, nil
}

// fn expands a function: its http calls, its table uses and the functions
// it calls (hops more levels). ok is false when nothing below it reaches
// http or a table, so the caller can leave it out.
func (t *tracer) fn(sym int64, hops int, kind string, httpLeft int) (*tnode, bool, error) {
	ix := t.ix
	n := t.node(t.symStep(sym, kind))
	ref := n.step.Ref
	if t.expanded[ref] {
		n.step.Repeat = true
		return n, t.useful[ref], nil
	}
	t.expanded[ref] = true
	for _, h := range ix.httpBySym[sym] {
		if t.full() {
			break
		}
		k, err := t.http(h, httpLeft)
		if err != nil {
			return nil, false, err
		}
		n.kids = append(n.kids, k)
	}
	for _, d := range ix.dbBySym[sym] {
		if t.full() {
			break
		}
		n.kids = append(n.kids, t.node(t.tableStep(d)))
	}
	if hops <= 0 {
		n.step.Cut = ix.leadsOn(sym, cutHops)
	}
	for _, to := range ix.calls[sym] {
		if hops <= 0 || t.full() {
			break
		}
		k, ok, err := t.fn(to, hops-1, "function", httpLeft)
		if err != nil {
			return nil, false, err
		}
		if ok {
			n.kids = append(n.kids, k)
		}
	}
	t.useful[ref] = len(n.kids) > 0 || n.step.Cut // a cut step shows where the walk stopped
	return n, t.useful[ref], nil
}

// http is one http call and the route it reaches (followed while httpLeft > 0).
func (t *tracer) http(h httpEdge, httpLeft int) (*tnode, error) {
	ix := t.ix
	f := ix.files[h.fromFile]
	r := ix.routes[h.route]
	label := strings.TrimSpace(h.method + " " + h.url)
	n := t.node(Step{Ref: fmt.Sprintf("h%d:%d:%d", h.fromFile, h.line, h.route), Kind: "http", Label: label,
		Sub: fmt.Sprintf("%s:%d", f.path, h.line), Source: ix.sourceName(f.sourceID)})
	if httpLeft <= 0 || t.full() {
		k := t.node(t.routeStep(r))
		k.step.Cut = httpLeft <= 0 && r.handler != 0
		n.kids = append(n.kids, k)
		return n, nil
	}
	k, _, err := t.route(r, httpLeft-1)
	if err != nil {
		return nil, err
	}
	n.kids = append(n.kids, k)
	return n, nil
}

// route expands a route: its handler's calls on the route's own lines (or
// the whole handler when its lines were not found) down to tables.
func (t *tracer) route(r *route, httpLeft int) (*tnode, bool, error) {
	ix := t.ix
	n := t.node(t.routeStep(r))
	ref := n.step.Ref
	if t.expanded[ref] {
		n.step.Repeat = true
		return n, true, nil
	}
	t.expanded[ref] = true
	calls, whole, err := ix.routeCalls(t.ctx, t.db, r)
	if err != nil {
		return nil, false, err
	}
	parent := n
	if r.handler != 0 {
		h := t.node(t.symStep(r.handler, "handler"))
		if whole {
			h.step.Sub += " " + i18n.T("srv.flow.whole_function")
		}
		n.kids = append(n.kids, h)
		parent = h
		if whole {
			for _, d := range ix.dbBySym[r.handler] {
				h.kids = append(h.kids, t.node(t.tableStep(d)))
			}
		}
	}
	for _, c := range calls {
		if t.full() {
			break
		}
		k, ok, err := t.fn(c.sym, t.depth-1, "function", httpLeft)
		if err != nil {
			return nil, false, err
		}
		k.step.ByName = c.byName
		if ok || c.byName {
			parent.kids = append(parent.kids, k)
		}
	}
	return n, true, nil
}

// callers are the files whose http calls reach the route.
func (t *tracer) callers(r *route) ([]Step, int) {
	ix := t.ix
	out := []Step{}
	seen := map[string]bool{}
	for _, h := range ix.httpByRt[r.id] {
		f := ix.files[h.fromFile]
		kind := "file"
		if ix.fileRole(f) == "fe" {
			kind = "screen"
		}
		s := t.fileStep(f, kind)
		s.Sub = fmt.Sprintf("%s:%d", f.path, h.line)
		s.ID = fmt.Sprintf("c%d", len(out))
		if seen[s.Sub] {
			continue
		}
		seen[s.Sub] = true
		out = append(out, s)
	}
	slices.SortStableFunc(out, func(a, b Step) int { return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Sub, b.Sub)) })
	more := max(len(out)-maxCallers, 0)
	out = out[:min(len(out), maxCallers)]
	for i := range out {
		out[i].ID = fmt.Sprintf("c%d", i)
	}
	return out, more
}

// Hit is one search result for the trace picker.
type Hit struct {
	Kind   string `json:"kind"` // file | route
	Key    string `json:"key"`  // trace query value
	Label  string `json:"label"`
	Sub    string `json:"sub"`
	Source string `json:"source"`
	Count  int    `json:"count"` // file: http calls · route: callers
	// Screen marks a front-end screen file (a user journey starts there).
	Screen bool `json:"screen,omitempty"`
}

// Search finds trace starts: files that make http calls or serve routes and
// server routes, matching q (case-insensitive) on path or METHOD path.
func Search(ctx context.Context, db *sql.DB, q string) ([]Hit, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	q = strings.ToLower(strings.TrimSpace(q))
	var files, routes []Hit
	for _, fid := range sortedIDs(ix.files) {
		f := ix.files[fid]
		calls := len(ix.httpByFile[fid])
		if calls == 0 && ix.fileRole(f) != "fe" {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(f.path), q) {
			continue
		}
		files = append(files, Hit{Kind: "file", Key: ix.fileKey(f), Label: fileName(f.path), Sub: f.path, Source: ix.sourceName(f.sourceID), Count: calls,
			Screen: ix.isScreen(fid) && ix.role(f.sourceID) == "fe"})
	}
	for _, rid := range sortedIDs(ix.routes) {
		r := ix.routes[rid]
		if !r.server {
			continue
		}
		f := ix.files[r.fileID]
		label := routeLabel(r)
		if q != "" && !strings.Contains(strings.ToLower(label), q) && !strings.Contains(strings.ToLower(f.path), q) {
			continue
		}
		routes = append(routes, Hit{Kind: "route", Key: ix.routeKey(r), Label: label, Sub: f.path, Source: ix.sourceName(f.sourceID), Count: r.callers})
	}
	rank := func(list []Hit) []Hit {
		slices.SortStableFunc(list, func(a, b Hit) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(len(a.Sub), len(b.Sub)), cmp.Compare(a.Key, b.Key))
		})
		return list[:min(len(list), searchLimit/2)]
	}
	return slices.Concat([]Hit{}, rank(routes), rank(files)), nil
}
