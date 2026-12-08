package flow

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/forgen-team/atlas/internal/i18n"
)

// Limits of the area flow.
const (
	stageItems = 30 // items shown per stage ("+k개" past it)
	screenHops = 3  // calls followed from a screen file to its http calls
	tableHops  = 2  // calls followed from a handler function to table use
	reachCap   = 400
)

// Stage keys, left to right.
const (
	StageScreen  = "screen"
	StageClient  = "client" // FE API modules: front-end files that make http calls but are not screens
	StageRoute   = "route"
	StageHandler = "handler"
	StageTable   = "table"
)

// stageLabel is an area flow stage's name in the current language.
func stageLabel(key string) string { return i18n.T("srv.flow.stage." + key) }

// AreaFlow is the flow of one area candidate: its screens → the FE API
// modules they call through → the routes they call or the area serves → the functions handling them →
// the tables those use, with policy cards and owners per stage.
type AreaFlow struct {
	Area     AreaRef     `json:"area"`
	Stages   []Stage     `json:"stages"`
	Edges    []StageEdge `json:"edges"`
	Policies int         `json:"policies"` // distinct policy cards of the area's components and items
	// PoliciesConfirmed of Policies were confirmed by a person (the rest are candidates).
	PoliciesConfirmed int      `json:"policiesConfirmed"`
	Owners            []string `json:"owners"`
	// CardIDs are the Policies cards, sorted (the area's rule list reads them).
	CardIDs []string `json:"-"`
}

type Stage struct {
	Key      string      `json:"key"`
	Label    string      `json:"label"`
	Total    int         `json:"total"`
	Items    []StageItem `json:"items"`
	More     int         `json:"more"` // items past the limit; edges to them go to "<key>:more"
	Policies int         `json:"policies"`
	Owners   []string    `json:"owners"`
}

type StageItem struct {
	ID        string `json:"id"` // f<file> | r<route> | s<symbol> | t<source>:<table>
	Label     string `json:"label"`
	Sub       string `json:"sub,omitempty"`
	Source    string `json:"source"`
	InArea    bool   `json:"inArea"`
	Policies  int    `json:"policies"`
	Count     int    `json:"count"` // edges in and out
	ByName    bool   `json:"byName,omitempty"`
	Trace     string `json:"trace,omitempty"`
	Component string `json:"component,omitempty"`
	Impact    string `json:"impact,omitempty"` // impact target "<source>:<path>"
}

type StageEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Count int    `json:"count"`
}

type areaBuilder struct {
	ix     *index
	pol    policies
	inArea map[string]bool // component ids
	items  map[string]*itemAcc
	edges  map[[2]string]int
}

type itemAcc struct {
	StageItem
	stage string
	comp  string
	cards cardSet
}

// Area builds the flow of one area candidate.
func Area(ctx context.Context, db *sql.DB, id string) (AreaFlow, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return AreaFlow{}, err
	}
	a := ix.areas[id]
	if a == nil {
		return AreaFlow{}, fmt.Errorf("area %s: %w", id, ErrNotFound)
	}
	pol, err := loadPolicies(ctx, db)
	if err != nil {
		return AreaFlow{}, err
	}
	b := &areaBuilder{ix: ix, pol: pol, inArea: map[string]bool{}, items: map[string]*itemAcc{}, edges: map[[2]string]int{}}
	for _, c := range a.comps {
		b.inArea[c] = true
	}
	routes := b.screensAndRoutes()
	fns, err := b.handlers(ctx, db, routes)
	if err != nil {
		return AreaFlow{}, err
	}
	b.tables(fns)
	out := b.result()
	out.Area = AreaRef{ID: a.id, Name: a.name, Confirmed: a.confirmed, Components: len(a.comps), Files: a.files, Band: a.band}
	all, weights := cardSet{}, map[string]int{}
	for _, c := range a.comps {
		all.add(pol.byComp[c])
		ix.addOwners(weights, c, ix.comps[c].files)
	}
	for _, it := range b.items {
		for card := range it.cards {
			all[card] = true
		}
	}
	out.Policies, out.PoliciesConfirmed, out.CardIDs = len(all), b.pol.confirmedIn(all), sortedKeys(all)
	out.Owners = topOwners(weights, 3)
	return out, nil
}

