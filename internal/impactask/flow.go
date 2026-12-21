package impactask

import (
	"context"
	"database/sql"
	"path"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/impact"
)

// Flow layers: where a piece of code sits on the way from the screen to the
// data (2026-12-10 owner chose the 「줄기·가지 흐름」 answer screen: "흐름도
// 보여야 할 것 같은데").
const (
	LayerUI     = "ui"   // screens and their request code
	LayerServer = "srv"  // server code
	LayerData   = "data" // table definitions and migrations
)

// Link kinds of a branch: a code call (import, call, http, template …) or
// the same table read and written.
const (
	LinkCode  = "code"
	LinkTable = "table"
)

// Flow is how an answer's business areas hang off the changed code: the
// stations (the changed code by layer, screen → server → data) and, per area,
// the station its evidence is reached from and how, or none ("호출로 안
// 닿는 곳": the model found it by reading files, not by the walk). Computed
// from the run's graph (each node's via) and the evidence of the answer's
// sentences; no names or questions are special.
type Flow struct {
	Stations []Station  `json:"stations"`
	Areas    []FlowArea `json:"areas"`
}

// Station is the changed code of one layer.
type Station struct {
	Layer string   `json:"layer"`
	Names []string `json:"names"` // short names of the changed code (symbol, else file)
	// Code is parallel to Names: "source:path#symbol" (or "source:path"),
	// for the screen to put a screen's or feature's name first.
	Code []string `json:"code"`
}

// FlowArea is one answer area on the flow.
type FlowArea struct {
	Name string `json:"name"`
	// Station is the layer of the station the area hangs off; "" when its
	// evidence is not reached by the walk.
	Station string `json:"station,omitempty"`
	Kind    string `json:"kind,omitempty"` // LinkCode | LinkTable, of the station branch
	// Start: the area holds changed code itself.
	Start bool `json:"start,omitempty"`
	// Layer is where most of the area's evidence lives.
	Layer string `json:"layer"`
	// Links are the other areas its evidence is reached through.
	Links []AreaLink `json:"links,omitempty"`
}

// AreaLink is a branch from another area: N evidence pieces reached through it.
type AreaLink struct {
	From string `json:"from"`
	Kind string `json:"kind"`
	N    int    `json:"n"`
}

var layerOrder = []string{LayerUI, LayerServer, LayerData}

// uiExt are file kinds that are screens.
var uiExt = map[string]bool{".vue": true, ".tsx": true, ".jsx": true, ".svelte": true, ".html": true, ".css": true, ".scss": true}

// uiWords in a repository name say it is a front end.
var uiWords = map[string]bool{"frontend": true, "front": true, "fe": true, "web": true, "client": true, "ui": true}

// dataDirs are folders of table definitions and migrations.
var dataDirs = map[string]bool{"schema": true, "schemas": true, "migration": true, "migrations": true, "entity": true, "entities": true, "models": true, "prisma": true, "db": true, "database": true}

// turnFlow sets the flow of a done turn with an answer and a run. A run
// that is gone (a Witems full copy replaced the workspace database) leaves
// no flow; graphs caches per run (follow-ups answer on the same run).
func turnFlow(ctx context.Context, db *sql.DB, t *Turn, graphs map[string]*impact.Graph) error {
	if t.State != StateDone || t.RunID == "" || t.Answer == nil || t.Answer.Status != impact.SummaryOK {
		return nil
	}
	g, err := loadGraph(ctx, db, t, graphs)
	if err != nil {
		return err
	}
	if g != nil {
		t.Flow = flowOf(*g, t.Answer)
	}
	return nil
}

// flowOf lays the answer's areas on the run's graph; nil when the answer
// names no areas or the graph has no changed code.
func flowOf(g impact.Graph, a *Answer) *Flow {
	if a == nil || len(g.Seeds) == 0 {
		return nil
	}
	f := newFlowGraph(g)
	areas, nodes, labels := f.areasOf(a)
	if len(areas) == 0 {
		return nil
	}
	out := &Flow{Stations: f.stations(), Areas: make([]FlowArea, 0, len(areas))}
	owner := map[string][]string{} // node id or path key → areas
	for _, ar := range areas {
		for _, id := range nodes[ar] {
			for _, k := range []string{id, f.pathKey(id)} {
				if !slices.Contains(owner[k], ar) {
					owner[k] = append(owner[k], ar)
				}
			}
		}
	}
	for _, ar := range areas {
		out.Areas = append(out.Areas, f.area(ar, nodes[ar], labels[ar], owner, areas))
	}
	return out
}

