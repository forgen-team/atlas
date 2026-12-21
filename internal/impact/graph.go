package impact

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/filerole"
)

// certaintyWeight scores an edge by how sure the static link is.
// file_import: the file imports the changed symbol's module but which names
// it uses is not known (import(), a namespace passed on, an old extraction).
var certaintyWeight = map[string]float64{"static": 1, "scip": 1, "string_match": 0.6, "file_import": 0.4, "name_only": 0.3}

// CertaintyFileImport marks a file that imports a changed symbol's module
// without naming the symbol (not "정적 확정").
const CertaintyFileImport = "file_import"

// depthDecay lowers the score of every further hop.
const depthDecay = 0.8

// sharedTableWeight scores "uses the same table" (no direct link) below a direct edge.
const sharedTableWeight = 0.5

type fileInfo struct {
	path, source, sourceID, snapshot string
}

type symInfo struct {
	fileID   int64
	path     string
	kind     string
	line     int
	endLine  int
	exported bool
}

// walker holds the graph being built and the row caches of one run.
type walker struct {
	ctx    context.Context
	db     *sql.DB
	snaps  []any // latest snapshot ids (query args), any extractor version
	in     string
	files  map[int64]fileInfo
	syms   map[int64]symInfo
	nodes  map[string]*Node
	order  []string
	seeds  map[string]bool
	comps  *componentIndex
	trunc  bool
	maxLen int
	users  map[int64][]int64 // file → files linking to it (related rules)
	// folding (trim.go): shared-table users held back from the main result,
	// db_shared nodes not walked on in the main phase, and the main node set.
	pending []pendingReach
	held    []string
	main    map[string]bool
	// tableCap is the common-table cap of this run (-1 = not counted yet).
	tableCap int
	// lookup replaces the couplings table (Input.Couplings; nil = the table).
	lookup CouplingLookup
	// passOn: file nodes reached as re-exporters (barrels) of changed
	// symbols → those symbols; their importers are kept only when they take
	// one of them.
	passOn map[string]map[int64]bool
	// leaf: nodes the walk does not expand (a column target's table and the
	// files naming the column, columns.go); columns are the column targets.
	leaf    map[string]bool
	columns []columnSeed
	// reserve keeps room in MaxNodes for the folded field users until the
	// folded phase reaches them.
	reserve int
}