func (b *areaBuilder) item(stage, id string, fill func(*itemAcc)) *itemAcc {
	it := b.items[id]
	if it == nil {
		it = &itemAcc{StageItem: StageItem{ID: id}, stage: stage, cards: cardSet{}}
		fill(it)
		b.items[id] = it
	}
	return it
}

func (b *areaBuilder) link(from, to *itemAcc) {
	b.edges[[2]string{from.ID, to.ID}]++
	from.Count++
	to.Count++
}

func (b *areaBuilder) fileItem(stage string, f *file) *itemAcc {
	return b.item(stage, fmt.Sprintf("f%d", f.id), func(it *itemAcc) {
		ix := b.ix
		it.Label, it.Sub, it.Source = fileName(f.path), f.path, ix.sourceName(f.sourceID)
		it.InArea, it.comp, it.Component = b.inArea[f.comp], f.comp, f.comp
		it.Trace, it.Impact = "file="+ix.fileKey(f), ix.fileKey(f)
		ix.fileCards(b.pol, it.cards, f.id)
	})
}

func (b *areaBuilder) routeItem(r *route) *itemAcc {
	return b.item(StageRoute, fmt.Sprintf("r%d", r.id), func(it *itemAcc) {
		ix := b.ix
		f := ix.files[r.fileID]
		it.Label, it.Sub, it.Source = routeLabel(r), f.path, ix.sourceName(f.sourceID)
		it.InArea, it.comp, it.Component = b.inArea[f.comp], f.comp, f.comp
		it.Trace, it.Impact = "route="+ix.routeKey(r), ix.fileKey(f)
	})
}

func (b *areaBuilder) symItem(sym int64, byName bool) *itemAcc {
	return b.item(StageHandler, fmt.Sprintf("s%d", sym), func(it *itemAcc) {
		ix := b.ix
		s := ix.symbols[sym]
		f := ix.files[s.fileID]
		it.Label, it.Sub, it.Source = symLabel(s), fmt.Sprintf("%s:%d", f.path, s.line), ix.sourceName(f.sourceID)
		it.InArea, it.comp, it.Component, it.ByName = b.inArea[f.comp], f.comp, f.comp, byName
		it.Trace, it.Impact = "file="+ix.fileKey(f), ix.fileKey(f)
		ix.symCards(b.pol, it.cards, sym)
	})
}

func (b *areaBuilder) tableItem(d dbEdge) *itemAcc {
	f := b.ix.files[d.tableFile]
	return b.item(StageTable, "t"+f.sourceID+":"+d.table, func(it *itemAcc) {
		ix := b.ix
		it.Label, it.Sub, it.Source = d.table, f.path, ix.sourceName(f.sourceID)
		it.InArea, it.comp, it.Component = b.inArea[f.comp], f.comp, f.comp
		it.Impact = ix.fileKey(f)
		for _, sym := range ix.fileSyms[f.id] {
			if ix.symbols[sym].name == d.table {
				ix.symCards(b.pol, it.cards, sym)
			}
		}
	})
}

// symLabel is "Class.method" (the symbol path after the file).
func symLabel(s *symbol) string {
	for i := 0; i < len(s.path); i++ {
		if s.path[i] == '#' {
			return s.path[i+1:]
		}
	}
	return s.name
}