type flowGraph struct {
	idx     map[string]impact.Node
	byPath  map[string]string // source + "\x00" + path → first node id
	seeds   map[string]bool
	seedIDs []string
	sources []string // repository names, longest first (label prefixes)
	uiSrc   map[string]bool
}

func newFlowGraph(g impact.Graph) *flowGraph {
	f := &flowGraph{idx: map[string]impact.Node{}, byPath: map[string]string{}, seeds: map[string]bool{}, uiSrc: map[string]bool{}}
	add := func(n impact.Node) {
		if n.ID == "" {
			return
		}
		if _, ok := f.idx[n.ID]; !ok {
			f.idx[n.ID] = n
		}
		if k := n.Source + "\x00" + n.Path; f.byPath[k] == "" {
			f.byPath[k] = n.ID
		}
	}
	for _, n := range g.Seeds {
		f.seeds[n.ID] = true
		f.seedIDs = append(f.seedIDs, n.ID)
	}
	for _, list := range [][]impact.Node{g.Seeds, g.Nodes, g.More, g.Uses, g.Parts, g.Hidden, g.Tests.Files} {
		for _, n := range list {
			add(n)
		}
	}
	for _, s := range g.SharedUses {
		add(s.Node)
		for _, n := range s.Examples {
			add(n)
		}
	}
	for _, k := range g.Forks {
		for _, n := range k.Nodes {
			add(n)
		}
	}
	// a repository is a front end by its name, or when half its files here are screens
	total, screens := map[string]int{}, map[string]int{}
	for _, n := range f.idx {
		total[n.Source]++
		if uiExt[strings.ToLower(path.Ext(n.Path))] {
			screens[n.Source]++
		}
	}
	for src, c := range total {
		f.sources = append(f.sources, src)
		if screens[src]*2 >= c {
			f.uiSrc[src] = true
		}
	}
	slices.SortFunc(f.sources, func(a, b string) int { return len(b) - len(a) })
	return f
}

func (f *flowGraph) pathKey(id string) string {
	n := f.idx[id]
	return "p\x00" + n.Source + "\x00" + n.Path
}

// layerOf places a file: screens and front-end repositories are the screen
// layer, folders of table definitions and migrations the data layer, the
// rest the server.
func (f *flowGraph) layerOf(source, p string) string {
	if uiExt[strings.ToLower(path.Ext(p))] || f.uiSrc[source] || uiName(source) {
		return LayerUI
	}
	if ext := strings.ToLower(path.Ext(p)); ext == ".sql" || ext == ".prisma" {
		return LayerData
	}
	for _, seg := range strings.Split(path.Dir(p), "/") {
		if dataDirs[strings.ToLower(seg)] {
			return LayerData
		}
	}
	return LayerServer
}

// uiName: the repository's name says it is a front end ("shop-frontend", "admin-web").
func uiName(source string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(source), func(r rune) bool { return !('a' <= r && r <= 'z' || '0' <= r && r <= '9') }) {
		if uiWords[w] {
			return true
		}
	}
	return false
}

// splitLabel reads an evidence label "source/path#symbol [component …]".
func (f *flowGraph) splitLabel(label string) (source, p string, ok bool) {
	if i := strings.Index(label, " ["); i >= 0 {
		label = label[:i]
	}
	if i := strings.Index(label, "#"); i >= 0 {
		label = label[:i]
	}
	for _, s := range f.sources {
		if rest, found := strings.CutPrefix(label, s+"/"); found && rest != "" {
			return s, rest, true
		}
	}
	// a repository with no node in the graph (a value place's own file): its name is up to the first slash
	if s, rest, found := strings.Cut(label, "/"); found && s != "" && rest != "" {
		return s, rest, true
	}
	return "", "", false
}

// areasOf lists the answer's areas (first-seen order) with the graph nodes
// of their evidence and the (source, path) of each piece of evidence (two
// symbols of one file count twice: where the area's evidence lives).
func (f *flowGraph) areasOf(a *Answer) (areas []string, nodes map[string][]string, files map[string][][2]string) {
	nodes, files = map[string][]string{}, map[string][][2]string{}
	ref := map[int]Ref{}
	counted := map[string]map[int]bool{}
	for _, r := range a.Evidence {
		ref[r.N] = r
	}
	for _, x := range a.Items {
		ar := strings.TrimSpace(x.Area)
		if ar == "" || x.Section == impact.SectionSummary || x.Section == impact.SectionPeople {
			continue
		}
		if !slices.Contains(areas, ar) {
			areas = append(areas, ar)
			counted[ar] = map[int]bool{}
		}
		for _, n := range x.Refs {
			r, ok := ref[n]
			if !ok {
				continue
			}
			src, p, ok := f.splitLabel(r.Label)
			if ok && !counted[ar][n] {
				counted[ar][n] = true
				files[ar] = append(files[ar], [2]string{src, p})
			}
			id := r.Node
			if _, in := f.idx[id]; !in {
				id = ""
				if ok {
					id = f.byPath[src+"\x00"+p]
				}
			}
			if id != "" && !slices.Contains(nodes[ar], id) {
				nodes[ar] = append(nodes[ar], id)
			}
		}
	}
	return areas, nodes, files
}

