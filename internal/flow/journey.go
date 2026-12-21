package flow

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Journey limits (사용자 여정, atlas.md §3-7-4).
const (
	excerptMax      = 8  // code excerpts sent for one journey
	excerptLines    = 60 // lines per excerpt
	unresolvedLimit = 20
)

// Stages of a journey step's code node (코드 보기 꼬리표).
const (
	StageNameScreen  = "화면"
	StageNameAPI     = "API"
	StageNameService = "서비스"
	StageNameCall    = "호출"
	StageNameTable   = "DB 표"
)

// JourneyStart is one journey: a function of a front-end screen file that
// makes http calls, directly or within screenHops calls. Its id is stable
// across collections: "<source name>:<path>#<Symbol.path>" in base64url
// (a second symbol with the same label in the file gets "~2", …).
type JourneyStart struct {
	ID       string
	AreaID   string // "" = no area
	AreaName string
	Source   string // source name
	File     string // path in the source
	FileKey  string // "<source name>:<path>" (flow/trace file key)
	Route    string // client router path of the screen, "" = none
	Function string // Symbol.path label
	Line     int
	Routes   []string // route keys ("<source>:<METHOD> <path>") the function calls

	// Kind is KindAction (a button's handler) or KindFunction. Actions are
	// the buttons bound to the function; Aliases the ids of function
	// journeys folded into this button journey (옛 id → 새 id).
	Kind    string
	Actions []Action
	Aliases []string
	// ScreenName is the screen's human-written name (route title, menu
	// entry, heading), MenuGroup the menu group above it; HumanName the
	// business name from people's words ("" = the model names it).
	ScreenName string
	MenuGroup  string
	HumanName  string

	// Host is the file key of the screen whose API journeys a screen-logic
	// journey (no http call: a button's own logic) belongs with: its own
	// file, or the screen drawing it within localParentDepth ("" = an API journey).
	Host string

	sym    int64
	fileID int64
	host   int64
	reach  []httpEdge // the http calls the function makes, directly or through its callees
}

// Has reports whether id is the journey's id or one of its aliases.
func (j JourneyStart) Has(id string) bool { return j.ID == id || slices.Contains(j.Aliases, id) }

// FindJourney is the index of the journey with this id or alias, or -1.
func FindJourney(list []JourneyStart, id string) int {
	return slices.IndexFunc(list, func(j JourneyStart) bool { return j.Has(id) })
}

// JourneyFilter narrows the journey list; empty fields do not filter.
type JourneyFilter struct {
	Area string // area id
	// File is a file key: the journeys of that screen, and — the rule of the
	// impact view (an http edge into the file) — the journeys whose http
	// calls are made in that file or reach a route it declares or handles.
	File  string
	Route string // route key the journey calls
}

// Journeys lists the journeys of the workspace in screen file, line order.
func Journeys(ctx context.Context, db *sql.DB, f JourneyFilter) ([]JourneyStart, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	var file *file
	if f.File != "" {
		file = ix.findFile(f.File)
	}
	out := []JourneyStart{}
	for _, j := range ix.journeys() {
		if (f.Area == "" || j.AreaID == f.Area) && (f.File == "" || j.FileKey == f.File || ix.touches(j, file)) &&
			(f.Route == "" || slices.Contains(j.Routes, f.Route)) {
			out = append(out, j)
		}
	}
	return out, nil
}

// touches reports whether a journey's http calls go through f: the screen
// itself, a client file that makes the call, or the server file that
// declares or handles the route it reaches (nil f = no).
func (ix *index) touches(j JourneyStart, f *file) bool {
	if f == nil {
		return false
	}
	if j.fileID == f.id {
		return true
	}
	for _, h := range j.reach {
		if h.fromFile == f.id {
			return true
		}
		r := ix.routes[h.route]
		if r == nil {
			continue
		}
		if r.fileID == f.id {
			return true
		}
		if s := ix.symbols[r.handler]; r.handler != 0 && s != nil && s.fileID == f.id {
			return true
		}
	}
	return false
}