// screensAndRoutes adds the area's screens and FE API modules that reach a
// server route (directly or within screenHops calls) and the routes the area
// serves. A screen calls through an API module when the http call sits in a
// file that is not a screen: screen → FE API module → API.
func (b *areaBuilder) screensAndRoutes() []*route {
	ix := b.ix
	var routes []*route
	seen := map[int64]bool{}
	addRoute := func(r *route) *itemAcc {
		if !seen[r.id] {
			seen[r.id] = true
			routes = append(routes, r)
		}
		return b.routeItem(r)
	}
	// from links the file f to route r through the file making the http call.
	from := func(f *file, h httpEdge, rt *itemAcc) {
		caller := ix.files[h.fromFile]
		switch {
		case ix.isScreen(f.id) && (caller.id == f.id || ix.isScreen(caller.id)):
			b.link(b.fileItem(StageScreen, f), rt)
		case ix.isScreen(f.id):
			client := b.fileItem(StageClient, caller)
			b.link(b.fileItem(StageScreen, f), client)
			b.link(client, rt)
		default:
			b.link(b.fileItem(StageClient, caller), rt)
		}
	}
	for _, fid := range sortedIDs(ix.files) {
		f := ix.files[fid]
		if !b.inArea[f.comp] {
			continue
		}
		for _, rid := range ix.fileRoutes[fid] {
			if r := ix.routes[rid]; r.server {
				addRoute(r)
			}
		}
		if ix.fileRole(f) != "fe" {
			continue
		}
		reach := ix.httpByFile[fid]
		if ix.isScreen(fid) {
			reach = ix.httpReach(fid, screenHops)
		}
		for _, h := range reach {
			if r := ix.routes[h.route]; r.server {
				from(f, h, addRoute(r))
			}
		}
	}
	// FE files outside the area that call the area's routes.
	for _, r := range slices.Clone(routes) {
		for _, h := range ix.httpByRt[r.id] {
			f := ix.files[h.fromFile]
			if !b.inArea[f.comp] && ix.fileRole(f) == "fe" {
				from(f, h, b.routeItem(r))
			}
		}
	}
	return routes
}

// httpReach returns the http edges a file makes, directly or through the
// functions its symbols call within hops calls, in a fixed order.
func (ix *index) httpReach(fileID int64, hops int) []httpEdge {
	out := slices.Clone(ix.httpByFile[fileID])
	seen := map[int64]bool{}
	frontier := slices.Clone(ix.fileSyms[fileID])
	frontier = append(frontier, ix.fileCalls[fileID]...)
	for _, s := range frontier {
		seen[s] = true
	}
	for hop := 0; hop < hops && len(frontier) > 0 && len(seen) < reachCap; hop++ {
		var next []int64
		for _, s := range frontier {
			for _, to := range ix.calls[s] {
				if !seen[to] {
					seen[to] = true
					next = append(next, to)
					if ix.symbols[to].fileID != fileID {
						out = append(out, ix.httpBySym[to]...)
					}
				}
			}
		}
		slices.Sort(next)
		frontier = next
	}
	// Calls from the file's own symbols are already in httpByFile.
	if len(ix.fileCalls[fileID]) > 0 {
		for _, s := range ix.fileCalls[fileID] {
			if ix.symbols[s].fileID != fileID {
				out = append(out, ix.httpBySym[s]...)
			}
		}
	}
	return out
}

// handlers adds the functions each route's handler calls (its own
// registration lines when found, else the handler symbol).
func (b *areaBuilder) handlers(ctx context.Context, db *sql.DB, routes []*route) ([]int64, error) {
	ix := b.ix
	var fns []int64
	seen := map[int64]bool{}
	for _, r := range routes {
		calls, _, err := ix.routeCalls(ctx, db, r)
		if err != nil {
			return nil, err
		}
		if len(calls) == 0 && r.handler != 0 {
			calls = []spanCall{{sym: r.handler}}
		}
		for _, c := range calls {
			if ix.files[ix.symbols[c.sym].fileID].sourceID != ix.files[r.fileID].sourceID {
				continue // a library helper in another repo is not the handler
			}
			b.link(b.routeItem(r), b.symItem(c.sym, c.byName))
			if !seen[c.sym] {
				seen[c.sym] = true
				fns = append(fns, c.sym)
			}
		}
	}
	return fns, nil
}

