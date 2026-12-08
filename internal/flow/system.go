package flow

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/forgen-team/atlas/internal/i18n"
)

// Limits of the lists a system node carries ("+k개" past them).
const (
	nodeItems = 8
	nodeAreas = 8
)

// System is the whole-system flow: one node per repository (front-end apps,
// back-end APIs, libraries), one table group per repository that declares
// tables, and the http, db and cross-repository import edges between them.
type System struct {
	Nodes  []SysNode `json:"nodes"`
	Edges  []SysEdge `json:"edges"`
	Areas  []AreaRef `json:"areas"`
	Totals Totals    `json:"totals"`
}

type Totals struct {
	Sources int `json:"sources"`
	Files   int `json:"files"`
	Routes  int `json:"routes"`
	Tables  int `json:"tables"`
	HTTP    int `json:"http"` // http edges matched to a route
	DB      int `json:"db"`   // table uses
	// HiddenFiles / HiddenSources were left out as noise (tests, generated
	// code, excluded paths / doc and config repositories); 0 with ?noise=1.
	HiddenFiles   int `json:"hiddenFiles"`
	HiddenSources int `json:"hiddenSources"`
}

// SysNode is a repository ("src:<source id>") or its tables ("db:<source id>").
type SysNode struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"` // fe | be | lib | other | db
	Name     string   `json:"name"`
	SourceID string   `json:"sourceId"`
	Source   string   `json:"source"`
	Files    int      `json:"files"`
	Routes   int      `json:"routes"` // server routes
	Called   int      `json:"called"` // server routes some http call reaches
	Tables   int      `json:"tables"` // db: declared, others: used
	Owners   []string `json:"owners"`
	Policies int      `json:"policies"`
	// PoliciesConfirmed of Policies were confirmed by a person (the rest are candidates).
	PoliciesConfirmed int       `json:"policiesConfirmed"`
	Component         string    `json:"component,omitempty"` // largest component (map link)
	Items             []Item    `json:"items"`               // be: routes by callers · db: tables by uses · fe: files by http calls
	More              int       `json:"more"`
	Areas             []AreaRef `json:"areas"`
	MoreAreas         int       `json:"moreAreas"`
}

// Item is one line of a node's list.
type Item struct {
	Label string `json:"label"`
	Sub   string `json:"sub,omitempty"`
	Count int    `json:"count"`
	Trace string `json:"trace,omitempty"` // trace query ("file=…" or "route=…")
}

// SysEdge joins two nodes; Count is the number of underlying edges.
type SysEdge struct {
	ID       string `json:"id"`
	From     string `json:"from"`
	To       string `json:"to"`
	Kind     string `json:"kind"` // http | db | import
	Count    int    `json:"count"`
	Distinct int    `json:"distinct"`         // routes, tables or files reached
	Reads    int    `json:"reads,omitempty"`  // db: table uses that read (op select)
	Writes   int    `json:"writes,omitempty"` // db: table uses that write (insert, update, delete, merge)
	// Unknown db uses carry no op (a drizzle table identifier, via "ident"):
	// they are neither reads nor writes.
	Unknown int `json:"unknown,omitempty"`
	// Unnamed http edges matched on the path alone: nothing in the call (env
	// address, file, function, prefix) names the target repository. Shown as
	// a string match (문자열 대조), a weaker link.
	Unnamed int `json:"unnamed,omitempty"`
}

// AreaRef is an area candidate (업무 영역 후보).
type AreaRef struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Confirmed  bool   `json:"confirmed"`
	Components int    `json:"components"`
	Files      int    `json:"files"`
	// Band is the map band people put the area in: core | support |
	// foundation (공통 기반, no business area) | "" (not placed).
	Band string `json:"band"`
}

func srcNode(id string) string { return "src:" + id }
func dbNode(id string) string  { return "db:" + id }

// SystemFlow builds the system flow of the workspace's latest snapshots.
func SystemFlow(ctx context.Context, db *sql.DB) (System, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return System{}, err
	}
	pol, err := loadPolicies(ctx, db)
	if err != nil {
		return System{}, err
	}
	b := sysBuilder{ix: ix, pol: pol, nodes: map[string]*SysNode{}, edges: map[string]*sysEdge{}}
	return b.build(), nil
}