// JourneyID is the stable id of the label-th symbol of a screen file.
func JourneyID(fileKey, label string, nth int) string {
	key := fileKey + "#" + label
	if nth > 1 {
		key += "~" + strconv.Itoa(nth)
	}
	return base64.RawURLEncoding.EncodeToString([]byte(key))
}

// journeys lists the journeys: per screen file, one per button whose
// handler calls http (버튼 → 처리 함수 → HTTP) plus the other functions that
// call http (on open …); functions only buttons reach fold into them.
func (ix *index) journeys() []JourneyStart {
	paths := ix.clientPaths()
	var out []JourneyStart
	for _, fid := range sortedIDs(ix.files) {
		f := ix.files[fid]
		if !ix.isScreen(fid) || ix.fileRole(f) != "fe" {
			continue
		}
		list := ix.absorb(fid, ix.fileJourneys(f, paths[fid]))
		screen, group, own := ix.screenName(fid, paths)
		for i := range list {
			list[i].ScreenName, list[i].MenuGroup = screen, group
			list[i].HumanName = humanName(screen, list[i].Actions, own && len(list) == 1)
		}
		out = append(out, list...)
	}
	return append(out, ix.localJourneys(out, paths)...)
}

// Screen-logic journeys (화면 로직 여정): button handlers that call no http.
const (
	localParentDepth = 2 // template levels from a component up to a screen with API journeys
	localMinSpan     = 6 // lines a handler calling nothing must span to be a journey
)

// localJourneys are the buttons whose handler calls no http, in the screen
// files with API journeys and the components those screens draw within
// localParentDepth: what the screen does on its own (배치 바꾸기, 입력 검사 …).
// A handler calling nothing and shorter than localMinSpan lines (닫기,
// 열기) is left out.
func (ix *index) localJourneys(withAPI []JourneyStart, paths map[int64]string) []JourneyStart {
	hosts := map[int64]bool{}
	taken := map[int64]bool{}
	labels := map[string]int{} // "<file key>#<label>" → journeys so far (ids stay unique)
	for _, j := range withAPI {
		hosts[j.fileID] = true
		taken[j.sym] = true
		labels[j.FileKey+"#"+j.Function]++
	}
	var out []JourneyStart
	for _, fid := range sortedIDs(ix.files) {
		f := ix.files[fid]
		if len(ix.actions[fid]) == 0 || !ix.isScreen(fid) || ix.fileRole(f) != "fe" {
			continue
		}
		host := ix.hostOf(fid, hosts)
		if host == 0 {
			continue
		}
		screen, group, _ := ix.screenName(fid, paths)
		for _, a := range ix.actions[fid] {
			if a.sym == 0 || taken[a.sym] || !ix.weighty(fid, a.sym) || len(ix.symHTTP(a.sym, screenHops)) > 0 {
				continue
			}
			taken[a.sym] = true
			s := ix.symbols[a.sym]
			label := symLabel(s)
			key := ix.fileKey(f) + "#" + label
			labels[key]++
			j := JourneyStart{ID: JourneyID(ix.fileKey(f), label, labels[key]), Source: ix.sourceName(f.sourceID), File: f.path,
				FileKey: ix.fileKey(f), Route: paths[fid], Function: label, Line: s.line, sym: a.sym, fileID: fid,
				Kind: KindAction, Actions: ix.symActions(fid, a.sym), Host: ix.fileKey(ix.files[host]), host: host,
				ScreenName: screen, MenuGroup: group}
			j.HumanName = humanName(screen, j.Actions, false)
			if c := ix.comps[f.comp]; c != nil {
				if ar := ix.areas[c.areaID]; ar != nil {
					j.AreaID, j.AreaName = ar.id, ar.name
				}
			}
			out = append(out, j)
		}
	}
	return out
}

// hostOf is the file itself when it has API journeys, else the first (by
// id) screen with API journeys drawing it within localParentDepth (0 = none).
func (ix *index) hostOf(fid int64, hosts map[int64]bool) int64 {
	if hosts[fid] {
		return fid
	}
	seen := map[int64]bool{fid: true}
	front := []int64{fid}
	for range localParentDepth {
		var next []int64
		for _, x := range front {
			parents := slices.Clone(ix.parents[x])
			slices.Sort(parents)
			for _, p := range parents {
				if seen[p] {
					continue
				}
				if hosts[p] {
					return p
				}
				seen[p] = true
				next = append(next, p)
			}
		}
		front = next
	}
	return 0
}

