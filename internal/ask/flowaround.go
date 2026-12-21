package ask

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
)

// The pack quotes the picked screen's form, but a feature's front end is
// more than that file: the parts its template nests (a panel, a calculator,
// an edit modal), the places people open it from (a column, a header menu,
// a side panel some composable opens by key), the hooks and types between
// the screen and the http call, the other apps sending the same request,
// and the screens of the feature's other write APIs. They are listed by
// place and name only (no code), bounded per kind and in all; when the
// bounds bite, the picked screen's own places go first.
const (
	aroundMax      = 96 // places listed in all
	aroundDepth    = 2  // template levels walked below a screen
	focusDepth     = 2  // more levels under focus, through parts naming the subject's columns
	focusParts     = 22 // parts listed under focus (the page's other parts left out)
	aroundUsers    = 8  // a helper imported by more files than this is shared, not the feature's
	aroundKeyLines = 4  // lines above a nested tag searched for the condition showing it
	aroundAliasMax = 3  // aliases (createX: openX) followed from one opener user
	aroundHookAPIs = 4  // a hook importing more API modules than this serves many flows (its folder's still count)
	aroundRouted   = 3  // a file importing this many screens of one folder routes them (a navigator)
	aroundSetter   = 40 // lines of a declaration still read as one setter, not a whole composable
)

var aroundCaps = map[string]int{"part": 16, "screen": 18, "entry": 24, "client": 12, "type": 6, "build": 8, "logic": 20, "server": 12}

// Priorities of the places, the first kept when the bounds bite.
const (
	prioForm      = iota // the picked screen's parts, types, clients and helpers
	prioEntry            // where people open the screens
	prioClient           // the clients and the hooks on the way to a screen
	prioOther            // other screens sending the request and the pages routed with them
	prioSibling          // sibling APIs' screens nested in the screens
	prioOtherPart        // the other forms' parts and the other screens' entries
	prioDeep             // parts two levels down
)

// FlowPlace is a place of the feature's front end around the chain (a
// location and a name, no code).
type FlowPlace struct {
	Kind   string `json:"kind"` // part | screen | entry | client | type | build | logic | server | branch | reader | text
	Label  string `json:"label"`
	Source string `json:"source"`
	Path   string `json:"path"`
	Line   int    `json:"line,omitempty"`
	Via    string `json:"via,omitempty"` // how it was reached
}

// typePath: a file of types (types/, *.types.ts, *.d.ts).
var typePath = regexp.MustCompile(`(?i)(?:^|/)types?/|\.types?\.[jt]sx?$|\.d\.ts$`)

type aroundFile struct {
	id         int64
	snap, path string
}

type aroundCand struct {
	FlowPlace
	prio  int
	named bool // its file name holds the question's words (or, under focus, its code the subject's columns)
	hits  int  // subject columns its code names (under focus)
	depth int  // template level below the screen it was found at (under focus)
	n     int  // order found
}

type around struct {
	s     searcher
	ctx   context.Context
	snaps map[string]string
	known map[string]bool // snap:path the pack already shows
	cands map[string]*aroundCand
	text  map[int64][]string
	// resource is the route path's words (receipts, waiting): a shared
	// contract named after one is the request's schema
	resource map[string]bool
	// hookDirs are the folders of the hooks wrapping the chain's client
	hookDirs map[string]bool
	// focus: the picked screen is a page the request is sent from through
	// the feature's named steps, found only past the usual hops and roots
	// (screen.far) — a large page doing much
	// else: of its own code only what is named with the question's words
	// is listed (focusKinds), and not the other screens calling the client
	// directly nor the page's other requests
	focus bool
	keep  bool // adding the named steps' own helpers: kept under focus
	// columns are the telling columns of the question's subject table
	// (subjectColumns): under focus a part naming focusColumns of them is
	// the feature's form whatever its name, and one that does not is not
	columns  []string
	curDepth int // template level of the part being added (parts)
}

// focusKinds are the kinds of the picked page's own code a focus keeps only
// when named with the question's words.
var focusKinds = map[string]bool{"part": true, "logic": true, "build": true, "type": true}

// add keeps f as a candidate place; a place found again keeps its best priority.
func (a *around) add(prio int, kind string, f aroundFile, line int, label, via string) {
	key := f.snap + ":" + f.path
	if a.known[key] || filerole.Noise(filerole.Of(f.path)) {
		return
	}
	if c, ok := a.cands[key]; ok {
		if prio < c.prio || (kind == "screen" && c.Kind == "part") {
			// a part sending a sibling request is that request's screen
			c.prio, c.Kind, c.Via = min(prio, c.prio), kind, via
		}
		return
	}
	if label == "" {
		label = filepath.Base(f.path)
	}
	_, w := matchConcepts(a.s.concepts, filepath.Base(f.path))
	hits := 0
	if a.focus && !a.keep && (focusKinds[kind] || prio == prioForm) {
		hits = a.hits(f)
		named := w > 0 && (kind != "part" || len(a.columns) == 0)
		if !named && hits < focusColumns {
			return
		}
		if hits >= focusColumns {
			w = max(w, 1)
		}
	}
	a.cands[key] = &aroundCand{FlowPlace: FlowPlace{Kind: kind, Label: label, Source: sourceOf(a.snaps, f.snap), Path: f.path, Line: line, Via: via}, prio: prio, named: w > 0, hits: hits, depth: a.curDepth, n: len(a.cands)}
}

// places are the candidates by priority then order found, within the bounds.
func (a *around) places() []FlowPlace {
	list := make([]*aroundCand, 0, len(a.cands))
	for _, c := range a.cands {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].prio != list[j].prio {
			return list[i].prio < list[j].prio
		}
		// of one priority the places named with the question's words first
		// (the board's quotation table before its contact panel)
		if list[i].named != list[j].named {
			return list[i].named
		}
		// under focus the subject's parts nearer the page first, then those
		// naming more of its columns
		if list[i].depth != list[j].depth {
			return list[i].depth < list[j].depth
		}
		if list[i].hits != list[j].hits {
			return list[i].hits > list[j].hits
		}
		return list[i].n < list[j].n
	})
	n := map[string]int{}
	var out []FlowPlace
	for _, c := range list {
		limit := aroundCaps[c.Kind]
		if c.Kind == "part" && a.focus && len(a.columns) > 0 {
			limit = focusParts
		}
		if len(out) >= aroundMax || n[c.Kind] >= limit {
			continue
		}
		n[c.Kind]++
		out = append(out, c.FlowPlace)
	}
	return out
}

// hits counts the subject columns f's code names (0 when unreadable).
func (a *around) hits(f aroundFile) int {
	if len(a.columns) == 0 {
		return 0
	}
	l, err := a.lines(f)
	if err != nil {
		return 0
	}
	return columnHits(l, a.columns)
}