type sysEdge struct {
	SysEdge
	distinct map[string]bool
}

type sysBuilder struct {
	ix    *index
	pol   policies
	nodes map[string]*SysNode
	edges map[string]*sysEdge
	out   System
}

func (b *sysBuilder) build() System {
	ix := b.ix
	for _, s := range ix.sources {
		b.nodes[srcNode(s.id)] = &SysNode{ID: srcNode(s.id), Kind: s.role, Name: s.name, SourceID: s.id, Source: s.name, Files: s.files, Routes: s.routes}
		b.out.Totals.Files += s.files
		b.out.Totals.Routes += s.routes
	}
	b.out.Totals.Sources = len(ix.sources)
	b.out.Totals.HiddenFiles, b.out.Totals.HiddenSources = ix.hiddenFiles, ix.hiddenSources
	b.tableNodes()
	b.httpEdges()
	b.dbEdges()
	b.importEdges()
	b.sourceDetails()
	for _, id := range sortedKeys(b.nodes) {
		b.out.Nodes = append(b.out.Nodes, *b.nodes[id])
	}
	slices.SortStableFunc(b.out.Nodes, func(x, y SysNode) int {
		return cmp.Or(cmp.Compare(kindOrder(x.Kind), kindOrder(y.Kind)), cmp.Compare(x.Name, y.Name))
	})
	for _, id := range sortedKeys(b.edges) {
		e := b.edges[id]
		e.Distinct = len(e.distinct)
		b.out.Edges = append(b.out.Edges, e.SysEdge)
	}
	b.out.Areas = ix.areaRefs()
	if b.out.Nodes == nil {
		b.out.Nodes = []SysNode{}
	}
	if b.out.Edges == nil {
		b.out.Edges = []SysEdge{}
	}
	return b.out
}

// kindOrder lays the columns out left to right: screens, APIs, libraries, tables.
func kindOrder(kind string) int {
	switch kind {
	case "fe":
		return 0
	case "be":
		return 1
	case "db":
		return 3
	}
	return 2
}

func (b *sysBuilder) edge(from, to, kind string) *sysEdge {
	id := from + ">" + to + ":" + kind
	e := b.edges[id]
	if e == nil {
		e = &sysEdge{SysEdge: SysEdge{ID: id, From: from, To: to, Kind: kind}, distinct: map[string]bool{}}
		b.edges[id] = e
	}
	return e
}

// tableNodes adds one table group per repository that declares tables.
func (b *sysBuilder) tableNodes() {
	ix := b.ix
	for _, key := range sortedKeys(ix.tables) {
		f := ix.files[ix.tables[key]]
		id := dbNode(f.sourceID)
		n := b.nodes[id]
		if n == nil {
			n = &SysNode{ID: id, Kind: "db", Name: i18n.T("srv.flow.tables", ix.sourceName(f.sourceID)), SourceID: f.sourceID, Source: ix.sourceName(f.sourceID)}
			b.nodes[id] = n
		}
		n.Tables++
		b.out.Totals.Tables++
	}
}

func (b *sysBuilder) httpEdges() {
	ix := b.ix
	called := map[int64]bool{}
	for _, rid := range sortedIDs(ix.httpByRt) {
		r := ix.routes[rid]
		to := ix.files[r.fileID].sourceID
		for _, h := range ix.httpByRt[rid] {
			from := ix.files[h.fromFile].sourceID
			b.out.Totals.HTTP++
			if r.server {
				called[rid] = true
			}
			if from == to {
				continue
			}
			e := b.edge(srcNode(from), srcNode(to), "http")
			e.Count++
			e.distinct[fmt.Sprint(rid)] = true
			if h.unnamed {
				e.Unnamed++
			}
		}
	}
	for rid := range called {
		b.nodes[srcNode(ix.files[ix.routes[rid].fileID].sourceID)].Called++
	}
}