// weighty reports whether a handler holds logic: it calls a known
// function, or spans localMinSpan lines up to the file's next symbol (the
// file's last symbol counts).
func (ix *index) weighty(fid, sym int64) bool {
	if len(ix.calls[sym]) > 0 {
		return true
	}
	syms := ix.fileSyms[fid]
	i := slices.Index(syms, sym)
	if i < 0 || i+1 >= len(syms) {
		return true
	}
	return ix.symbols[syms[i+1]].line-ix.symbols[sym].line >= localMinSpan
}

// fileJourneys are the functions of a screen file that call http within
// screenHops calls, with their buttons.
func (ix *index) fileJourneys(f *file, route string) []JourneyStart {
	var out []JourneyStart
	seen := map[string]int{}
	for _, sym := range ix.fileSyms[f.id] {
		reach := ix.symHTTP(sym, screenHops)
		if len(reach) == 0 {
			continue
		}
		s := ix.symbols[sym]
		label := symLabel(s)
		seen[label]++
		j := JourneyStart{ID: JourneyID(ix.fileKey(f), label, seen[label]), Source: ix.sourceName(f.sourceID), File: f.path,
			FileKey: ix.fileKey(f), Route: route, Function: label, Line: s.line, Routes: ix.routeKeys(reach), sym: sym, fileID: f.id, reach: reach,
			Kind: KindFunction, Actions: ix.symActions(f.id, sym)}
		if len(j.Actions) > 0 {
			j.Kind = KindAction
		}
		if c := ix.comps[f.comp]; c != nil {
			if a := ix.areas[c.areaID]; a != nil {
				j.AreaID, j.AreaName = a.id, a.name
			}
		}
		out = append(out, j)
	}
	return out
}

// symHTTP returns the http calls of a symbol and of the functions it calls
// within hops calls.
func (ix *index) symHTTP(sym int64, hops int) []httpEdge {
	out := slices.Clone(ix.httpBySym[sym])
	seen := map[int64]bool{sym: true}
	frontier := []int64{sym}
	for hop := 0; hop < hops && len(frontier) > 0 && len(seen) < reachCap; hop++ {
		var next []int64
		for _, s := range frontier {
			for _, to := range ix.calls[s] {
				if !seen[to] {
					seen[to] = true
					next = append(next, to)
					out = append(out, ix.httpBySym[to]...)
				}
			}
		}
		frontier = next
	}
	return out
}