func (a *around) lines(f aroundFile) ([]string, error) {
	if l, ok := a.text[f.id]; ok {
		return l, nil
	}
	content, err := evidence.FileContent(a.ctx, a.s.db, f.snap, f.path)
	if errors.Is(err, evidence.ErrNotFound) {
		a.text[f.id] = nil
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	l := strings.Split(content, "\n")
	a.text[f.id] = l
	return l, nil
}

// screenAround lists the places around the chain's screens: callers are
// the http callers of the chain's start (every app), screens the picked
// screen's files (root first, its caller index set), alts the other forms
// sending it, siblings the feature's other write APIs. Files the pack
// already shows (known) are not listed again.
func (s searcher) screenAround(ctx context.Context, snaps map[string]string, route string, callers []flow.Step, screens, alts []*screen, siblings []FlowStart, known map[string]bool, columns []string) ([]FlowPlace, error) {
	if len(screens) == 0 && len(callers) == 0 {
		return nil, nil
	}
	a := &around{s: s, ctx: ctx, snaps: snaps, known: map[string]bool{}, cands: map[string]*aroundCand{}, text: map[int64][]string{}, resource: routeWords(route), columns: columns}
	for k := range known {
		a.known[k] = true
	}
	var form, roots []aroundFile
	tree := map[int64]bool{}
	for _, sc := range screens {
		f := aroundFile{sc.id, sc.snap, sc.path}
		form = append(form, f)
		tree[sc.id] = true
		a.known[sc.snap+":"+sc.path] = true
	}
	roots = append(roots, form[:min(1, len(form))]...)
	for _, sc := range alts {
		roots = append(roots, aroundFile{sc.id, sc.snap, sc.path})
		a.known[sc.snap+":"+sc.path] = true
	}
	a.focus = len(screens) > 0 && screens[0].far
	// the clients and the hooks on the way to the screens they reach, and
	// the feature's named steps the picked screen sends it through
	reached, err := a.climb(prioClient, callers)
	if err != nil {
		return nil, err
	}
	if len(screens) > 0 {
		// the named steps and their helpers stay (overhaulRecordPayload.ts)
		a.keep = true
		for _, h := range screens[0].chain {
			a.add(prioClient, "client", h.aroundFile, h.line, h.name, "sends "+filepath.Base(screens[0].path)+"'s request")
			if err := a.helpers(prioClient, []aroundFile{h.aroundFile}); err != nil {
				return nil, err
			}
		}
		a.keep = false
	}
	// the picked screen's form: its parts, the types and clients it and its
	// request's client import, the modules of the hooks' folders it reads
	// through, the helpers of its folder
	if len(form) > 0 {
		parts, err := a.parts(prioForm, form, tree, true) // the quoted files walk from themselves
		if err != nil {
			return nil, err
		}
		if c := screens[0].caller; c < len(callers) {
			if f, ok := a.callerFile(callers[c]); ok {
				if err := a.typesOf(prioForm, f, true); err != nil {
					return nil, err
				}
			}
		}
		if err := a.typesOf(prioForm, form[0], false); err != nil {
			return nil, err
		}
		if err := a.hookModules(prioForm, form[0]); err != nil {
			return nil, err
		}
		if err := a.httpOf(prioForm, form[0]); err != nil {
			return nil, err
		}
		if err := a.requestHelpers(prioForm, form[0], screens[0].hook); err != nil {
			return nil, err
		}
		if err := a.helpers(prioForm, append(append([]aroundFile{}, form...), parts...)); err != nil {
			return nil, err
		}
		skip := map[string]bool{route: true}
		for _, sb := range siblings {
			_, key, _ := strings.Cut(sb.Start, ":")
			skip[key] = true
		}
		if !a.focus {
			if err := a.calls(prioOther, form, skip); err != nil {
				return nil, err
			}
		}
	}
	// where people open the screens
	if err := a.entries(prioEntry, roots, tree); err != nil {
		return nil, err
	}
	// and the route table and menu registering the page they are drawn on
	if err := a.pages(prioEntry, roots, tree); err != nil {
		return nil, err
	}
	// the other screens sending the request, their parts, entries and the
	// pages routed with them
	isRoot := map[int64]bool{}
	for _, r := range roots {
		isRoot[r.id] = true
	}
	var others []aroundFile
	for _, r := range reached {
		if a.focus {
			break // shortcuts calling the client, not the feature's form
		}
		if !isRoot[r.id] && !tree[r.id] {
			a.add(prioOther, "screen", r, 0, "", "sends the chain's request")
			others = append(others, r)
		}
	}
	if err := a.routedWith(prioOther, others); err != nil {
		return nil, err
	}
	if _, err := a.parts(prioOtherPart, roots[min(1, len(roots)):], tree, true); err != nil {
		return nil, err
	}
	if err := a.entries(prioOtherPart, others, tree); err != nil {
		return nil, err
	}
	// the screens of the feature's other write APIs (edit, refund, delete)
	// nested in the screens: the same panel's modals, not another feature's
	nested := map[int64]bool{}
	if _, err := a.walk(roots, aroundDepth, false, func(_ int, _, k aroundFile, _ *screen) bool { nested[k.id] = true; return true }); err != nil {
		return nil, err
	}
	for _, sb := range siblings {
		cs, err := flow.RouteCallers(ctx, s.db, sb.Start)
		if err != nil {
			return nil, err
		}
		sib, err := a.climbScreens(cs)
		if err != nil {
			return nil, err
		}
		for _, r := range sib {
			if nested[r.id] {
				a.add(prioSibling, "screen", r, 0, "", "sends "+sb.Label)
			}
		}
	}
	return a.places(), nil
}

func (a *around) callerFile(c flow.Step) (aroundFile, bool) {
	snap := a.snaps[c.Source]
	path, _, ok := strings.Cut(c.Sub, ":")
	if snap == "" || !ok {
		return aroundFile{}, false
	}
	id, err := a.s.fileID(a.ctx, snap, path)
	if err != nil || id == 0 {
		return aroundFile{}, false
	}
	return aroundFile{id, snap, path}, true
}

// climb lists each http caller (its function), climbs call_resolved edges
// from it to the screens (screenHops calls) and lists the files on the way
// to a screen: the hooks wrapping the client (a mutation, a composable).
// A hook's imports making http calls are the clients the same flow also
// calls (a check before creating): those of the client's own folder, or all
// when the hook imports few. The screens reached are returned.
func (a *around) climb(prio int, callers []flow.Step) ([]aroundFile, error) {
	var screens []aroundFile
	for _, c := range callers {
		f, ok := a.callerFile(c)
		if !ok {
			continue
		}
		_, at, _ := strings.Cut(c.Sub, ":")
		line, _ := strconv.Atoi(at)
		if isScreenFile(f.path) {
			screens = append(screens, f)
			continue
		}
		sym, err := a.s.symbolIDAt(a.ctx, f.id, line)
		if err != nil {
			return nil, err
		}
		a.add(prio, "client", f, line, a.symbolName(sym), "calls the chain's API")
		if err := a.typesOf(prio, f, true); err != nil {
			return nil, err
		}
		found, hooks, err := a.up(f, sym)
		if err != nil {
			return nil, err
		}
		screens = append(screens, found...)
		for _, h := range hooks {
			if a.hookDirs == nil {
				a.hookDirs = map[string]bool{}
			}
			a.hookDirs[h.snap+":"+filepath.Dir(h.path)] = true
			a.add(prio, "client", h.aroundFile, h.line, h.name, "wraps "+filepath.Base(f.path))
			if err := a.httpImports(prio, h.aroundFile, filepath.Dir(f.path)); err != nil {
				return nil, err
			}
		}
	}
	return screens, nil
}

// climbScreens are the screens the callers' functions reach (nothing listed).
func (a *around) climbScreens(callers []flow.Step) ([]aroundFile, error) {
	var screens []aroundFile
	for _, c := range callers {
		f, ok := a.callerFile(c)
		if !ok {
			continue
		}
		if isScreenFile(f.path) {
			screens = append(screens, f)
			continue
		}
		_, at, _ := strings.Cut(c.Sub, ":")
		line, _ := strconv.Atoi(at)
		sym, err := a.s.symbolIDAt(a.ctx, f.id, line)
		if err != nil {
			return nil, err
		}
		found, _, err := a.up(f, sym)
		if err != nil {
			return nil, err
		}
		screens = append(screens, found...)
	}
	return screens, nil
}

type hookAt struct {
	aroundFile
	line int
	name string
}

// up climbs from sym (in f) to the screen files calling it, and returns
// the non-screen files on the paths reaching one.
func (a *around) up(f aroundFile, sym int64) ([]aroundFile, []hookAt, error) {
	if sym == 0 {
		return nil, nil, nil
	}
	type node struct {
		sym  int64
		path []hookAt // hooks from the client up to this symbol
	}
	frontier := []node{{sym: sym}}
	visited := map[int64]bool{sym: true}
	var screens []aroundFile
	var hooks []hookAt
	onPath := map[int64]bool{}
	seenScreen := map[int64]bool{}
	for hop := 0; hop < screenHops && len(frontier) > 0; hop++ {
		syms := make([]int64, len(frontier))
		bySym := map[int64]node{}
		for i, n := range frontier {
			syms[i] = n.sym
			bySym[n.sym] = n
		}
		ups, err := a.s.callersOfEach(a.ctx, syms)
		if err != nil {
			return nil, nil, err
		}
		frontier = nil
		for _, u := range ups {
			if u.snap != f.snap || filerole.Noise(filerole.Of(u.path)) {
				continue
			}
			from := bySym[u.to]
			if isScreenFile(u.path) {
				if !seenScreen[u.file] {
					seenScreen[u.file] = true
					screens = append(screens, aroundFile{u.file, u.snap, u.path})
				}
				for _, h := range from.path {
					if !onPath[h.id] {
						onPath[h.id] = true
						hooks = append(hooks, h)
					}
				}
				continue
			}
			next := u.symbol
			if next == 0 {
				if next, err = a.s.symbolIDAt(a.ctx, u.file, u.line); err != nil {
					return nil, nil, err
				}
			}
			if next == 0 || visited[next] {
				continue
			}
			visited[next] = true
			path := append(append([]hookAt{}, from.path...), hookAt{aroundFile{u.file, u.snap, u.path}, u.line, a.symbolName(next)})
			frontier = append(frontier, node{sym: next, path: path})
		}
	}
	return screens, hooks, nil
}

type upEdge struct {
	upCall
	to int64 // the symbol called
}

// callersOfEach is callersOf with the symbol each call reaches.
func (s searcher) callersOfEach(ctx context.Context, symbols []int64) ([]upEdge, error) {
	args := make([]any, len(symbols))
	for i, id := range symbols {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT e.from_file, COALESCE(e.from_symbol, 0), COALESCE(e.site_line, 0), f.path, f.snapshot_id, e.to_symbol
		FROM edges e JOIN files f ON f.id = e.from_file
		WHERE `+upCallKinds+` AND e.to_symbol IN (`+placeholders(len(args))+`) AND f.excluded_reason IS NULL
		ORDER BY f.path, e.site_line LIMIT ?`, append(args, screenFanout)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []upEdge
	for rows.Next() {
		var u upEdge
		if err := rows.Scan(&u.file, &u.symbol, &u.line, &u.path, &u.snap, &u.to); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (a *around) symbolName(id int64) string {
	if id == 0 {
		return ""
	}
	var name string
	_ = a.s.db.QueryRowContext(a.ctx, `SELECT name FROM symbols WHERE id = ?`, id).Scan(&name)
	return name
}

// httpImports lists the files hook imports that make http calls: those in
// dir (the chain's client's folder), or all of them when they are few.
func (a *around) httpImports(prio int, hook aroundFile, dir string) error {
	list, err := a.importsOf(hook)
	if err != nil {
		return err
	}
	var apis []aroundFile
	for _, t := range list {
		if !isScreenFile(t.path) && a.makesHTTP(t) {
			apis = append(apis, t)
		}
	}
	for _, t := range apis {
		if len(apis) <= aroundHookAPIs || filepath.Dir(t.path) == dir {
			a.add(prio, "client", t, 0, "", "imported by "+filepath.Base(hook.path))
		}
	}
	return nil
}

// typesOf lists the type files f imports. For an API client (shared), the
// shared contracts (a submodule's request schemas) it and its own types
// file (desk.ts → desk.types.ts) import are listed too.
func (a *around) typesOf(prio int, f aroundFile, shared bool) error {
	list, err := a.importsOf(f)
	if err != nil {
		return err
	}
	if shared {
		if err := a.sharedOf(prio, f); err != nil {
			return err
		}
	}
	stem := strings.TrimSuffix(filepath.Base(f.path), filepath.Ext(f.path))
	for _, t := range list {
		if !typePath.MatchString(t.path) || isScreenFile(t.path) {
			continue
		}
		a.add(prio, "type", t, 0, "", "imported by "+filepath.Base(f.path))
		if shared && strings.HasPrefix(filepath.Base(t.path), stem+".") {
			if err := a.sharedOf(prio, t); err != nil {
				return err
			}
		}
	}
	return nil
}

// sharedOf lists the submodule files f imports (a shared package's contracts).
func (a *around) sharedOf(prio int, f aroundFile) error {
	rows, err := a.s.db.QueryContext(a.ctx, `SELECT DISTINCT t.id, t.path FROM edges e JOIN files t ON t.id = e.to_file
		WHERE e.from_file = ? AND e.kind = 'import' AND t.path LIKE '%submodules/%' AND t.excluded_reason IS NULL ORDER BY t.path`, f.id)
	if err != nil {
		return err
	}
	list, err := scanFiles(rows, f.snap)
	if err != nil {
		return err
	}
	for _, t := range list {
		stem := strings.ToLower(strings.TrimSuffix(filepath.Base(t.path), filepath.Ext(t.path)))
		if !isScreenFile(t.path) && a.resource[stem] {
			a.add(prio, "type", t, 0, "", "shared schema imported by "+filepath.Base(f.path))
		}
	}
	return nil
}

// routeWords are the literal segments of a route label ("POST /v2/receipts" → v2, receipts).
func routeWords(label string) map[string]bool {
	out := map[string]bool{}
	_, path, _ := strings.Cut(label, " ")
	for _, seg := range strings.Split(path, "/") {
		if seg != "" && !strings.HasPrefix(seg, ":") && !strings.HasPrefix(seg, "{") {
			out[strings.ToLower(seg)] = true
		}
	}
	return out
}

// hookModules lists the modules the screen imports from the folders of the
// hooks wrapping the chain's client (the queries next to its mutation).
func (a *around) hookModules(prio int, f aroundFile) error {
	list, err := a.importsOf(f)
	if err != nil {
		return err
	}
	for _, t := range list {
		if a.hookDirs[t.snap+":"+filepath.Dir(t.path)] && !isScreenFile(t.path) && !typePath.MatchString(t.path) {
			a.add(prio, "client", t, 0, "", "hooks the screen reads through")
		}
	}
	return nil
}

// httpOf lists the http clients f imports itself.
func (a *around) httpOf(prio int, f aroundFile) error {
	list, err := a.importsOf(f)
	if err != nil {
		return err
	}
	for _, t := range list {
		if !isScreenFile(t.path) && !typePath.MatchString(t.path) && a.makesHTTP(t) {
			a.add(prio, "client", t, 0, "", "imported by "+filepath.Base(f.path))
		}
	}
	return nil
}

// helpers lists the files the form's files import from their own folder
// (or below it) that are neither screens, types nor http clients and that
// few files share: the defaults, validation and payload shaping of the form.
func (a *around) helpers(prio int, files []aroundFile) error {
	for _, f := range files {
		list, err := a.importsOf(f)
		if err != nil {
			return err
		}
		dir := filepath.Dir(f.path) + "/"
		for _, t := range list {
			if isScreenFile(t.path) || typePath.MatchString(t.path) || !strings.HasPrefix(t.path, dir) || a.makesHTTP(t) {
				continue
			}
			users, err := a.importers(t, []string{"static", "dynamic"})
			if err != nil {
				return err
			}
			if len(users) <= aroundUsers {
				a.add(prio, "logic", t, 0, "", "imported by "+filepath.Base(f.path))
			}
		}
	}
	return nil
}

// requestHelpers lists, apart from the folder's other helpers, the modules the
// screen's request is built from: those whose names (imported, or bound
// from calling one: const { getPayload } = useX()) the code sending the
// request uses, and those the screen's form maps its fields to (name:
// NAME_RULE, phone: PHONE_RULE — two fields or more of one object mapped to
// one module's names). A module mapping fields is listed wherever it sits
// and however many files share it; one shaping the body only when it is the
// screen's own (its folder or few users), as helpers are.
func (a *around) requestHelpers(prio int, f aroundFile, hook int) error {
	lines, err := a.lines(f)
	if err != nil || len(lines) == 0 {
		return err
	}
	list, err := a.importsOf(f)
	if err != nil {
		return err
	}
	byName := map[string]aroundFile{}
	for _, im := range importNames(strings.Join(lines, "\n")) {
		for _, t := range list {
			if specIs(im.spec, t.path) {
				for _, n := range im.names {
					byName[n] = t
				}
				break
			}
		}
	}
	if len(byName) == 0 {
		return nil
	}
	usable := func(t aroundFile) bool {
		return !isScreenFile(t.path) && !typePath.MatchString(t.path) && !a.makesHTTP(t)
	}
	for _, r := range fieldRules(lines, byName) {
		if usable(r.mod) {
			a.add(prio, "build", r.mod, r.line, "", "field rules of the form: "+strings.Join(r.fields, ", "))
		}
	}
	dir := filepath.Dir(f.path) + "/"
	for _, sh := range shapers(lines, hook, byName) {
		t := byName[sh.name]
		if !usable(t) {
			continue
		}
		if !strings.HasPrefix(t.path, dir) {
			users, err := a.importers(t, []string{"static", "dynamic"})
			if err != nil {
				return err
			}
			if len(users) > aroundUsers {
				continue
			}
		}
		a.add(prio, "build", t, 0, "", "shapes the request: "+sh.shown)
	}
	return nil
}

type importStmt struct {
	spec  string
	names []string
}

var (
	importStmtRe = regexp.MustCompile(`(?s)\bimport\s+(?:type\s+)?([^;'"]*?)\s+from\s+['"]([^'"]+)['"]`)
	identRe      = regexp.MustCompile(`[\p{L}_$][\p{L}\p{N}_$]*`)
)

// importNames are the import statements of text with the local names they bind.
func importNames(text string) []importStmt {
	var out []importStmt
	for _, m := range importStmtRe.FindAllStringSubmatch(text, -1) {
		var names []string
		clause := strings.TrimSpace(m[1])
		if i := strings.Index(clause, "{"); i >= 0 {
			if d := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(clause[:i]), ",")); isIdent(d) {
				names = append(names, d)
			}
			body := clause[i+1:]
			if j := strings.Index(body, "}"); j >= 0 {
				body = body[:j]
			}
			for _, part := range strings.Split(body, ",") {
				part = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), "type "))
				if _, as, ok := strings.Cut(part, " as "); ok {
					part = strings.TrimSpace(as)
				}
				if isIdent(part) {
					names = append(names, part)
				}
			}
		} else if ns, ok := strings.CutPrefix(clause, "* as "); ok && isIdent(strings.TrimSpace(ns)) {
			names = append(names, strings.TrimSpace(ns))
		} else if isIdent(clause) {
			names = append(names, clause)
		}
		out = append(out, importStmt{spec: m[2], names: names})
	}
	return out
}