func (b *sysBuilder) dbEdges() {
	ix := b.ix
	used := map[string]map[string]bool{} // source → tables it uses
	for _, fid := range sortedIDs(ix.dbByFile) {
		from := ix.files[fid].sourceID
		for _, d := range ix.dbByFile[fid] {
			tf := ix.files[d.tableFile]
			e := b.edge(srcNode(from), dbNode(tf.sourceID), "db")
			e.Count++
			e.distinct[d.table] = true
			switch opKind(d.op) {
			case OpWrite:
				e.Writes++
			case OpRead:
				e.Reads++
			default:
				e.Unknown++
			}
			if used[from] == nil {
				used[from] = map[string]bool{}
			}
			used[from][tableKey(tf.sourceID, d.table)] = true
			b.out.Totals.DB++
		}
	}
	for src, set := range used {
		b.nodes[srcNode(src)].Tables = len(set)
	}
	// A table node needs its group even when the declaring repo has none in
	// tables (a db edge to a file outside db_tables): add it.
	for _, e := range b.edges {
		if n := b.nodes[e.To]; n == nil && e.Kind == "db" {
			sid := e.To[len("db:"):]
			b.nodes[e.To] = &SysNode{ID: e.To, Kind: "db", Name: i18n.T("srv.flow.tables", ix.sourceName(sid)), SourceID: sid, Source: ix.sourceName(sid)}
		}
	}
}

// Kinds of a table use, from the db edge's op.
const (
	OpWrite   = "write"
	OpRead    = "read"
	OpUnknown = "unknown" // no op: a drizzle table identifier use (via "ident")
)

// opKind sorts a db edge's op into write, read or unknown. An empty op is
// unknown, not a read: the extractor saw the table used but not how.
func opKind(op string) string {
	switch op {
	case "insert", "update", "delete", "merge":
		return OpWrite
	case "select":
		return OpRead
	}
	return OpUnknown
}

func (b *sysBuilder) importEdges() {
	ix := b.ix
	for _, im := range ix.imports {
		from, to := ix.files[im.from], ix.files[im.to]
		e := b.edge(srcNode(from.sourceID), srcNode(to.sourceID), "import")
		e.Count += im.count
		e.distinct[to.path] = true
	}
}

// sourceDetails fills each node's list, owners, policies, areas and map link.
func (b *sysBuilder) sourceDetails() {
	ix := b.ix
	owners := map[string]map[string]int{}
	cards := map[string]cardSet{}
	biggest := map[string]*component{}
	for _, id := range sortedKeys(ix.comps) {
		c := ix.comps[id]
		n := b.nodes[srcNode(c.sourceID)]
		if n == nil {
			continue
		}
		if owners[n.ID] == nil {
			owners[n.ID], cards[n.ID] = map[string]int{}, cardSet{}
		}
		ix.addOwners(owners[n.ID], c.id, c.files)
		cards[n.ID].add(b.pol.byComp[c.id])
		if cur := biggest[n.ID]; cur == nil || c.files > cur.files {
			biggest[n.ID] = c
		}
	}
	for fid, f := range ix.files {
		if set := cards[srcNode(f.sourceID)]; set != nil {
			ix.fileCards(b.pol, set, fid)
		}
	}
	areas := ix.areasBySource()
	for _, n := range b.nodes {
		if n.Kind == "db" {
			n.Items, n.More = b.tableItems(n.SourceID)
			n.Owners, n.Areas = []string{}, []AreaRef{}
			continue
		}
		n.Owners = topOwners(owners[n.ID], 3)
		n.Policies, n.PoliciesConfirmed = len(cards[n.ID]), b.pol.confirmedIn(cards[n.ID])
		if c := biggest[n.ID]; c != nil {
			n.Component = c.id
		}
		list := append([]AreaRef{}, areas[n.SourceID]...)
		n.Areas = list[:min(len(list), nodeAreas)]
		n.MoreAreas = len(list) - len(n.Areas)
		if n.Kind == "be" || n.Routes > 0 {
			n.Items, n.More = b.routeItems(n.SourceID)
		} else {
			n.Items, n.More = b.callerItems(n.SourceID)
		}
	}
}

