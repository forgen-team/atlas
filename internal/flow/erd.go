package flow

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Columns of the relation view (관계도), left to right.
const (
	ColScreen = "screen"
	ColAPI    = "api"
	ColTable  = "table"
)

// Link kinds: a screen's http call, and a table's foreign key (table → the
// table it references); an API's table use is OpWrite, OpRead or OpUnknown.
const (
	LinkHTTP = "http"
	LinkFK   = "fk"
)

// Column marks of a table box, the strongest first: primary key, foreign key, not null.
const (
	MarkPK      = "pk"
	MarkFK      = "fk"
	MarkNotNull = "nn"
)

// NoLane is the lane of components without an area candidate (영역 없음).
const NoLane = "_none"

// Relation view limits.
const (
	erdOpenAPIs  = 40 // system: every lane open up to this many APIs, all folded past it [가설]
	erdTableCols = 3  // column names a table box shows
)

// ErrBadScope is returned for a scope that is not system, area:<id> or component:<id>.
var ErrBadScope = errors.New("give scope=system, area:<id> or component:<id>")

// ERD is the relation view (관계도) of a scope: area lanes, and in each the
// screen and API boxes of its components and its table boxes, with the
// http calls (screen row → API row) and table uses (API row → table box).
type ERD struct {
	Scope  string    `json:"scope"` // system | area:<id> | component:<id>
	Lanes  []ErdLane `json:"lanes"`
	Boxes  []ErdBox  `json:"boxes"` // by lane, column, name
	Links  []ErdLink `json:"links"`
	Totals ErdTotals `json:"totals"`
}

// ErdLane is one area band ("_none" = 영역 없음, always last).
type ErdLane struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Confirmed bool   `json:"confirmed"`
	Screens   int    `json:"screens"`
	APIs      int    `json:"apis"`
	Tables    int    `json:"tables"`
	Open      bool   `json:"open"` // shown unfolded at first
}

// ErdBox is a component's screens or APIs ("c:<col>:<component id>", or
// "c:<col>:-<source id>" for files outside any component) or one table
// ("t<source id>:<table>").
type ErdBox struct {
	ID          string   `json:"id"`
	Lane        string   `json:"lane"`
	Col         string   `json:"col"` // screen | api | table
	Name        string   `json:"name"`
	Component   string   `json:"component,omitempty"` // component id (table: of the declaring file)
	Source      string   `json:"source"`
	File        string   `json:"file,omitempty"` // table: "<path>:<line>"
	Rows        []ErdRow `json:"rows"`           // screen and api boxes
	Columns     []string `json:"columns"`        // table: the first column names
	Marks       []string `json:"marks"`          // table: per shown column, pk | fk | nn | ""
	ColumnCount int      `json:"columnCount"`    // table: all columns
}

// ErdRow is a screen file ("f<file>") or a server route ("r<route>").
type ErdRow struct {
	ID    string   `json:"id"`
	Label string   `json:"label"`
	Sub   string   `json:"sub,omitempty"` // screen: its client router path
	File  string   `json:"file"`          // path (api: "<path>:<line>" when the registration was found)
	Trace ErdStart `json:"trace"`         // start of 기능 따라가기
}

// ErdStart is a trace start: kind file or route, key as flow/trace takes it.
type ErdStart struct {
	Kind string `json:"kind"`
	Key  string `json:"key"`
}

// ErdLink is a screen row → API row (kind http), API row → table box
// (kind write | read | unknown) or table box → table box (kind fk, a foreign
// key between two shown tables) line. Certainty is the strongest evidence:
// static, string_match or name_match (the handler call was matched by name).
type ErdLink struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Kind      string `json:"kind"`
	Certainty string `json:"certainty"`
}

type ErdTotals struct {
	Screens int `json:"screens"`
	APIs    int `json:"apis"`
	Tables  int `json:"tables"`
	HTTP    int `json:"http"`
	Writes  int `json:"writes"`
	Reads   int `json:"reads"`
	Unknown int `json:"unknown"` // API → table lines whose op is not known (drizzle identifier use)
	FKs     int `json:"fks"`     // table → table foreign key lines
	// HiddenFiles were left out as noise; 0 with ?noise=1.
	HiddenFiles int `json:"hiddenFiles"`
}