func isIdent(s string) bool { return s != "" && s != "type" && identRe.FindString(s) == s }

// specIs: the import specifier names path (an alias or relative prefix
// dropped, the extension or an index file left out).
func specIs(spec, path string) bool {
	rest := spec
	for {
		trimmed := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(rest, "./"), "../"), "@/"), "~/")
		if trimmed == rest {
			break
		}
		rest = trimmed
	}
	if rest == "" {
		return false
	}
	stem := strings.TrimSuffix(path, filepath.Ext(path))
	return stem == rest || strings.HasSuffix(stem, "/"+rest) || strings.HasSuffix(stem, "/"+rest+"/index")
}

type fieldRule struct {
	mod    aroundFile
	line   int
	fields []string
}

// fieldProp is an object property set to a bare name (name: NAME_RULE,).
var fieldProp = regexp.MustCompile(`^\s*([\p{L}_$][\p{L}\p{N}_$]*)\s*:\s*([\p{L}_$][\p{L}\p{N}_$]*)\s*,?\s*$`)

// fieldRules are the modules two properties or more of one object (a run
// of property lines) are set to the imported names of.
func fieldRules(lines []string, byName map[string]aroundFile) []fieldRule {
	var out []fieldRule
	seen := map[int64]bool{}
	flush := func(run [][2]string, at int) {
		byMod := map[int64][]string{}
		mods := map[int64]aroundFile{}
		var order []int64
		for _, kv := range run {
			t, ok := byName[kv[1]]
			if !ok || kv[0] == kv[1] {
				continue
			}
			if _, ok := byMod[t.id]; !ok {
				order = append(order, t.id)
			}
			byMod[t.id] = append(byMod[t.id], kv[0])
			mods[t.id] = t
		}
		for _, id := range order {
			if len(byMod[id]) >= 2 && !seen[id] {
				seen[id] = true
				out = append(out, fieldRule{mod: mods[id], line: at, fields: byMod[id]})
			}
		}
	}
	var run [][2]string
	start := 0
	for i, l := range lines {
		if m := fieldProp.FindStringSubmatch(l); m != nil {
			if len(run) == 0 {
				start = i + 1
			}
			run = append(run, [2]string{m[1], m[2]})
			continue
		}
		if len(run) > 0 {
			flush(run, start)
			run = nil
		}
	}
	if len(run) > 0 {
		flush(run, start)
	}
	return out
}

