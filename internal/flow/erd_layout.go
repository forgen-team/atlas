package flow

import (
	"cmp"
	"fmt"
	"path"
	"slices"

	"github.com/forgen-team/atlas/internal/i18n"
)

var colOrder = map[string]int{ColScreen: 0, ColAPI: 1, ColTable: 2}

// scoped keeps, for an area or a component, its own rows and tables and
// what they reach forward (screen → API → table) and backward, each way on
// its own (as the view's selection does). nil keeps everything (system).
func (b *erdBuilder) scoped(kind, id string, lanes map[string]string) map[string]bool {
	if kind == "system" {
		return nil
	}
	var seeds []string
	for _, rid := range sortedKeys(b.rows) {
		comp := b.rows[rid].file.comp
		if (kind == "area" && b.ix.laneOf(comp) == id) || (kind == "component" && comp == id) {
			seeds = append(seeds, rid)
		}
	}
	for _, tid := range sortedKeys(b.tables) {
		if (kind == "area" && lanes[tid] == id) || (kind == "component" && b.tables[tid].comp == id) {
			seeds = append(seeds, tid)
		}
	}
	fwd, back := map[string][]string{}, map[string][]string{}
	for k := range b.certs {
		fwd[k[0]] = append(fwd[k[0]], k[1])
		back[k[1]] = append(back[k[1]], k[0])
	}
	keep := map[string]bool{}
	for _, adj := range []map[string][]string{fwd, back} {
		for n := range reach(seeds, adj) {
			keep[n] = true
		}
	}
	return keep
}

// reach is every node reachable from the seeds along adj (seeds included).
func reach(seeds []string, adj map[string][]string) map[string]bool {
	seen := map[string]bool{}
	frontier := slices.Clone(seeds)
	for _, s := range seeds {
		seen[s] = true
	}
	for len(frontier) > 0 {
		var next []string
		for _, n := range frontier {
			for _, m := range adj[n] {
				if !seen[m] {
					seen[m] = true
					next = append(next, m)
				}
			}
		}
		frontier = next
	}
	return seen
}

func kept(keep map[string]bool, id string) bool { return keep == nil || keep[id] }

// result lays the kept rows and tables into boxes and lanes.
func (b *erdBuilder) result(keep map[string]bool, lanes map[string]string) ERD {
	out := ERD{Lanes: []ErdLane{}, Boxes: []ErdBox{}, Links: []ErdLink{}}
	boxes := map[string]*ErdBox{}
	for _, rid := range sortedKeys(b.rows) {
		if kept(keep, rid) {
			bx := b.rowBox(boxes, b.rows[rid])
			bx.Rows = append(bx.Rows, b.rows[rid].ErdRow)
		}
	}
	for _, tid := range sortedKeys(b.tables) {
		if kept(keep, tid) {
			boxes[tid] = b.tableBox(tid, lanes[tid])
		}
	}
	for _, bx := range boxes {
		sortRows(bx)
		out.Boxes = append(out.Boxes, *bx)
	}
	order := b.laneOrder()
	slices.SortFunc(out.Boxes, func(x, y ErdBox) int {
		return cmp.Or(cmp.Compare(order[x.Lane], order[y.Lane]), cmp.Compare(colOrder[x.Col], colOrder[y.Col]),
			cmp.Compare(x.Name, y.Name), cmp.Compare(x.ID, y.ID))
	})
	out.Lanes = b.lanes(out.Boxes, order)
	b.links(&out, keep)
	out.Totals.HiddenFiles = b.ix.hiddenFiles
	return out
}

func (b *erdBuilder) rowBox(boxes map[string]*ErdBox, r *erdRow) *ErdBox {
	ix := b.ix
	owner, name := r.file.comp, ""
	if c := ix.comps[owner]; c != nil {
		name = c.name
	} else {
		owner, name = "-"+r.file.sourceID, ix.sourceName(r.file.sourceID)
	}
	id := "c:" + r.col + ":" + owner
	if boxes[id] == nil {
		boxes[id] = &ErdBox{ID: id, Lane: ix.laneOf(r.file.comp), Col: r.col, Name: name, Component: r.file.comp,
			Source: ix.sourceName(r.file.sourceID), Rows: []ErdRow{}, Columns: []string{}, Marks: []string{}}
	}
	return boxes[id]
}

func (b *erdBuilder) tableBox(id, lane string) *ErdBox {
	ix := b.ix
	f := b.tables[id]
	name := id[len("t"+f.sourceID+":"):]
	def := ix.tableDefs[tableKey(f.sourceID, name)]
	file := f.path
	if def.line > 0 {
		file = fmt.Sprintf("%s:%d", f.path, def.line)
	}
	n := min(len(def.columns), erdTableCols)
	return &ErdBox{ID: id, Lane: lane, Col: ColTable, Name: name, Component: f.comp, Source: ix.sourceName(f.sourceID), File: file,
		Rows: []ErdRow{}, Columns: append([]string{}, def.columns[:n]...), Marks: append([]string{}, def.marks[:n]...), ColumnCount: len(def.columns)}
}