// certRank orders evidence, strongest last.
var certRank = map[string]int{"name_match": 1, "string_match": 2, "static": 3}

type erdRow struct {
	ErdRow
	col  string
	file *file
}

type erdBuilder struct {
	ix     *index
	rows   map[string]*erdRow
	tables map[string]*file     // table id → declaring file
	certs  map[[3]string]string // link (from, to, kind) → certainty
}

// Relation builds the relation view of a scope ("" = system).
func Relation(ctx context.Context, db *sql.DB, scope string) (ERD, error) {
	b, err := relationBuilder(ctx, db)
	if err != nil {
		return ERD{}, err
	}
	return b.view(scope)
}

// view scopes and lays out the builder's rows, tables and links.
func (b *erdBuilder) view(scope string) (ERD, error) {
	kind, id, err := parseScope(b.ix, scope)
	if err != nil {
		return ERD{}, err
	}
	lanes := b.tableLanes()
	keep := b.scoped(kind, id, lanes)
	out := b.result(keep, lanes)
	out.Scope = cmp.Or(scope, "system")
	b.openLanes(&out, kind, id)
	return out, nil
}

func parseScope(ix *index, scope string) (kind, id string, err error) {
	if scope == "" || scope == "system" {
		return "system", "", nil
	}
	kind, id, ok := strings.Cut(scope, ":")
	switch {
	case !ok || id == "":
		return "", "", fmt.Errorf("scope %q: %w", scope, ErrBadScope)
	case kind == "area" && ix.areas[id] == nil, kind == "component" && ix.comps[id] == nil:
		return "", "", fmt.Errorf("%s %s: %w", kind, id, ErrNotFound)
	case kind != "area" && kind != "component":
		return "", "", fmt.Errorf("scope %q: %w", scope, ErrBadScope)
	}
	return kind, id, nil
}

func (b *erdBuilder) link(from, to, kind, cert string) {
	k := [3]string{from, to, kind}
	if cur, ok := b.certs[k]; !ok || certRank[cert] > certRank[cur] {
		b.certs[k] = cert
	}
}

func tableID(sourceID, name string) string { return "t" + sourceID + ":" + name }

// apis adds every server route of a back end and the tables its handler
// functions use within tableHops calls (the area flow's rule).
func (b *erdBuilder) apis(ctx context.Context, db *sql.DB) error {
	ix := b.ix
	for _, rid := range sortedIDs(ix.routes) {
		r := ix.routes[rid]
		f := ix.files[r.fileID]
		if !r.server || ix.role(f.sourceID) == "lib" {
			continue
		}
		calls, _, err := ix.routeCalls(ctx, db, r)
		if err != nil {
			return err
		}
		sp, found, err := ix.routeSpan(ctx, db, r)
		if err != nil {
			return err
		}
		row := &erdRow{col: ColAPI, file: f, ErdRow: ErdRow{ID: fmt.Sprintf("r%d", r.id), Label: routeLabel(r), File: f.path,
			Trace: ErdStart{Kind: "route", Key: ix.routeKey(r)}}}
		if found {
			row.File = fmt.Sprintf("%s:%d", f.path, sp.start)
		}
		b.rows[row.ID] = row
		if len(calls) == 0 && r.handler != 0 {
			calls = []spanCall{{sym: r.handler}}
		}
		b.routeTables(row.ID, f.sourceID, calls)
	}
	return nil
}