type shaper struct{ name, shown string }

// shapers are the imported names (of byName) the code building the request
// uses, directly or through a name bound from calling one (shown). The
// sender is a name the declaration at the hook line binds (const {
// mutateAsync: send } = useX()); the code building the request is each
// declaration calling it (or a method of it), up to the call.
func shapers(lines []string, hook int, byName map[string]aroundFile) []shaper {
	if hook <= 0 || hook > len(lines) {
		return nil
	}
	decls := declBlocks(lines)
	at := -1
	for i, d := range decls {
		if d.start <= hook-1 && hook-1 <= d.end {
			at = i
		}
	}
	if at < 0 {
		return nil
	}
	senders := boundNames(strings.Join(lines[decls[at].start:decls[at].end+1], "\n"))
	if len(senders) == 0 {
		return nil
	}
	sends := regexp.MustCompile(`(?:^|[^\p{L}\p{N}_$.])(?:` + quoteAll(senders) + `)\s*(?:\(|\.\s*[\p{L}_$][\p{L}\p{N}_$]*\s*\()`)
	used := map[string]bool{}
	for i, d := range decls {
		if i == at {
			continue
		}
		// the code before the send builds what is sent
		send := -1
		for j := d.start; j <= d.end && send < 0; j++ {
			if sends.MatchString(lines[j]) {
				send = j
			}
		}
		if send < 0 {
			continue
		}
		for _, l := range lines[d.start : send+1] {
			for _, w := range identRe.FindAllString(l, -1) {
				used[w] = true
			}
		}
	}
	// a name bound from calling an imported one stands for it
	via := map[string]string{}
	for _, d := range decls {
		text := strings.Join(lines[d.start:d.end+1], "\n")
		_, rhs, ok := strings.Cut(text, "=")
		if !ok {
			continue
		}
		rhs = strings.TrimSpace(rhs)
		callee := identRe.FindString(rhs)
		if _, ok := byName[callee]; !ok || !strings.HasPrefix(rhs, callee+"(") {
			continue
		}
		for _, n := range boundNames(text) {
			if _, taken := via[n]; !taken {
				via[n] = callee
			}
		}
	}
	for _, n := range senders {
		delete(used, n) // the hook sending it, not what is sent
	}
	var out []shaper
	seen := map[int64]bool{}
	for _, n := range sortedKeys(used) {
		name := n
		if _, ok := byName[n]; !ok {
			if name, ok = via[n]; !ok {
				continue
			}
		}
		if t := byName[name]; !seen[t.id] {
			seen[t.id] = true
			out = append(out, shaper{name, n})
		}
	}
	return out
}