// tables adds the tables each function uses, directly or within tableHops
// calls in the same repository.
func (b *areaBuilder) tables(fns []int64) {
	ix := b.ix
	for _, fn := range fns {
		from := b.items[fmt.Sprintf("s%d", fn)]
		for _, d := range ix.dbReach(fn, tableHops) {
			b.link(from, b.tableItem(d))
		}
	}
}

// dbReach returns the table uses of a symbol and of the functions it calls
// within hops calls in its own repository, one per table (first op wins).
func (ix *index) dbReach(sym int64, hops int) []dbEdge {
	var out []dbEdge
	tables := map[string]bool{}
	for _, d := range ix.dbReachAll(sym, hops) {
		if k := tableKey(ix.files[d.tableFile].sourceID, d.table); !tables[k] {
			tables[k] = true
			out = append(out, d)
		}
	}
	return out
}

// dbReachAll returns every table use of a symbol and of the functions it
// calls within hops calls in its own repository, nearest first.
func (ix *index) dbReachAll(sym int64, hops int) []dbEdge {
	src := ix.files[ix.symbols[sym].fileID].sourceID
	out := slices.Clone(ix.dbBySym[sym])
	seen := map[int64]bool{sym: true}
	frontier := []int64{sym}
	for hop := 0; hop < hops && len(frontier) > 0; hop++ {
		var next []int64
		for _, s := range frontier {
			for _, to := range ix.calls[s] {
				if !seen[to] && ix.files[ix.symbols[to].fileID].sourceID == src {
					seen[to] = true
					next = append(next, to)
					out = append(out, ix.dbBySym[to]...)
				}
			}
		}
		frontier = next
	}
	return out
}

// result cuts each stage to stageItems and redirects edges to hidden items.
func (b *areaBuilder) result() AreaFlow {
	out := AreaFlow{Stages: []Stage{}, Edges: []StageEdge{}}
	shown := map[string]string{} // item id → node id in the answer
	for _, key := range []string{StageScreen, StageClient, StageRoute, StageHandler, StageTable} {
		var list []*itemAcc
		for _, id := range sortedKeys(b.items) {
			if it := b.items[id]; it.stage == key {
				list = append(list, it)
			}
		}
		slices.SortStableFunc(list, func(x, y *itemAcc) int {
			return cmp.Or(boolOrder(y.InArea, x.InArea), cmp.Compare(y.Count, x.Count), cmp.Compare(x.Label, y.Label), cmp.Compare(x.ID, y.ID))
		})
		st := Stage{Key: key, Label: stageLabel(key), Total: len(list), Items: []StageItem{}}
		cards, weights := cardSet{}, map[string]int{}
		for i, it := range list {
			it.Policies = len(it.cards)
			for c := range it.cards {
				cards[c] = true
			}
			b.ix.addOwners(weights, it.comp, 1)
			if i < stageItems {
				st.Items = append(st.Items, it.StageItem)
				shown[it.ID] = it.ID
			} else {
				shown[it.ID] = key + ":more"
			}
		}
		st.More = max(len(list)-stageItems, 0)
		st.Policies, st.Owners = len(cards), topOwners(weights, 3)
		out.Stages = append(out.Stages, st)
	}
	agg := map[[2]string]int{}
	for e, n := range b.edges {
		agg[[2]string{shown[e[0]], shown[e[1]]}] += n
	}
	keys := make([][2]string, 0, len(agg))
	for k := range agg {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(x, y [2]string) int { return cmp.Or(cmp.Compare(x[0], y[0]), cmp.Compare(x[1], y[1])) })
	for _, k := range keys {
		out.Edges = append(out.Edges, StageEdge{From: k[0], To: k[1], Count: agg[k]})
	}
	return out
}

// boolOrder sorts true before false when used as cmp(y, x).
func boolOrder(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}