func (f *flowGraph) stations() []Station {
	by, code := map[string][]string{}, map[string][]string{}
	for _, id := range f.seedIDs {
		n := f.idx[id]
		l := f.layerOf(n.Source, n.Path)
		name, full := path.Base(n.Path), n.Source+":"+n.Path
		if n.Symbol != "" {
			name, full = n.Symbol[strings.LastIndex(n.Symbol, "#")+1:], n.Source+":"+n.Symbol
		}
		if !slices.Contains(by[l], name) {
			by[l] = append(by[l], name)
			code[l] = append(code[l], full)
		}
	}
	out := []Station{}
	for _, l := range layerOrder {
		if len(by[l]) > 0 {
			out = append(out, Station{Layer: l, Names: by[l], Code: code[l]})
		}
	}
	return out
}

func linkKind(viaKind string) string {
	if viaKind == "db" || viaKind == "db_shared" {
		return LinkTable
	}
	return LinkCode
}

type linkKey struct{ from, kind string }

// area walks each evidence node back along its via edges until a changed
// node (a branch from that station) or a node another area's evidence holds
// (a link from that area), whichever comes first.
func (f *flowGraph) area(name string, nodes []string, files [][2]string, owner map[string][]string, order []string) FlowArea {
	out := FlowArea{Name: name}
	var keys []linkKey
	count := map[linkKey]int{}
	bump := func(k linkKey) {
		if count[k] == 0 {
			keys = append(keys, k)
		}
		count[k]++
	}
	for _, id := range nodes {
		if f.seeds[id] {
			out.Start = true
			bump(linkKey{id, LinkCode})
			continue
		}
		seen := map[string]bool{}
		for cur := id; !seen[cur]; {
			seen[cur] = true
			n, ok := f.idx[cur]
			if !ok || n.Via == nil {
				break
			}
			from, kind := n.Via.From, linkKind(n.Via.Kind)
			if f.seeds[from] {
				bump(linkKey{from, kind})
				break
			}
			var others []string
			if _, ok := f.idx[from]; ok {
				for _, k := range []string{from, f.pathKey(from)} {
					for _, ar := range owner[k] {
						if ar != name && !slices.Contains(others, ar) {
							others = append(others, ar)
						}
					}
				}
			}
			if len(others) > 0 {
				slices.SortFunc(others, func(a, b string) int { return slices.Index(order, a) - slices.Index(order, b) })
				for _, ar := range others {
					bump(linkKey{"area:" + ar, kind})
				}
				break
			}
			cur = from
		}
	}
	// the station: the layer whose changed code reaches most of the evidence
	type tally struct{ code, table int }
	st := map[string]*tally{}
	for _, k := range keys {
		if ar, ok := strings.CutPrefix(k.from, "area:"); ok {
			out.Links = append(out.Links, AreaLink{From: ar, Kind: k.kind, N: count[k]})
			continue
		}
		n := f.idx[k.from]
		l := f.layerOf(n.Source, n.Path)
		if st[l] == nil {
			st[l] = &tally{}
		}
		if k.kind == LinkTable {
			st[l].table += count[k]
		} else {
			st[l].code += count[k]
		}
	}
	best := ""
	for _, l := range layerOrder {
		t := st[l]
		if t == nil {
			continue
		}
		if b := st[best]; best == "" || t.code+t.table > b.code+b.table || (t.code+t.table == b.code+b.table && t.code > b.code) {
			best = l
		}
	}
	if best != "" {
		out.Station, out.Kind = best, LinkCode
		if st[best].table > st[best].code {
			out.Kind = LinkTable
		}
	}
	// where the evidence lives (tests left out), ties in screen → data order
	lay := map[string]int{}
	for _, sp := range files {
		if filerole.Of(sp[1]) == filerole.Test {
			continue
		}
		lay[f.layerOf(sp[0], sp[1])]++
	}
	out.Layer = LayerServer
	most := 0
	for _, l := range layerOrder {
		if lay[l] > most {
			out.Layer, most = l, lay[l]
		}
	}
	return out
}