// routeTables links a route row to the tables its functions use: write
// when some use writes, read when some reads, unknown when no use has an op.
func (b *erdBuilder) routeTables(rowID, sourceID string, calls []spanCall) {
	ix := b.ix
	type use struct{ write, read, unknown string } // certainty per kind, "" = none
	uses := map[string]*use{}
	var order []string
	for _, c := range calls {
		if ix.files[ix.symbols[c.sym].fileID].sourceID != sourceID {
			continue // a library helper in another repo is not the handler
		}
		for _, d := range ix.dbReachAll(c.sym, tableHops) {
			tf := ix.files[d.tableFile]
			id := tableID(tf.sourceID, d.table)
			if uses[id] == nil {
				uses[id] = &use{}
				order = append(order, id)
				b.tables[id] = tf
			}
			cert := d.certainty
			if c.byName {
				cert = "name_match"
			}
			u := uses[id]
			slot := map[string]*string{OpWrite: &u.write, OpRead: &u.read, OpUnknown: &u.unknown}[opKind(d.op)]
			if *slot == "" || certRank[cert] > certRank[*slot] {
				*slot = cmp.Or(cert, "static")
			}
		}
	}
	for _, id := range order {
		u := uses[id]
		if u.write != "" {
			b.link(rowID, id, OpWrite, u.write)
		}
		if u.read != "" {
			b.link(rowID, id, OpRead, u.read)
		}
		if u.write == "" && u.read == "" {
			b.link(rowID, id, OpUnknown, u.unknown)
		}
	}
}

// screens adds the front-end screen files that reach a server route, directly
// or within screenHops calls (through FE API modules), linked to its rows.
func (b *erdBuilder) screens() {
	ix := b.ix
	paths := ix.clientPaths()
	for _, fid := range sortedIDs(ix.files) {
		f := ix.files[fid]
		if !ix.isScreen(fid) || ix.fileRole(f) != "fe" {
			continue
		}
		id := fmt.Sprintf("f%d", fid)
		for _, h := range ix.httpReach(fid, screenHops) {
			api := b.rows[fmt.Sprintf("r%d", h.route)]
			if api == nil {
				continue
			}
			if b.rows[id] == nil {
				b.rows[id] = &erdRow{col: ColScreen, file: f, ErdRow: ErdRow{ID: id, Label: fileName(f.path), Sub: paths[fid], File: f.path,
					Trace: ErdStart{Kind: "file", Key: ix.fileKey(f)}}}
			}
			b.link(id, api.ID, LinkHTTP, cmp.Or(h.certainty, "string_match"))
		}
	}
}

// clientPaths maps a screen file to the first client router path that
// registers it (/payment/:visitId).
func (ix *index) clientPaths() map[int64]string {
	out := map[int64]string{}
	for _, rid := range sortedIDs(ix.routes) {
		r := ix.routes[rid]
		if r.server || r.handler == 0 {
			continue
		}
		fid := ix.symbols[r.handler].fileID
		if _, ok := out[fid]; !ok {
			out[fid] = r.path
		}
	}
	return out
}

// laneOf is a component's lane: its area, or NoLane.
func (ix *index) laneOf(compID string) string {
	if c := ix.comps[compID]; c != nil && ix.areas[c.areaID] != nil {
		return c.areaID
	}
	return NoLane
}

// tableLanes places each table in the area most of the APIs using it are
// in (more than half), else in the area of its declaring file's component
// (a schema file often sits in a shared lib folder), else in the area whose
// APIs use it most, else NoLane.
func (b *erdBuilder) tableLanes() map[string]string {
	out := map[string]string{}
	votes := map[string]map[string]int{}
	for k := range b.certs {
		if k[2] == LinkHTTP {
			continue
		}
		lane := b.ix.laneOf(b.rows[k[0]].file.comp)
		if lane == NoLane {
			continue
		}
		if votes[k[1]] == nil {
			votes[k[1]] = map[string]int{}
		}
		votes[k[1]][lane]++
	}
	for id, f := range b.tables {
		best, n, total := NoLane, 0, 0
		for _, a := range sortedKeys(votes[id]) {
			total += votes[id][a]
			if votes[id][a] > n {
				best, n = a, votes[id][a]
			}
		}
		lane := b.ix.laneOf(f.comp)
		if 2*n > total || lane == NoLane {
			lane = best
		}
		out[id] = lane
	}
	return out
}