func newWalker(ctx context.Context, db *sql.DB) (*walker, error) {
	rows, err := db.QueryContext(ctx, extract.LatestCodeSnapshots)
	if err != nil {
		return nil, fmt.Errorf("latest snapshots: %w", err)
	}
	defer rows.Close()
	w := &walker{ctx: ctx, db: db, files: map[int64]fileInfo{}, syms: map[int64]symInfo{}, nodes: map[string]*Node{}, seeds: map[string]bool{}, maxLen: MaxNodes, users: map[int64][]int64{}, tableCap: -1, passOn: map[string]map[int64]bool{}, leaf: map[string]bool{}}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		w.snaps = append(w.snaps, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(w.snaps) == 0 {
		return nil, ErrNoSnapshot
	}
	w.in = strings.TrimSuffix(strings.Repeat("?,", len(w.snaps)), ",")
	w.comps, err = loadComponents(ctx, db)
	return w, err
}

// ErrNoSnapshot means no source has an extracted snapshot yet.
var ErrNoSnapshot = errors.New("impact: no extracted snapshot — sync and extract first")

func (w *walker) file(id int64) (fileInfo, error) {
	if f, ok := w.files[id]; ok {
		return f, nil
	}
	var f fileInfo
	err := w.db.QueryRowContext(w.ctx, `SELECT f.path, src.name, src.id, f.snapshot_id FROM files f JOIN snapshots sn ON sn.id = f.snapshot_id
		JOIN sources src ON src.id = sn.source_id WHERE f.id = ?`, id).Scan(&f.path, &f.source, &f.sourceID, &f.snapshot)
	if err != nil {
		return f, fmt.Errorf("file %d: %w", id, err)
	}
	w.files[id] = f
	return f, nil
}

func (w *walker) symbol(id int64) (symInfo, error) {
	if s, ok := w.syms[id]; ok {
		return s, nil
	}
	var s symInfo
	var line, end sql.NullInt64
	err := w.db.QueryRowContext(w.ctx, `SELECT file_id, symbol_path, kind, start_line, end_line, exported FROM symbols WHERE id = ?`, id).
		Scan(&s.fileID, &s.path, &s.kind, &line, &end, &s.exported)
	if err != nil {
		return s, fmt.Errorf("symbol %d: %w", id, err)
	}
	s.line, s.endLine = int(line.Int64), int(end.Int64)
	w.syms[id] = s
	return s, nil
}

// makeNode fills a node for a file (symID 0) or a symbol.
func (w *walker) makeNode(fileID, symID int64) (Node, error) {
	n := Node{FileID: fileID, SymbolID: symID, ID: fmt.Sprintf("f%d", fileID)}
	if symID != 0 {
		s, err := w.symbol(symID)
		if err != nil {
			return n, err
		}
		n.ID, n.FileID, n.Symbol, n.SymbolKind, n.Line, n.EndLine = fmt.Sprintf("s%d", symID), s.fileID, s.path, s.kind, s.line, s.endLine
	}
	f, err := w.file(n.FileID)
	if err != nil {
		return n, err
	}
	n.Path, n.Source, n.SourceID, n.SnapshotID = f.path, f.source, f.sourceID, f.snapshot
	n.Component = w.comps.lookup(f.sourceID, f.path)
	n.Test = filerole.IsTest(f.path)
	return n, nil
}

// addSeed adds a changed file or symbol at depth 0.
func (w *walker) addSeed(fileID, symID int64) error {
	n, err := w.makeNode(fileID, symID)
	if err != nil {
		return err
	}
	if _, ok := w.nodes[n.ID]; ok {
		return nil
	}
	n.Score = 1
	w.nodes[n.ID] = &n
	w.order = append(w.order, n.ID)
	w.seeds[n.ID] = true
	return nil
}

// reach records node n reached from parent over via; it returns the node
// when it is new (to be expanded next), nil when it was known or the walk is full.
func (w *walker) reach(n Node, parent *Node, via Via) *Node {
	weight := certaintyWeight[via.Certainty]
	if via.Kind == "db_shared" {
		weight *= sharedTableWeight
	}
	score := math.Round(parent.Score*weight*depthDecay*1000) / 1000
	via.From, via.Cross = parent.ID, n.SourceID != parent.SourceID
	if old, ok := w.nodes[n.ID]; ok {
		if !w.seeds[n.ID] && score > old.Score && parent.Depth+1 == old.Depth {
			old.Score, old.Via = score, &via
		}
		return nil
	}
	if len(w.nodes) >= w.maxLen-w.reserve {
		w.trunc = true
		return nil
	}
	n.Depth, n.Score, n.Via, n.Hint = parent.Depth+1, score, &via, parent.Hint
	w.nodes[n.ID] = &n
	w.order = append(w.order, n.ID)
	return &n
}

type edgeRow struct {
	fromFile  int64
	fromSym   sql.NullInt64
	toFile    sql.NullInt64
	fileLevel bool // to_symbol IS NULL
	kind      string
	certainty string
	line      sql.NullInt64
	detail    string
	// passOn: the importer re-exports the changed symbols (see walker.passOn).
	passOn bool
}

// incoming lists the edges that point at node n: for a symbol the edges to
// it, plus the import edges into its file that take its name (bindsTarget);
// for a barrel reached from changed symbols the imports of it that take one
// of them; for any other file every edge into it.
func (w *walker) incoming(n *Node) ([]edgeRow, error) {
	base := `SELECT e.from_file, e.from_symbol, e.to_file, e.to_symbol IS NULL, e.kind, e.certainty, e.site_line, COALESCE(e.detail_json,'{}') FROM edges e
		JOIN files f ON f.id = e.from_file WHERE f.snapshot_id IN (` + w.in + `) AND `
	var q string
	args := append([]any{}, w.snaps...)
	var targets map[int64]bool
	switch {
	case n.SymbolID == 0 && len(w.passOn[n.ID]) > 0:
		targets = w.passOn[n.ID]
		q, args = base+`e.to_file = ? AND e.to_symbol IS NULL AND e.kind IN ('import','submodule')`, append(args, n.FileID)
	case n.SymbolID == 0:
		q, args = base+`e.to_file = ?`, append(args, n.FileID)
	case w.syms[n.SymbolID].exported:
		targets = map[int64]bool{n.SymbolID: true}
		q = base + `(e.to_symbol = ? OR (e.to_file = ? AND e.to_symbol IS NULL AND e.kind IN ('import','submodule')))`
		args = append(args, n.SymbolID, n.FileID)
	default:
		q, args = base+`e.to_symbol = ?`, append(args, n.SymbolID)
	}
	rows, err := w.db.QueryContext(w.ctx, q+` ORDER BY e.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("incoming edges of %s: %w", n.ID, err)
	}
	defer rows.Close()
	var out []edgeRow
	for rows.Next() {
		var e edgeRow
		if err := rows.Scan(&e.fromFile, &e.fromSym, &e.toFile, &e.fileLevel, &e.kind, &e.certainty, &e.line, &e.detail); err != nil {
			return nil, err
		}
		if targets != nil && e.fileLevel {
			keep, cert, passOn := w.bindsTarget(e, targets)
			if !keep {
				continue
			}
			e.certainty, e.passOn = cert, passOn
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// importBinds is what an import edge binds (extract.Version 9 detail_json).
type importBinds struct {
	Names     *[]string `json:"names"`   // nil: extracted before names were kept
	Symbols   []string  `json:"symbols"` // symbol paths the names resolve to
	Open      bool      `json:"open"`
	Star      bool      `json:"star"`
	Reexports bool      `json:"reexports"`
	Form      string    `json:"form"`
}

// bindsTarget decides whether a file-level import edge reaches one of the
// changed symbols targets: kept "static" when it takes one by name (a named
// or aliased import, default, a namespace member ns.x, through re-exports)
// or re-exports all (`export * from`); kept as file_import when the module
// is used whole or the extraction kept no names; dropped when it takes other
// names only (or none — a side-effect import). passOn: it exports the names
// again, so its own importers are filtered the same way.
func (w *walker) bindsTarget(e edgeRow, targets map[int64]bool) (keep bool, certainty string, passOn bool) {
	var b importBinds
	if err := json.Unmarshal([]byte(e.detail), &b); err != nil || b.Names == nil {
		return true, CertaintyFileImport, b.Form == "reexport"
	}
	for id := range targets {
		s := w.syms[id]
		_, name, _ := strings.Cut(s.path, "#")
		// resolved to it, or (a name that did not resolve) taken by name from its own file
		if slices.Contains(b.Symbols, s.path) || s.fileID == e.toFile.Int64 && slices.Contains(*b.Names, name) {
			return true, e.certainty, b.Reexports
		}
	}
	switch {
	case b.Star:
		return true, e.certainty, true
	case b.Open:
		return true, CertaintyFileImport, b.Reexports
	}
	return false, "", false
}

// walk runs the breadth-first walk from the seeds up to depth.
func (w *walker) walk(depth int) error {
	return w.walkFrom(append([]string{}, w.order...), depth, true)
}

// walkFrom expands frontier breadth-first up to depth. In the main phase a
// shared-table node is not walked on when Trim.ExpandShared is off; it is
// held for the folded phase.
func (w *walker) walkFrom(frontier []string, depth int, mainPhase bool) error {
	for len(frontier) > 0 {
		var next []string
		for _, id := range frontier {
			n := w.nodes[id]
			if n.Depth >= depth || w.leaf[id] {
				continue
			}
			if mainPhase && !Trim.ExpandShared && n.Via != nil && n.Via.Kind == "db_shared" {
				w.held = append(w.held, id)
				continue
			}
			added, err := w.expand(n)
			if err != nil {
				return err
			}
			next = append(next, added...)
		}
		frontier = next
	}
	return nil
}

func (w *walker) expand(n *Node) ([]string, error) {
	if w.carried(n) {
		return nil, nil
	}
	edges, err := w.incoming(n)
	if err != nil {
		return nil, err
	}
	var added []string
	fold := w.fieldFanout(n, edges)
	for _, e := range edges {
		m, err := w.makeNode(e.fromFile, e.fromSym.Int64)
		if err != nil {
			return nil, err
		}
		if m.ID == n.ID || m.FileID == n.FileID && n.SymbolID == 0 {
			continue // a file's own symbols do not depend on the file
		}
		if m.Test && w.onOtherPath(n) {
			continue // another path's tests test that path, not the change
		}
		via := Via{Kind: e.kind, Certainty: e.certainty, Line: int(e.line.Int64), Detail: edgeDetail(e.kind, e.detail)}
		if e.passOn && m.SymbolID == 0 {
			w.passSymbols(m.ID, n)
		}
		if fold {
			w.pending = append(w.pending, pendingReach{node: m, parent: n, via: via})
			continue
		}
		if r := w.reach(m, n, via); r != nil {
			added = append(added, r.ID)
		}
	}
	return added, nil
}

// carried says file node n need not be walked on: an import took a changed
// symbol from it by name (not re-exported), and the symbols of n that use
// that name are reached from the same changed symbol (a call). They carry the
// walk; every other edge into the file — its other exports and their users —
// is about code the change does not touch (a hooks file importing one API
// call would otherwise bring every importer of every hook).
func (w *walker) carried(n *Node) bool {
	if n.SymbolID != 0 || n.Via == nil || n.Via.Kind != "import" || n.Via.Certainty != "static" || len(w.passOn[n.ID]) > 0 {
		return false
	}
	parent := w.nodes[n.Via.From]
	if parent == nil || parent.SymbolID == 0 {
		return false
	}
	for _, id := range w.order {
		m := w.nodes[id]
		if m.FileID == n.FileID && m.SymbolID != 0 && m.Via != nil && m.Via.From == parent.ID {
			return true
		}
	}
	return false
}

// passSymbols marks file node id as re-exporting the changed symbols of n
// (n itself, or the symbols barrel n passes on).
func (w *walker) passSymbols(id string, n *Node) {
	set := w.passOn[id]
	if set == nil {
		set = map[int64]bool{}
		w.passOn[id] = set
	}
	if n.SymbolID != 0 {
		set[n.SymbolID] = true
		return
	}
	for s := range w.passOn[n.ID] {
		set[s] = true
	}
}

// edgeDetail is the short human text of an edge's detail_json.
func edgeDetail(kind, raw string) string {
	var d struct {
		Spec    string `json:"spec"`
		Method  string `json:"method"`
		URL     string `json:"url"`
		Pattern string `json:"pattern"`
		Table   string `json:"table"`
		Op      string `json:"op"`
		Name    string `json:"name"`
	}
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return ""
	}
	switch kind {
	case "http":
		return strings.TrimSpace(d.Method + " " + d.URL + " → " + d.Pattern)
	case "db", "db_shared":
		return strings.TrimSpace(d.Op + " " + d.Table)
	case "import", "submodule":
		return d.Spec
	}
	return d.Name
}

// sharedTables adds, for every seed, the other users of the tables it
// reads or writes (no direct edge between them, so a lower score).
func (w *walker) sharedTables() error {
	for _, id := range append([]string{}, w.order...) {
		if !w.seeds[id] {
			continue
		}
		if err := w.sharedTablesOf(w.nodes[id]); err != nil {
			return err
		}
	}
	return nil
}

func (w *walker) sharedTablesOf(seed *Node) error {
	col, arg := "from_file", seed.FileID
	if seed.SymbolID != 0 {
		col, arg = "from_symbol", seed.SymbolID
	}
	rows, err := w.db.QueryContext(w.ctx, `SELECT to_file, json_extract(detail_json, '$.table'), MIN(certainty),
		MAX(COALESCE(json_extract(detail_json, '$.op'), '') IN ('insert','update','delete')) FROM edges
		WHERE kind = 'db' AND `+col+` = ? AND json_extract(detail_json, '$.table') IS NOT NULL GROUP BY 1, 2 ORDER BY 1, 2`, arg)
	if err != nil {
		return fmt.Errorf("tables of %s: %w", seed.ID, err)
	}
	type use struct {
		file      int64
		table     string
		certainty string
		writes    bool
	}
	var uses []use
	for rows.Next() {
		var u use
		if err := rows.Scan(&u.file, &u.table, &u.certainty, &u.writes); err != nil {
			rows.Close()
			return err
		}
		uses = append(uses, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, u := range uses {
		if err := w.tableUsers(seed, u.file, u.table, u.certainty, u.writes); err != nil {
			return err
		}
	}
	return nil
}

func (w *walker) tableUsers(seed *Node, tableFile int64, table, certainty string, seedWrites bool) error {
	rows, err := w.db.QueryContext(w.ctx, `SELECT e.from_file, e.from_symbol, e.certainty, e.site_line, e.detail_json,
		COALESCE(json_extract(e.detail_json, '$.op'), '') IN ('insert','update','delete') FROM edges e
		JOIN files f ON f.id = e.from_file WHERE f.snapshot_id IN (`+w.in+`) AND e.kind = 'db' AND e.to_file = ?
		AND json_extract(e.detail_json, '$.table') = ? ORDER BY e.id`, append(append([]any{}, w.snaps...), tableFile, table)...)
	if err != nil {
		return fmt.Errorf("users of table %s: %w", table, err)
	}
	type userEdge struct {
		edgeRow
		writes bool
	}
	var edges []userEdge
	files := map[int64]bool{}
	for rows.Next() {
		var e userEdge
		if err := rows.Scan(&e.fromFile, &e.fromSym, &e.certainty, &e.line, &e.detail, &e.writes); err != nil {
			rows.Close()
			return err
		}
		edges = append(edges, e)
		files[e.fromFile] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	limit, err := w.tableUserCap()
	if err != nil {
		return err
	}
	common := limit > 0 && len(files) > limit
	for _, e := range edges {
		m, err := w.makeNode(e.fromFile, e.fromSym.Int64)
		if err != nil {
			return err
		}
		if m.FileID == seed.FileID {
			continue
		}
		cert := weaker(certainty, e.certainty)
		via := Via{Kind: "db_shared", Certainty: cert, Line: int(e.line.Int64), Detail: edgeDetail("db", e.detail)}
		if common || Trim.FoldReadOnly && !seedWrites && !e.writes {
			w.pending = append(w.pending, pendingReach{node: m, parent: seed, via: via})
			continue
		}
		w.reach(m, seed, via)
	}
	return nil
}

func weaker(a, b string) string {
	if certaintyWeight[a] <= certaintyWeight[b] {
		return a
	}
	return b
}

// uses lists the files and symbols the seeds import or call (one hop
// forward), outside the reached set, strongest first.
func (w *walker) uses() ([]Node, error) {
	out := []Node{}
	seen := map[string]bool{}
	for _, id := range w.order {
		if !w.seeds[id] {
			continue
		}
		edges, err := w.outgoing(w.nodes[id])
		if err != nil {
			return nil, err
		}
		for _, e := range edges {
			m, err := w.makeNode(e.toFile, e.toSym.Int64)
			if err != nil {
				return nil, err
			}
			if _, known := w.nodes[m.ID]; known || seen[m.ID] || m.FileID == w.nodes[id].FileID {
				continue
			}
			seen[m.ID] = true
			parent := w.nodes[id]
			m.Depth, m.Score = 1, math.Round(certaintyWeight[e.certainty]*depthDecay*1000)/1000
			m.Via = &Via{From: parent.ID, Kind: e.kind, Certainty: e.certainty, Line: int(e.line.Int64), Detail: edgeDetail(e.kind, e.detail), Cross: m.SourceID != parent.SourceID}
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out, nil
}

type outEdge struct {
	toFile    int64
	toSym     sql.NullInt64
	kind      string
	certainty string
	line      sql.NullInt64
	detail    string
}

// outgoing lists the edges leaving a seed (its symbol, or any part of its file).
func (w *walker) outgoing(n *Node) ([]outEdge, error) {
	col, arg := "from_file", n.FileID
	if n.SymbolID != 0 {
		col, arg = "from_symbol", n.SymbolID
	}
	rows, err := w.db.QueryContext(w.ctx, `SELECT to_file, to_symbol, kind, certainty, site_line, COALESCE(detail_json,'{}') FROM edges
		WHERE `+col+` = ? AND to_file IS NOT NULL ORDER BY id`, arg)
	if err != nil {
		return nil, fmt.Errorf("outgoing edges of %s: %w", n.ID, err)
	}
	defer rows.Close()
	var out []outEdge
	for rows.Next() {
		var e outEdge
		if err := rows.Scan(&e.toFile, &e.toSym, &e.kind, &e.certainty, &e.line, &e.detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// result returns the seeds, the reached nodes shown first and the folded
// ones ("더 보기"), each by depth, score, path.
func (w *walker) result() (seeds, nodes, more []Node) {
	seeds, nodes, more = []Node{}, []Node{}, []Node{}
	for _, id := range w.order {
		n := *w.nodes[id]
		switch {
		case w.seeds[id]:
			seeds = append(seeds, n)
		case w.main != nil && !w.main[id] || n.Score < Trim.MinScore:
			more = append(more, n)
		default:
			nodes = append(nodes, n)
		}
	}
	sortNodes(nodes)
	sortNodes(more)
	return seeds, nodes, more
}

func sortNodes(nodes []Node) {
	sort.SliceStable(nodes, func(i, j int) bool {
		a, b := nodes[i], nodes[j]
		if a.Depth != b.Depth {
			return a.Depth < b.Depth
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.Path+a.Symbol < b.Path+b.Symbol
	})
}