// sortRows sorts a box's rows by label and tells apart screens with the same
// file name (index.vue) by their folder.
func sortRows(bx *ErdBox) {
	if bx.Col == ColScreen {
		seen := map[string]int{}
		for _, r := range bx.Rows {
			seen[r.Label]++
		}
		for i, r := range bx.Rows {
			if seen[r.Label] > 1 {
				bx.Rows[i].Label = path.Join(path.Base(path.Dir(r.File)), r.Label)
			}
		}
	}
	slices.SortFunc(bx.Rows, func(x, y ErdRow) int { return cmp.Or(cmp.Compare(x.Label, y.Label), cmp.Compare(x.ID, y.ID)) })
}

// laneOrder: areas biggest first (as the area list), then 영역 없음.
func (b *erdBuilder) laneOrder() map[string]int {
	order := map[string]int{}
	refs := b.ix.areaRefs()
	for i, a := range refs {
		order[a.ID] = i
	}
	order[NoLane] = len(refs)
	return order
}

func (b *erdBuilder) lanes(boxes []ErdBox, order map[string]int) []ErdLane {
	byID := map[string]*ErdLane{}
	var ids []string
	for _, bx := range boxes {
		l := byID[bx.Lane]
		if l == nil {
			l = &ErdLane{ID: bx.Lane, Name: i18n.T("srv.flow.no_area")}
			if a := b.ix.areas[bx.Lane]; a != nil {
				l.Name, l.Confirmed = a.name, a.confirmed
			}
			byID[bx.Lane] = l
			ids = append(ids, bx.Lane)
		}
		switch bx.Col {
		case ColScreen:
			l.Screens += len(bx.Rows)
		case ColAPI:
			l.APIs += len(bx.Rows)
		default:
			l.Tables++
		}
	}
	slices.SortFunc(ids, func(x, y string) int { return cmp.Compare(order[x], order[y]) })
	out := []ErdLane{}
	for _, id := range ids {
		out = append(out, *byID[id])
	}
	return out
}

func (b *erdBuilder) links(out *ERD, keep map[string]bool) {
	for k, cert := range b.certs {
		if kept(keep, k[0]) && kept(keep, k[1]) {
			out.Links = append(out.Links, ErdLink{From: k[0], To: k[1], Kind: k[2], Certainty: cert})
		}
	}
	out.Links = append(out.Links, b.fkLinks(keep)...)
	slices.SortFunc(out.Links, func(x, y ErdLink) int {
		return cmp.Or(cmp.Compare(x.From, y.From), cmp.Compare(x.To, y.To), cmp.Compare(x.Kind, y.Kind))
	})
	t := &out.Totals
	for _, l := range out.Links {
		switch l.Kind {
		case LinkHTTP:
			t.HTTP++
		case LinkFK:
			t.FKs++
		case OpWrite:
			t.Writes++
		case OpRead:
			t.Reads++
		default:
			t.Unknown++
		}
	}
	for _, l := range out.Lanes {
		t.Screens, t.APIs, t.Tables = t.Screens+l.Screens, t.APIs+l.APIs, t.Tables+l.Tables
	}
}

// fkLinks are the foreign keys between two shown tables of one repository
// (a table referencing itself draws no line).
func (b *erdBuilder) fkLinks(keep map[string]bool) []ErdLink {
	var out []ErdLink
	for _, id := range sortedKeys(b.tables) {
		f := b.tables[id]
		if !kept(keep, id) {
			continue
		}
		for _, ref := range b.ix.tableDefs[tableKey(f.sourceID, id[len("t"+f.sourceID+":"):])].refs {
			to := tableID(f.sourceID, ref)
			if to != id && b.tables[to] != nil && kept(keep, to) {
				out = append(out, ErdLink{From: id, To: to, Kind: LinkFK, Certainty: "static"})
			}
		}
	}
	return out
}

// openLanes sets which lanes start unfolded: system = all when there are
// at most erdOpenAPIs APIs, else none; area / component = its own lane.
func (b *erdBuilder) openLanes(out *ERD, kind, id string) {
	open := ""
	switch kind {
	case "area":
		open = id
	case "component":
		open = b.ix.laneOf(id)
	}
	for i := range out.Lanes {
		l := &out.Lanes[i]
		l.Open = (kind == "system" && out.Totals.APIs <= erdOpenAPIs) || l.ID == open
	}
}