type declBlock struct{ start, end int }

// declStart opens a declaration, destructuring ones too (const { a } = …).
var declStart = regexp.MustCompile(`^(\s*)(?:export\s+)?(?:const|let|var|(?:async\s+)?function)\s+[\p{L}_${\[]`)

// declBlocks are the declarations of lines (const x = …, const { a } = …,
// function f(…)), each to the line before the next one indented as much or less.
func declBlocks(lines []string) []declBlock {
	var out []declBlock
	for i, l := range lines {
		m := declStart.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		end := i
		for j := i + 1; j < len(lines); j++ {
			if n := declStart.FindStringSubmatch(lines[j]); n != nil && len(n[1]) <= len(m[1]) {
				break
			}
			if strings.TrimSpace(lines[j]) != "" {
				end = j
			}
		}
		out = append(out, declBlock{i, end})
	}
	return out
}

var declHead = regexp.MustCompile(`^\s*(?:export\s+)?(?:const|let|var)\s+`)

// boundNames are the names a declaration's left side binds, up to its first
// '=' (const { a, b: c } = … binds a and c; const x = … binds x).
func boundNames(text string) []string {
	lhs, _, ok := strings.Cut(text, "=")
	if !ok || !declHead.MatchString(lhs) {
		return nil
	}
	lhs = declHead.ReplaceAllString(lhs, "")
	if !strings.ContainsAny(lhs, "{[") {
		if n := identRe.FindString(lhs); n != "" {
			return []string{n}
		}
		return nil
	}
	var out []string
	for _, loc := range identRe.FindAllStringIndex(lhs, -1) {
		if strings.HasPrefix(strings.TrimLeft(lhs[loc[1]:], " \t\n"), ":") {
			continue // a property key, renamed
		}
		out = append(out, lhs[loc[0]:loc[1]])
	}
	return out
}

func quoteAll(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = regexp.QuoteMeta(n)
	}
	return strings.Join(q, "|")
}

func (a *around) makesHTTP(f aroundFile) bool {
	var one int
	err := a.s.db.QueryRowContext(a.ctx, `SELECT 1 FROM http_calls WHERE file_id = ? AND test = 0 LIMIT 1`, f.id).Scan(&one)
	return err == nil
}