func cut(items []Item) ([]Item, int) {
	slices.SortStableFunc(items, func(x, y Item) int { return cmp.Or(cmp.Compare(y.Count, x.Count), cmp.Compare(x.Label, y.Label)) })
	if len(items) <= nodeItems {
		return items, 0
	}
	return items[:nodeItems], len(items) - nodeItems
}

// routeItems lists a repository's server routes by how many calls reach them.
func (b *sysBuilder) routeItems(sourceID string) ([]Item, int) {
	ix := b.ix
	items := []Item{}
	for _, rid := range sortedIDs(ix.routes) {
		r := ix.routes[rid]
		f := ix.files[r.fileID]
		if f.sourceID != sourceID || !r.server {
			continue
		}
		items = append(items, Item{Label: routeLabel(r), Sub: f.path, Count: r.callers, Trace: "route=" + ix.routeKey(r)})
	}
	return cut(items)
}

// callerItems lists a repository's files by their http calls.
func (b *sysBuilder) callerItems(sourceID string) ([]Item, int) {
	ix := b.ix
	items := []Item{}
	for _, fid := range sortedIDs(ix.httpByFile) {
		f := ix.files[fid]
		if f.sourceID == sourceID {
			items = append(items, Item{Label: fileName(f.path), Sub: f.path, Count: len(ix.httpByFile[fid]), Trace: "file=" + ix.fileKey(f)})
		}
	}
	return cut(items)
}

// tableItems lists a repository's tables by their uses.
func (b *sysBuilder) tableItems(sourceID string) ([]Item, int) {
	ix := b.ix
	uses := map[string]int{}
	for _, list := range ix.dbByFile {
		for _, d := range list {
			if ix.files[d.tableFile].sourceID == sourceID {
				uses[d.table]++
			}
		}
	}
	items := []Item{}
	for _, key := range sortedKeys(ix.tables) {
		f := ix.files[ix.tables[key]]
		if f.sourceID == sourceID {
			name := key[len(sourceID)+1:]
			items = append(items, Item{Label: name, Sub: f.path, Count: uses[name]})
		}
	}
	return cut(items)
}

// areaRefs lists the areas with components, biggest first.
func (ix *index) areaRefs() []AreaRef {
	out := []AreaRef{}
	for _, id := range sortedKeys(ix.areas) {
		a := ix.areas[id]
		if len(a.comps) > 0 {
			out = append(out, AreaRef{ID: a.id, Name: a.name, Confirmed: a.confirmed, Components: len(a.comps), Files: a.files, Band: a.band})
		}
	}
	slices.SortStableFunc(out, func(x, y AreaRef) int { return cmp.Or(cmp.Compare(y.Files, x.Files), cmp.Compare(x.Name, y.Name)) })
	return out
}

// areasBySource lists, per repository, the areas of its components by the
// files they hold there, biggest first.
func (ix *index) areasBySource() map[string][]AreaRef {
	files := map[string]map[string]int{}
	for _, id := range sortedKeys(ix.comps) {
		c := ix.comps[id]
		if ix.areas[c.areaID] == nil {
			continue
		}
		if files[c.sourceID] == nil {
			files[c.sourceID] = map[string]int{}
		}
		files[c.sourceID][c.areaID] += c.files
	}
	out := map[string][]AreaRef{}
	for src, m := range files {
		list := []AreaRef{}
		for _, id := range sortedKeys(m) {
			a := ix.areas[id]
			list = append(list, AreaRef{ID: a.id, Name: a.name, Confirmed: a.confirmed, Components: len(a.comps), Files: m[id], Band: a.band})
		}
		slices.SortStableFunc(list, func(x, y AreaRef) int { return cmp.Or(cmp.Compare(y.Files, x.Files), cmp.Compare(x.Name, y.Name)) })
		out[src] = list
	}
	return out
}

func sortedIDs[V any](m map[int64]V) []int64 {
	out := make([]int64, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func fileName(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[i+1:]
		}
	}
	return p
}