func (ix *index) routeKeys(edges []httpEdge) []string {
	var out []string
	for _, h := range edges {
		if k := ix.routeKey(ix.routes[h.route]); !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// Anchor is what a trace step stands on, for finding its knowledge cards.
type Anchor struct {
	Symbol    string // symbol path "file#Symbol" ("" = none)
	File      string // file path
	Component string // component id
}

// Excerpt is a function's code sent to the model (numbered lines).
type Excerpt struct {
	Node   string // trace step id
	Source string // source name
	Path   string
	Start  int
	End    int
	Text   string // "12| code" lines
}

// Location is "<source>/<path>:<start>-<end>".
func (e Excerpt) Location() string {
	return fmt.Sprintf("%s/%s:%d-%d", e.Source, e.Path, e.Start, e.End)
}

// Unresolved is an http call on the chain whose API was not found.
type Unresolved struct {
	Node  string // the calling function's step id
	Label string // "METHOD url"
	Sub   string // "<path>:<line>"
}

// JourneyFlow is a journey's trace with the material for its narration.
type JourneyFlow struct {
	Start      JourneyStart
	Trace      Trace
	Commit     string            // latest snapshot commit of the screen's source
	Stages     map[string]string // step id → stage name (화면 · API · 서비스 · 호출 · DB 표)
	Anchors    map[string]Anchor // step id → anchor
	Excerpts   []Excerpt
	Unresolved []Unresolved
	Branches   []Branch // conditions of the chain's functions (branch_points)
}

// Journey traces one journey from its function (screen step, then the
// function step under it) and gathers its narration material.
func Journey(ctx context.Context, db *sql.DB, id string, depth int) (JourneyFlow, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return JourneyFlow{}, err
	}
	all := ix.journeys()
	i := FindJourney(all, id)
	if i < 0 {
		return JourneyFlow{}, fmt.Errorf("journey %s: %w", id, ErrNotFound)
	}
	pol, err := loadPolicies(ctx, db)
	if err != nil {
		return JourneyFlow{}, err
	}
	return ix.journeyFlow(ctx, db, pol, all[i], depth)
}

// JourneyFlows gathers every journey's flow at the default depth in list
// order, loading the index once (automatic narration hashes them all).
func JourneyFlows(ctx context.Context, db *sql.DB) ([]JourneyFlow, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	pol, err := loadPolicies(ctx, db)
	if err != nil {
		return nil, err
	}
	starts := ix.journeys()
	out := make([]JourneyFlow, 0, len(starts))
	for _, j := range starts {
		jf, err := ix.journeyFlow(ctx, db, pol, j, DefaultDepth)
		if err != nil {
			return nil, err
		}
		out = append(out, jf)
	}
	return out, nil
}

func (ix *index) journeyFlow(ctx context.Context, db *sql.DB, pol policies, start JourneyStart, depth int) (JourneyFlow, error) {
	tr, err := ix.journeyTrace(ctx, db, pol, start, depth)
	if err != nil {
		return JourneyFlow{}, err
	}
	out := JourneyFlow{Start: start, Trace: tr, Stages: Stages(tr), Anchors: ix.anchors(tr)}
	if out.Commit, err = ix.commit(ctx, db, ix.files[start.fileID].sourceID); err != nil {
		return JourneyFlow{}, err
	}
	if out.Excerpts, err = ix.excerpts(ctx, db, tr); err != nil {
		return JourneyFlow{}, err
	}
	if out.Unresolved, err = ix.unresolved(ctx, db, tr); err != nil {
		return JourneyFlow{}, err
	}
	if out.Branches, err = ix.branches(ctx, db, tr); err != nil {
		return JourneyFlow{}, err
	}
	return out, nil
}

// JourneyTraces traces every journey (for search): the journeys in list
// order and their traces at the default depth.
func JourneyTraces(ctx context.Context, db *sql.DB) ([]JourneyStart, []Trace, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	pol, err := loadPolicies(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	starts := ix.journeys()
	traces := make([]Trace, len(starts))
	for i, j := range starts {
		if traces[i], err = ix.journeyTrace(ctx, db, pol, j, DefaultDepth); err != nil {
			return nil, nil, err
		}
	}
	return starts, traces, nil
}

func (ix *index) journeyTrace(ctx context.Context, db *sql.DB, pol policies, start JourneyStart, depth int) (Trace, error) {
	if depth <= 0 {
		depth = DefaultDepth
	}
	depth = min(depth, MaxDepth)
	t := &tracer{ctx: ctx, db: db, ix: ix, pol: pol, depth: depth, expanded: map[string]bool{}, useful: map[string]bool{}}
	root := t.node(t.fileStep(ix.files[start.fileID], "screen"))
	t.expanded[root.step.Ref] = true
	fn, _, err := t.fn(start.sym, depth, "function", httpHops)
	if err != nil {
		return Trace{}, err
	}
	root.kids = []*tnode{fn}
	tr := Trace{Kind: "journey", Key: start.ID, Depth: depth, Steps: []Step{}, Callers: []Step{}}
	flatten(root, "", 0, &tr.Steps)
	tr.Truncated = t.cut || len(tr.Steps) > maxSteps
	tr.Steps = tr.Steps[:min(len(tr.Steps), maxSteps)]
	return tr, nil
}

// OpKind sorts a table use's op into OpWrite, OpRead or OpUnknown.
func OpKind(op string) string { return opKind(op) }

// Stages names each step's stage: steps above the first http call are the
// screen, http calls and routes the API, a function right under a route or
// handler the service and deeper back-end functions a call.
func Stages(tr Trace) map[string]string {
	kind := map[string]string{}
	out := map[string]string{}
	for _, s := range tr.Steps {
		kind[s.ID] = s.Kind
		parent := out[s.Parent]
		switch {
		case s.Kind == "table":
			out[s.ID] = StageNameTable
		case s.Kind == "http" || s.Kind == "route":
			out[s.ID] = StageNameAPI
		case s.Parent == "" || parent == StageNameScreen:
			out[s.ID] = StageNameScreen
		case kind[s.Parent] == "route" || kind[s.Parent] == "handler" || s.Kind == "handler":
			out[s.ID] = StageNameService
		default:
			out[s.ID] = StageNameCall
		}
	}
	return out
}

func (ix *index) anchors(tr Trace) map[string]Anchor {
	out := map[string]Anchor{}
	for _, s := range tr.Steps {
		ref := s.Ref
		switch {
		case strings.HasPrefix(ref, "s"):
			if sym := ix.symbols[atoi(ref[1:])]; sym != nil {
				f := ix.files[sym.fileID]
				out[s.ID] = Anchor{Symbol: sym.path, File: f.path, Component: f.comp}
			}
		case strings.HasPrefix(ref, "f"):
			if f := ix.files[atoi(ref[1:])]; f != nil {
				out[s.ID] = Anchor{File: f.path, Component: f.comp}
			}
		case strings.HasPrefix(ref, "r"):
			if r := ix.routes[atoi(ref[1:])]; r != nil {
				f := ix.files[r.fileID]
				a := Anchor{File: f.path, Component: f.comp}
				if sym := ix.symbols[r.handler]; sym != nil {
					a.Symbol = sym.path
				}
				out[s.ID] = a
			}
		case strings.HasPrefix(ref, "t"):
			src, name, _ := strings.Cut(ref[1:], ":")
			if f := ix.files[ix.tables[tableKey(src, name)]]; f != nil {
				out[s.ID] = Anchor{File: f.path, Component: f.comp}
			}
		}
	}
	return out
}

func atoi(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64) // a ref that is not a number matches nothing
	return n
}

func (ix *index) commit(ctx context.Context, db *sql.DB, sourceID string) (string, error) {
	var sha string
	err := db.QueryRowContext(ctx, `SELECT s.commit_sha FROM snapshots s WHERE s.source_id = ? AND s.id IN (`+latestExtracted+`)`, sourceID).Scan(&sha)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("journey commit: %w", err)
	}
	return sha[:min(len(sha), 7)], nil
}