// importsOf are the files f imports (static or dynamic), not submodules'.
func (a *around) importsOf(f aroundFile) ([]aroundFile, error) {
	rows, err := a.s.db.QueryContext(a.ctx, `SELECT DISTINCT t.id, t.path FROM edges e JOIN files t ON t.id = e.to_file
		WHERE e.from_file = ? AND e.kind = 'import' AND COALESCE(json_extract(e.detail_json, '$.form'), 'static') IN ('static', 'dynamic')
		AND t.excluded_reason IS NULL ORDER BY t.path`, f.id)
	if err != nil {
		return nil, err
	}
	list, err := scanFiles(rows, f.snap)
	if err != nil {
		return nil, err
	}
	out := list[:0]
	for _, t := range list {
		if t.id != f.id && !strings.Contains(t.path, "node_modules/") && !strings.Contains(t.path, "submodules/") {
			out = append(out, t)
		}
	}
	return out, nil
}

// importers are the files importing f in the forms given, tests left out.
func (a *around) importers(f aroundFile, forms []string) ([]aroundFile, error) {
	args := []any{f.id}
	for _, x := range forms {
		args = append(args, x)
	}
	rows, err := a.s.db.QueryContext(a.ctx, `SELECT DISTINCT s.id, s.path FROM edges e JOIN files s ON s.id = e.from_file
		WHERE e.to_file = ? AND e.kind = 'import' AND COALESCE(json_extract(e.detail_json, '$.form'), 'static') IN (`+placeholders(len(forms))+`)
		AND s.excluded_reason IS NULL ORDER BY s.path`, args...)
	if err != nil {
		return nil, err
	}
	list, err := scanFiles(rows, f.snap)
	if err != nil {
		return nil, err
	}
	out := list[:0]
	for _, u := range list {
		if !filerole.Noise(filerole.Of(u.path)) && u.id != f.id {
			out = append(out, u)
		}
	}
	return out, nil
}

type fileRows interface {
	Next() bool
	Scan(...any) error
	Close() error
	Err() error
}