// excerpts reads the code of the chain's functions and handlers (not the
// whole-file component symbols), first excerptLines lines each.
func (ix *index) excerpts(ctx context.Context, db *sql.DB, tr Trace) ([]Excerpt, error) {
	var out []Excerpt
	seen := map[int64]bool{}
	for _, s := range tr.Steps {
		if len(out) >= excerptMax || s.Repeat || (s.Kind != "function" && s.Kind != "handler") || !strings.HasPrefix(s.Ref, "s") {
			continue
		}
		sym := ix.symbols[atoi(s.Ref[1:])]
		if sym == nil || seen[sym.id] || sym.kind == "component" {
			continue
		}
		seen[sym.id] = true
		ex, err := ix.excerpt(ctx, db, s.ID, sym)
		if err != nil {
			return nil, err
		}
		if ex.Text != "" {
			out = append(out, ex)
		}
	}
	return out, nil
}

func (ix *index) excerpt(ctx context.Context, db *sql.DB, node string, sym *symbol) (Excerpt, error) {
	var end int
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(end_line, start_line, 0) FROM symbols WHERE id = ?`, sym.id).Scan(&end); err != nil {
		return Excerpt{}, fmt.Errorf("journey excerpt %d: %w", sym.id, err)
	}
	f := ix.files[sym.fileID]
	text, err := ix.content(ctx, db, f.id)
	if err != nil {
		return Excerpt{}, err
	}
	lines := strings.Split(text, "\n")
	start := max(sym.line, 1)
	end = min(max(end, start), start+excerptLines-1, len(lines))
	ex := Excerpt{Node: node, Source: ix.sourceName(f.sourceID), Path: f.path, Start: start, End: end}
	var b strings.Builder
	for n := start; n <= end; n++ {
		fmt.Fprintf(&b, "%d| %s\n", n, lines[n-1])
	}
	ex.Text = b.String()
	return ex, nil
}

// unresolved lists the http calls of the chain's functions that reached no
// API (no http edge from the same line).
func (ix *index) unresolved(ctx context.Context, db *sql.DB, tr Trace) ([]Unresolved, error) {
	var out []Unresolved
	seen := map[string]bool{}
	for _, s := range tr.Steps {
		if s.Repeat || (s.Kind != "function" && s.Kind != "handler") || !strings.HasPrefix(s.Ref, "s") {
			continue
		}
		sym := ix.symbols[atoi(s.Ref[1:])]
		if sym == nil {
			continue
		}
		calls, err := ix.httpCalls(ctx, db, sym)
		if err != nil {
			return nil, err
		}
		for _, c := range calls {
			key := fmt.Sprintf("%d:%s", sym.id, c.Sub)
			if !seen[key] && len(out) < unresolvedLimit {
				seen[key] = true
				c.Node = s.ID
				out = append(out, c)
			}
		}
	}
	return out, nil
}

func (ix *index) httpCalls(ctx context.Context, db *sql.DB, sym *symbol) ([]Unresolved, error) {
	rows, err := db.QueryContext(ctx, `SELECT COALESCE(method, ''), url_pattern, COALESCE(line, 0) FROM http_calls WHERE symbol = ? AND test = 0 ORDER BY line, id`, sym.id)
	if err != nil {
		return nil, fmt.Errorf("journey http calls: %w", err)
	}
	defer rows.Close()
	var out []Unresolved
	f := ix.files[sym.fileID]
	for rows.Next() {
		var method, url string
		var line int
		if err := rows.Scan(&method, &url, &line); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(ix.httpBySym[sym.id], func(h httpEdge) bool { return h.line == line }) {
			continue
		}
		out = append(out, Unresolved{Label: strings.TrimSpace(strings.ToUpper(method) + " " + url), Sub: fmt.Sprintf("%s:%d", f.path, line)})
	}
	return out, rows.Err()
}

// SearchRelation returns the relation view ids (rows "f…"/"r…", table boxes
// "t…") of a scope whose code names contain q — row label, sub and file, table
// name and columns — plus the extra ids (trace step refs, which use the same
// ids) that are in the view.
func SearchRelation(ctx context.Context, db *sql.DB, scope, q string, extra []string) ([]string, error) {
	b, err := relationBuilder(ctx, db)
	if err != nil {
		return nil, err
	}
	erd, err := b.view(scope)
	if err != nil {
		return nil, err
	}
	ix := b.ix
	q = strings.ToLower(strings.TrimSpace(q))
	has := func(list ...string) bool {
		return slices.ContainsFunc(list, func(s string) bool { return strings.Contains(strings.ToLower(s), q) })
	}
	present := map[string]bool{}
	hits := map[string]bool{}
	for _, b := range erd.Boxes {
		for _, r := range b.Rows {
			present[r.ID] = true
			if q != "" && has(r.Label, r.Sub, r.File) {
				hits[r.ID] = true
			}
		}
		if b.Col != ColTable {
			continue
		}
		present[b.ID] = true
		src, name, _ := strings.Cut(strings.TrimPrefix(b.ID, "t"), ":")
		if q != "" && (has(b.Name) || has(ix.tableDefs[tableKey(src, name)].columns...)) {
			hits[b.ID] = true
		}
	}
	for _, id := range extra {
		if present[id] {
			hits[id] = true
		}
	}
	out := sortedKeys(hits)
	slices.SortStableFunc(out, func(a, b string) int { return cmp.Compare(a[0], b[0]) })
	return out, nil
}