func scanFiles(rows fileRows, snap string) ([]aroundFile, error) {
	defer rows.Close()
	var out []aroundFile
	for rows.Next() {
		f := aroundFile{snap: snap}
		if err := rows.Scan(&f.id, &f.path); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// walk visits the screens' template descendants breadth first (depth
// levels; widgets only when asked); keep says whether a kid is walked below.
func (a *around) walk(roots []aroundFile, depth int, widgets bool, keep func(depth int, parent, kid aroundFile, k *screen) bool) ([]aroundFile, error) {
	var out []aroundFile
	level := roots
	done := map[int64]bool{}
	for _, r := range roots {
		done[r.id] = true
	}
	for d := 0; d < depth && len(level) > 0; d++ {
		var next []aroundFile
		for _, p := range level {
			lines, err := a.lines(p)
			if err != nil {
				return nil, err
			}
			kids, err := a.s.templateKids(a.ctx, &screen{id: p.id, snap: p.snap, path: p.path, lines: lines}, widgets)
			if err != nil {
				return nil, err
			}
			for _, k := range kids {
				if done[k.id] {
					continue
				}
				done[k.id] = true
				kf := aroundFile{k.id, k.snap, k.path}
				if keep(d, p, kf, k) {
					next = append(next, kf)
					out = append(out, kf)
				}
			}
		}
		level = next
	}
	return out, nil
}

// parts lists the screens' nested parts that take a value people enter (a
// v-model of their own or one their parent binds) and returns them.
func (a *around) parts(prio int, roots []aroundFile, tree map[int64]bool, list bool) ([]aroundFile, error) {
	var ferr error
	depth, widgets := aroundDepth, false
	if a.focus && len(a.columns) > 0 {
		depth, widgets = aroundDepth+focusDepth, true
	}
	out, err := a.walk(roots, depth, widgets, func(depth int, p, kf aroundFile, k *screen) bool {
		kl, err := a.lines(kf)
		if err != nil {
			ferr = err
			return false
		}
		pl, err := a.lines(p)
		if err != nil {
			ferr = err
			return false
		}
		if a.focus && len(a.columns) > 0 && columnHits(kl, a.columns) >= focusColumns {
			// under focus a part naming the subject's columns is the
			// form at any level (the row's 일투·일수 editor), walked on
			if list && !tree[kf.id] {
				// a widget naming them is the form's shared editor (the
				// rows' 일투·일수 editor): listed as near as the page's own parts
				a.curDepth = depth
				if k.wide {
					a.curDepth = 0
				}
				a.add(prio, "part", kf, 0, "", "part of "+filepath.Base(p.path))
				a.curDepth = 0
			}
			return !k.wide // a widget's insides are its own, not the form's
		}
		if depth >= aroundDepth || k.wide || k.vmods == 0 && !takesInput(kl) && valueEvents(pl, k.tag) == 0 {
			return false
		}
		if list && !tree[kf.id] {
			at := prio
			if depth > 0 {
				at = prioDeep
			}
			a.add(at, "part", kf, 0, "", "part of "+filepath.Base(p.path))
		}
		return true
	})
	if ferr != nil {
		return nil, ferr
	}
	return out, err
}

// valueEvents counts the handlers lines bind on the elements of tag for
// events carrying a value up (@select, @update:x, @change), not ones only
// closing or showing it.
func valueEvents(lines []string, tag string) int {
	if tag == "" {
		return 0
	}
	open := regexp.MustCompile(`<` + regexp.QuoteMeta(tag) + `(?:\s|/?>|$)`)
	n := 0
	for i := 0; i < len(lines); i++ {
		if !open.MatchString(lines[i]) {
			continue
		}
		for j := i; j < len(lines) && j < i+30; j++ {
			for _, m := range vEvent.FindAllStringSubmatch(lines[j], -1) {
				if !noiseEvent.MatchString(m[1]) && !closeEvent.MatchString(m[1]) {
					n++
				}
			}
			if tagCloses(lines[j]) {
				break
			}
		}
	}
	return n
}

// closeEvent names an event only closing, opening or cancelling a part.
var closeEvent = regexp.MustCompile(`(?i)^(?:close|closed|open|opened|cancel|dismiss|toggle|back|update:(?:open|visible|show|shown|expanded|modelValue)?)$`)

// takesInput: the component's template binds a value people enter (v-model
// not naming whether something shows) or it declares a model of its own.
func takesInput(lines []string) bool {
	for _, l := range lines {
		if defineModelL.MatchString(l) {
			return true
		}
		for _, m := range vModelArg.FindAllStringSubmatch(l, -1) {
			if !shownOnly.MatchString(m[1]) && !shownOnly.MatchString(m[2]) {
				return true
			}
		}
	}
	return false
}

// entries lists the files using each screen (template, import or a lazy
// import), pages first. A screen wrapped by a part a dispatcher shows under
// a key (v-if="actions.has('접수')") is opened by whatever sets that key
// (keyOpeners).
func (a *around) entries(prio int, roots []aroundFile, tree map[int64]bool) error {
	var wrappers []aroundFile
	for _, r := range roots {
		users, err := a.importers(r, []string{"template", "static", "dynamic"})
		if err != nil {
			return err
		}
		sort.SliceStable(users, func(i, j int) bool { return pageDir(users[i].path) && !pageDir(users[j].path) })
		for _, u := range users {
			if tree[u.id] {
				continue
			}
			a.add(prio, "entry", u, 0, "", "uses "+filepath.Base(r.path))
			if isScreenFile(u.path) {
				wrappers = append(wrappers, u)
			}
		}
	}
	for _, w := range wrappers {
		if err := a.keyOpeners(prio, w); err != nil {
			return err
		}
	}
	return nil
}

// routedWith lists, for each screen, the screens of its folder that a file
// of another folder using it also imports when it imports several of them
// (a navigator listing a flow's pages, not a part using its neighbours).
func (a *around) routedWith(prio int, screens []aroundFile) error {
	for _, p := range screens {
		users, err := a.importers(p, []string{"static", "dynamic"})
		if err != nil {
			return err
		}
		dir := filepath.Dir(p.path)
		for _, u := range users {
			if filepath.Dir(u.path) == dir {
				continue
			}
			list, err := a.importsOf(u)
			if err != nil {
				return err
			}
			var same []aroundFile
			for _, t := range list {
				if isScreenFile(t.path) && filepath.Dir(t.path) == dir && t.id != p.id {
					same = append(same, t)
				}
			}
			if len(same)+1 < aroundRouted {
				continue
			}
			for _, t := range same {
				a.add(prio, "screen", t, 0, "", "routed with "+filepath.Base(p.path))
			}
		}
	}
	return nil
}

// keyOpeners follows a wrapper shown by key in a dispatcher to the code
// setting the key: the composable some hosts of the dispatcher call holding
// the key as a value, the files using the function setting it, and the
// files using the names those pass it on as (createX: openX).
func (a *around) keyOpeners(prio int, w aroundFile) error {
	dispatchers, err := a.tagUsers(w)
	if err != nil {
		return err
	}
	for _, d := range dispatchers {
		lines, err := a.lines(d.aroundFile)
		if err != nil {
			return err
		}
		keys := shownByKeys(lines, d.tag)
		if len(keys) == 0 {
			continue
		}
		hosts, err := a.importers(d.aroundFile, []string{"template"})
		if err != nil || len(hosts) == 0 {
			return err
		}
		comps, err := a.calledByMany(hosts)
		if err != nil {
			return err
		}
		for _, c := range comps {
			cl, err := a.lines(c)
			if err != nil {
				return err
			}
			names := keySetters(cl, keys)
			if len(names) == 0 {
				continue
			}
			a.add(prio, "entry", c, 0, "", "opens the panel by key '"+keys[0]+"'")
			if err := a.nameUsers(prio, c, names); err != nil {
				return err
			}
		}
	}
	return nil
}

type tagged struct {
	aroundFile
	tag string
}

// tagUsers are the files whose template uses f, with the tag they write.
func (a *around) tagUsers(f aroundFile) ([]tagged, error) {
	rows, err := a.s.db.QueryContext(a.ctx, `SELECT DISTINCT s.id, s.path, COALESCE(json_extract(e.detail_json, '$.tag'), '') FROM edges e JOIN files s ON s.id = e.from_file
		WHERE e.to_file = ? AND e.kind = 'import' AND json_extract(e.detail_json, '$.form') = 'template' AND s.excluded_reason IS NULL ORDER BY s.path`, f.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tagged
	for rows.Next() {
		t := tagged{aroundFile: aroundFile{snap: f.snap}}
		if err := rows.Scan(&t.id, &t.path, &t.tag); err != nil {
			return nil, err
		}
		if t.tag != "" && !filerole.Noise(filerole.Of(t.path)) {
			out = append(out, t)
		}
	}
	return out, rows.Err()
}

var (
	condAttr  = regexp.MustCompile(`(?:^|\s)v-(?:if|else-if|show)\s*=\s*"([^"]*)"`)
	quotedLit = regexp.MustCompile(`'([^'\n]{1,40})'`)
)

// shownByKeys are the string literals of the condition an element of tag
// shows under (on its own line or the few lines above it).
func shownByKeys(lines []string, tag string) []string {
	open := regexp.MustCompile(`<` + regexp.QuoteMeta(tag) + `(?:\s|/?>|$)`)
	var keys []string
	seen := map[string]bool{}
	for i, l := range lines {
		if !open.MatchString(l) {
			continue
		}
		for j := i; j >= max(0, i-aroundKeyLines); j-- {
			m := condAttr.FindStringSubmatch(lines[j])
			if m == nil {
				continue
			}
			for _, k := range quotedLit.FindAllStringSubmatch(m[1], -1) {
				if !seen[k[1]] {
					seen[k[1]] = true
					keys = append(keys, k[1])
				}
			}
			break
		}
	}
	return keys
}

// calledByMany are the non-screen files the hosts call into, called by two
// hosts at least, the most called first.
func (a *around) calledByMany(hosts []aroundFile) ([]aroundFile, error) {
	args := make([]any, len(hosts))
	for i, h := range hosts {
		args[i] = h.id
	}
	rows, err := a.s.db.QueryContext(a.ctx, `SELECT f.id, f.path FROM edges e JOIN symbols y ON y.id = e.to_symbol JOIN files f ON f.id = y.file_id
		WHERE e.kind = 'call_resolved' AND e.from_file IN (`+placeholders(len(args))+`) AND f.excluded_reason IS NULL
		GROUP BY f.id HAVING COUNT(DISTINCT e.from_file) >= 2 ORDER BY COUNT(DISTINCT e.from_file) DESC, f.id LIMIT 12`, args...)
	if err != nil {
		return nil, err
	}
	list, err := scanFiles(rows, hosts[0].snap)
	if err != nil {
		return nil, err
	}
	out := list[:0]
	for _, f := range list {
		if !isScreenFile(f.path) && !strings.Contains(f.path, "node_modules/") {
			out = append(out, f)
		}
	}
	return out, nil
}

var declLine = regexp.MustCompile(`^(\s*)(?:export\s+)?(?:const|let|var|(?:async\s+)?function)\s+([\p{L}_$][\p{L}\p{N}_$]*)`)

// keySetters are the names declared in lines whose body holds one of keys
// as a value (panel: '접수'), and the names whose body calls those (one
// level: the wrapper people call).
func keySetters(lines []string, keys []string) []string {
	type decl struct {
		name       string
		start, end int
	}
	var decls []decl
	for i, l := range lines {
		m := declLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		end := i
		for j := i + 1; j < len(lines); j++ {
			if n := declLine.FindStringSubmatch(lines[j]); n != nil && len(n[1]) <= len(m[1]) {
				break
			}
			if strings.TrimSpace(lines[j]) != "" {
				end = j
			}
		}
		decls = append(decls, decl{m[2], i, end})
	}
	var keyVal []*regexp.Regexp
	for _, k := range keys {
		keyVal = append(keyVal, regexp.MustCompile(`[:=]\s*['"]`+regexp.QuoteMeta(k)+`['"]`))
	}
	holds := func(d decl, match func(string) bool) bool {
		for i := d.start; i <= d.end; i++ {
			if match(lines[i]) {
				return true
			}
		}
		return false
	}
	isKey := func(l string) bool {
		for _, r := range keyVal {
			if r.MatchString(l) {
				return true
			}
		}
		return false
	}
	set := map[string]bool{}
	var names []string
	for _, d := range decls {
		if d.end-d.start <= aroundSetter && !set[d.name] && holds(d, isKey) {
			set[d.name] = true
			names = append(names, d.name)
		}
	}
	for _, n := range append([]string{}, names...) {
		call := regexp.MustCompile(`(?:^|[^\p{L}\p{N}_$.])` + regexp.QuoteMeta(n) + `\s*\(`)
		for _, d := range decls {
			if !set[d.name] && d.end-d.start <= aroundSetter && holds(d, call.MatchString) {
				set[d.name] = true
				names = append(names, d.name)
			}
		}
	}
	return names
}

// aliasOf is an object property passing a name on under another (createX: openX,).
var aliasOf = regexp.MustCompile(`([\p{L}_$][\p{L}\p{N}_$]*)\s*:\s*([\p{L}_$][\p{L}\p{N}_$]*)\s*,?\s*}?\s*$`)

// nameUsers lists the files importing or calling into c that use one of
// names, then the files using the names those pass one on as.
func (a *around) nameUsers(prio int, c aroundFile, names []string) error {
	rows, err := a.s.db.QueryContext(a.ctx, `SELECT DISTINCT f.id, f.path FROM edges e JOIN files f ON f.id = e.from_file
		WHERE ((e.to_file = ? AND e.kind = 'import') OR (e.kind = 'call_resolved' AND e.to_symbol IN (SELECT id FROM symbols WHERE file_id = ?)))
		AND f.excluded_reason IS NULL ORDER BY f.path`, c.id, c.id)
	if err != nil {
		return err
	}
	users, err := scanFiles(rows, c.snap)
	if err != nil {
		return err
	}
	word := namesWord(names)
	var aliases []string
	aliasSeen := map[string]bool{}
	for _, u := range users {
		if u.id == c.id || filerole.Noise(filerole.Of(u.path)) {
			continue
		}
		lines, err := a.lines(u)
		if err != nil {
			return err
		}
		used, n := false, 0
		for _, l := range lines {
			if !word.MatchString(l) {
				continue
			}
			used = true
			if m := aliasOf.FindStringSubmatch(l); m != nil && n < aroundAliasMax && !aliasSeen[m[1]] && word.MatchString(" "+m[2]+" ") && !word.MatchString(" "+m[1]+" ") {
				aliasSeen[m[1]] = true
				aliases = append(aliases, m[1])
				n++
			}
		}
		if used {
			a.add(prio, "entry", u, 0, "", "calls "+filepath.Base(c.path))
		}
	}
	for _, al := range aliases {
		if err := a.aliasUsers(prio, c.snap, al); err != nil {
			return err
		}
	}
	return nil
}

func namesWord(names []string) *regexp.Regexp {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = regexp.QuoteMeta(n)
	}
	return regexp.MustCompile(`(?:^|[^\p{L}\p{N}_$])(?:` + strings.Join(q, "|") + `)(?:[^\p{L}\p{N}_$]|$)`)
}

// aliasUsers lists the files of the snapshot whose code uses name (full-text index).
func (a *around) aliasUsers(prio int, snap, name string) error {
	if len([]rune(name)) < 3 {
		return nil // the trigram index needs three characters
	}
	rows, err := a.s.db.QueryContext(a.ctx, `SELECT f.id, f.path FROM files f
		WHERE f.id IN (SELECT rowid FROM code_fts WHERE code_fts MATCH ?) AND f.snapshot_id = ? AND f.excluded_reason IS NULL ORDER BY f.path LIMIT 60`,
		`"`+strings.ReplaceAll(name, `"`, `""`)+`"`, snap)
	if err != nil {
		return err
	}
	list, err := scanFiles(rows, snap)
	if err != nil {
		return err
	}
	word := namesWord([]string{name})
	for _, f := range list {
		if filerole.Noise(filerole.Of(f.path)) {
			continue
		}
		lines, err := a.lines(f)
		if err != nil {
			return err
		}
		for _, l := range lines {
			if word.MatchString(l) {
				a.add(prio, "entry", f, 0, "", "uses "+name)
				break
			}
		}
	}
	return nil
}

var aroundHeads = []struct{ kind, head string }{
	{"part", "Parts nested in the screens above where values are entered"},
	{"screen", "Other screens of the feature (sending the same request, routed with those, or a sibling request's modal)"},
	{"entry", "Where people open the screens (files using them, or calling the function that opens their panel)"},
	{"client", "API clients and the hooks wrapping them (every app calling the chain's API)"},
	{"build", "Helpers the request is built from (the rules the form maps its fields to, the parts of the body sent)"},
	{"logic", "Helpers the screens import (defaults, validation, payload shaping)"},
	{"type", "Type files of the request, the screen and the stored rows (the types and codes the save imports)"},
	{"server", "Server files of the other requests the screens send (lookups and checks behind their fields)"},
	{"branch", "Another API storing a part of the question the chain above leaves out (its route, the screen sending it, the page opening that screen, the form's state)"},
	{"reader", "Code reading the stored rows back (other code reading most of the subject table's columns: lookups, claims, documents)"},
	{"text", "Files whose screen texts and comments say the question's words (found by text, not by calls: some only share words)"},
}

// writeAround lists the places by kind, one line each (source:path:line, name, how reached).
func writeAround(b *strings.Builder, places []FlowPlace) {
	for _, h := range aroundHeads {
		first := true
		for _, p := range places {
			if p.Kind != h.kind {
				continue
			}
			if first {
				b.WriteString(h.head + " — places only, no code; name them where they matter, do not guess what they do:\n")
				first = false
			}
			b.WriteString("- " + p.Source + ":" + p.Path)
			if p.Line > 0 {
				b.WriteString(":" + strconv.Itoa(p.Line))
			}
			if p.Label != filepath.Base(p.Path) {
				b.WriteString(" " + p.Label)
			}
			if p.Via != "" {
				b.WriteString(" (" + p.Via + ")")
			}
			b.WriteString("\n")
		}
	}
}
