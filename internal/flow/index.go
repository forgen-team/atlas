// Package flow computes the flow views (흐름 화면) from the extracted code
// graph, without an LLM: the system flow (repositories → APIs → services →
// tables), the flow of one business area (screens → routes → handlers →
// tables, left to right) and the trace of one feature (a screen file or a
// route followed through http, calls and table use).
//
// Every read works on an in-memory index of the latest extracted snapshots
// (files, symbols, routes, tables and the call/http/db edges). The index is
// built once per workspace database and kept until the latest snapshots or
// the last graph run change. Results are sorted on fixed keys, so the same
// data always gives the same answer.
package flow

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
	"github.com/forgen-team/atlas/internal/filerole"
)

// ErrNotFound is returned for an unknown area, file or route.
var ErrNotFound = errors.New("not found")

// ErrBadInput is returned when a trace names neither a file nor a route.
var ErrBadInput = errors.New("give file=<source>:<path> or route=<source>:<METHOD> <path>")

// latestExtracted selects the newest done snapshot of each enabled source
// when it has been extracted (the same rule as internal/graph).
const latestExtracted = `SELECT s.id FROM snapshots s JOIN sources src ON src.id = s.source_id
	WHERE src.enabled = 1 AND s.status = 'done' AND EXISTS (SELECT 1 FROM extract_runs r WHERE r.snapshot_id = s.id)
	AND s.id = (SELECT s2.id FROM snapshots s2 WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1)`

// serverFrameworks reports whether a routes.framework value is a back-end
// router (graph.serverFrameworks, from the rule packs).
var serverFrameworks = rulepack.IsServerFramework

type source struct {
	id, name, role string
	files, routes  int
	roleFiles      map[string]int // component role → files, for the source role
}

type component struct {
	id, name, sourceID, areaID, role string
	files                            int
	owners                           []string // top people of the component (graph detail)
}

type file struct {
	id       int64
	path     string
	sourceID string
	hash     string // content hash (route spans read the blob)
	comp     string // component id ("" = none)
}

type symbol struct {
	id         int64
	fileID     int64
	name, path string // path is "file#Symbol.path" (links to_id)
	kind       string
	line       int
}

type route struct {
	id           int64
	fileID       int64
	method, path string
	framework    string
	handler      int64 // 0 = unknown
	server       bool
	title        string // client routes: human-written name (routes.title)
	callers      int    // http edges into it
}

type httpEdge struct {
	fromFile, fromSym int64
	route             int64
	line              int
	method, url       string
	certainty         string // edges.certainty (string_match …)
	// unnamed: crosses repositories on the path alone (detail unnamed).
	unnamed bool
}

type importEdge struct {
	from, to int64
	count    int
}

type callSite struct {
	to   int64
	line int
}

type dbEdge struct {
	fromFile, fromSym int64 // fromSym 0 = file level
	table             string
	tableFile         int64
	op                string // select | insert | update | delete | merge | "" (identifier use)
	certainty         string // edges.certainty: static (identifier) | string_match (query string)
}

// index is the read model of one workspace's latest snapshots.
type index struct {
	key         string
	sources     []*source // by name
	srcByID     map[string]*source
	srcByName   map[string]*source
	comps       map[string]*component
	files       map[int64]*file
	fileByPath  map[string]int64 // source id + "\x00" + path → file
	symbols     map[int64]*symbol
	fileSyms    map[int64][]int64            // file → symbols by line
	methods     map[int64]map[string][]int64 // file → method/function name → symbols
	routes      map[int64]*route
	fileRoutes  map[int64][]int64
	httpBySym   map[int64][]httpEdge
	httpByFile  map[int64][]httpEdge
	httpByRt    map[int64][]httpEdge
	calls       map[int64][]int64    // symbol → called symbols (sorted, unique)
	callSites   map[int64][]callSite // symbol → calls with their line
	fileCalls   map[int64][]int64    // file-level calls (no calling symbol)
	fileImports map[int64][]int64    // file → imported files (sorted, unique)
	dbBySym     map[int64][]dbEdge
	dbByFile    map[int64][]dbEdge
	imports     []importEdge     // import edges between files of different sources
	tables      map[string]int64 // table key (source id + "\x00" + name) → declaring file
	tableDefs   map[string]tableDef
	areas       map[string]*area
	screens     map[int64]bool       // front-end screen files, see isScreen
	menus       map[string]menuLabel // client path → menu entry (first by file, line)
	headings    map[int64]string     // file → first <h1>/<title> text
	titled      map[int64]*route     // screen file → its titled client route with the lowest id (ownName)
	actions     map[int64][]action   // file → screen actions in line order
	parents     map[int64][]int64    // file → files whose template draws it
	erd         *erdMaterials        // light index: the stored relation materials it was read with

	noise         *filerole.Filter // nil = everything kept
	hiddenFiles   int              // files left out as noise
	hiddenSources int              // repositories left out (doc / config repositories)

	logOnce sync.Once
	logs    map[string]bool // append-only record tables (logTables, lazy)

	tableFilesOnce sync.Once
	tableFiles     map[int64]bool // files that declare a table (seeds.go, lazy)

	upOnce sync.Once
	up     map[int64][]int64 // symbol → symbols calling it (makers.go, lazy)

	handlersOnce sync.Once
	handlers     map[int64]bool // files a deploy file declares as a handler (queue.go, lazy)
	handlersErr  error

	importersOnce sync.Once
	importers     map[int64][]int64 // file → files importing it (makers.go importersOf, lazy)
	eventsOnce    sync.Once
	events        *eventHandoffs // event hand-offs (events.go, lazy)
	eventsErr     error

	spanMu sync.Mutex
	spans  map[int64]map[int64]span // route file → route → registration lines (lazy)
}

// tableDef is what db_tables says about a table besides its file.
type tableDef struct {
	line    int
	columns []string // column names (the db name when given), in order
	marks   []string // per column: pk | fk | nn (not null) | "" — the strongest key mark
	refs    []string // tables (db names) its foreign keys point at, in column order, distinct
}

type area struct {
	id, name  string
	band      string // core | support | foundation | ""
	confirmed bool
	comps     []string // component ids, sorted
	files     int
}

func tableKey(sourceID, name string) string { return sourceID + "\x00" + name }
func pathKey(sourceID, p string) string     { return sourceID + "\x00" + p }

// slot is one cached index: a database read with or without the noise.
type slot struct {
	db    *sql.DB
	noise bool
}

var cache = struct {
	sync.Mutex
	byDB     map[slot]*index
	light    map[slot]*index // buildLight indexes with their relation materials (erd_store.go)
	building map[buildKey]*building
}{byDB: map[slot]*index{}, light: map[slot]*index{}, building: map[buildKey]*building{}}

// building is an index being built: callers asking for the same one wait for
// it, nobody else does (the lock is not held while it builds).
type building struct {
	done    chan struct{}
	ix      *index
	err     error
	dropped bool // its database was let go meanwhile (Forget): not kept
}

type buildKey struct {
	light bool
	at    slot
	key   string
}

// cacheKey changes when the latest snapshots or the graph run change, and
// when people edit areas without a graph rerun (a new area such as 공통 기반,
// a rename or band, a component pinned to an area or let go): the areas and
// the pins are small tables, read whole.
func cacheKey(ctx context.Context, db *sql.DB) (string, error) {
	var snaps, graphAt, areas, pins string
	err := db.QueryRowContext(ctx, `SELECT COALESCE((SELECT group_concat(id, ',') FROM (`+latestExtracted+` ORDER BY s.id)), ''),
		COALESCE((SELECT group_concat(snapshot_group || '@' || finished_at, ';') FROM graph_runs), ''),
		COALESCE((SELECT group_concat(id || '/' || name || '/' || confirmed || '/' || band, ';') FROM (SELECT id, name, confirmed, band FROM areas ORDER BY id)), ''),
		COALESCE((SELECT group_concat(component_id || '=' || area_id, ';') FROM (SELECT component_id, area_id FROM area_pins ORDER BY component_id)), '')`).
		Scan(&snaps, &graphAt, &areas, &pins)
	if err != nil {
		return "", fmt.Errorf("flow cache key: %w", err)
	}
	return snaps + "|" + graphAt + "|" + areas + "|" + pins, nil
}

// load returns the workspace's index, building it when the data changed.
// Unless ctx asks for the noise (filerole.WithNoise), test and generated
// files, doc repositories and excluded paths are not in the index.
func load(ctx context.Context, db *sql.DB) (*index, error) {
	key, nf, err := indexKey(ctx, db)
	if err != nil {
		return nil, err
	}
	return cached(false, slot{db, nf == nil}, key, func() (*index, error) { return build(ctx, db, nf) })
}

// indexKey is the cache key of the index ctx asks for, and its noise filter.
func indexKey(ctx context.Context, db *sql.DB) (string, *filerole.Filter, error) {
	key, err := cacheKey(ctx, db)
	if err != nil {
		return "", nil, err
	}
	nf, err := filerole.ForContext(ctx, db)
	if err != nil {
		return "", nil, err
	}
	return key + "|" + nf.Key(), nf, nil
}

// Forget lets go of the indexes built from db (a closed workspace database:
// a replaced copy would otherwise keep its old index in memory).
func Forget(db *sql.DB) {
	cache.Lock()
	defer cache.Unlock()
	for _, by := range []map[slot]*index{cache.byDB, cache.light} {
		for at := range by {
			if at.db == db {
				delete(by, at)
			}
		}
	}
	for bk, b := range cache.building {
		if bk.at.db == db {
			b.dropped = true
		}
	}
}

// cached returns the index of a cache slot when its key matches, else builds
// and keeps a new one (mk may return nil: nothing to keep). One build runs
// per slot and key; the cache is not locked meanwhile, so other workspaces
// and Ready do not wait for it.
func cached(light bool, at slot, key string, mk func() (*index, error)) (*index, error) {
	bk := buildKey{light, at, key}
	cache.Lock()
	by := cache.byDB
	if light {
		by = cache.light
	}
	if ix := by[at]; ix != nil && ix.key == key {
		cache.Unlock()
		return ix, nil
	}
	if b := cache.building[bk]; b != nil {
		cache.Unlock()
		<-b.done
		return b.ix, b.err
	}
	b := &building{done: make(chan struct{})}
	cache.building[bk] = b
	cache.Unlock()

	ix, err := mk()
	if err == nil && ix != nil {
		ix.key = key
	} else {
		ix = nil
	}
	cache.Lock()
	if ix != nil && !b.dropped {
		by[at] = ix
	}
	delete(cache.building, bk)
	cache.Unlock()
	b.ix, b.err = ix, err
	close(b.done)
	return ix, err
}

// Ready reports whether the index the reads of ctx need is built and current,
// without building it.
func Ready(ctx context.Context, db *sql.DB) (bool, error) {
	key, nf, err := indexKey(ctx, db)
	if err != nil {
		return false, err
	}
	cache.Lock()
	defer cache.Unlock()
	ix := cache.byDB[slot{db, nf == nil}]
	return ix != nil && ix.key == key, nil
}

func newIndex(nf *filerole.Filter) *index {
	return &index{srcByID: map[string]*source{}, srcByName: map[string]*source{}, comps: map[string]*component{}, files: map[int64]*file{},
		fileByPath: map[string]int64{}, symbols: map[int64]*symbol{}, fileSyms: map[int64][]int64{}, methods: map[int64]map[string][]int64{},
		routes: map[int64]*route{}, fileRoutes: map[int64][]int64{}, httpBySym: map[int64][]httpEdge{}, httpByFile: map[int64][]httpEdge{},
		httpByRt: map[int64][]httpEdge{}, calls: map[int64][]int64{}, callSites: map[int64][]callSite{}, fileCalls: map[int64][]int64{},
		fileImports: map[int64][]int64{}, dbBySym: map[int64][]dbEdge{}, dbByFile: map[int64][]dbEdge{}, tables: map[string]int64{}, tableDefs: map[string]tableDef{},
		areas: map[string]*area{}, spans: map[int64]map[int64]span{}, screens: map[int64]bool{}, titled: map[int64]*route{}, noise: nf,
		menus: map[string]menuLabel{}, headings: map[int64]string{}, actions: map[int64][]action{}, parents: map[int64][]int64{}}
}

func build(ctx context.Context, db *sql.DB, nf *filerole.Filter) (*index, error) {
	ix := newIndex(nf)
	return ix, ix.run(ctx, db, ix.loadSources, ix.loadComponents, ix.loadFiles, ix.loadSymbols, ix.loadRoutes,
		ix.loadTables, ix.loadHTTP, ix.loadCalls, ix.loadDB, ix.loadImports, ix.loadAreas, ix.loadLabels, ix.loadActions, ix.loadParents)
}

// buildLight reads what a relation view laid from stored materials needs:
// repositories, components, files, tables and areas (no symbols or edges).
func buildLight(ctx context.Context, db *sql.DB, nf *filerole.Filter) (*index, error) {
	ix := newIndex(nf)
	return ix, ix.run(ctx, db, ix.loadSources, ix.loadComponents, ix.loadFiles, ix.loadTables, ix.loadAreas)
}

func (ix *index) run(ctx context.Context, db *sql.DB, steps ...func(context.Context, *sql.DB) error) error {
	for _, step := range steps {
		if err := step(ctx, db); err != nil {
			return err
		}
	}
	ix.finish()
	return nil
}

func (ix *index) loadSources(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT s.source_id, src.name FROM snapshots s JOIN sources src ON src.id = s.source_id
		WHERE s.id IN (`+latestExtracted+`) ORDER BY src.name, s.source_id`)
	if err != nil {
		return fmt.Errorf("flow sources: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		s := &source{roleFiles: map[string]int{}}
		if err := rows.Scan(&s.id, &s.name); err != nil {
			return err
		}
		if ix.noise.RepoRole(s.id) != filerole.RepoCode {
			ix.hiddenSources++
			continue
		}
		ix.sources = append(ix.sources, s)
		ix.srcByID[s.id] = s
		ix.srcByName[s.name] = s
	}
	return rows.Err()
}

func (ix *index) loadComponents(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT id, name, COALESCE(source_id,''), COALESCE(area_id,''), files,
		COALESCE(json_extract(detail_json, '$.role'), ''), COALESCE(json_extract(detail_json, '$.people'), '[]') FROM components ORDER BY id`)
	if err != nil {
		return fmt.Errorf("flow components: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		c := &component{}
		var people string
		if err := rows.Scan(&c.id, &c.name, &c.sourceID, &c.areaID, &c.files, &c.role, &people); err != nil {
			return err
		}
		var list []struct {
			DisplayName string `json:"displayName"`
		}
		if err := json.Unmarshal([]byte(people), &list); err != nil {
			return fmt.Errorf("component %s people: %w", c.id, err)
		}
		for _, p := range list {
			c.owners = append(c.owners, p.DisplayName)
		}
		ix.comps[c.id] = c
		if s := ix.srcByID[c.sourceID]; s != nil && c.role != "" {
			s.roleFiles[c.role] += max(c.files, 1)
		}
	}
	return rows.Err()
}

// loadFiles reads the latest code files and maps each to its component by
// the longest component path prefix of its source.
func (ix *index) loadFiles(ctx context.Context, db *sql.DB) error {
	prefixes := map[[2]string]string{} // (source, prefix) → component
	rows, err := db.QueryContext(ctx, `SELECT component_id, source_id, path_prefix FROM component_files ORDER BY component_id, path_prefix`)
	if err != nil {
		return fmt.Errorf("flow component files: %w", err)
	}
	for rows.Next() {
		var comp, src, prefix string
		if err := rows.Scan(&comp, &src, &prefix); err != nil {
			rows.Close()
			return err
		}
		prefix = strings.Trim(prefix, "/")
		if prefix == "." {
			prefix = ""
		}
		prefixes[[2]string{src, prefix}] = comp
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = db.QueryContext(ctx, `SELECT f.id, f.path, s.source_id, f.content_hash FROM files f JOIN snapshots s ON s.id = f.snapshot_id
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND f.excluded_reason IS NULL`)
	if err != nil {
		return fmt.Errorf("flow files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		f := &file{}
		if err := rows.Scan(&f.id, &f.path, &f.sourceID, &f.hash); err != nil {
			return err
		}
		if ix.srcByID[f.sourceID] == nil || ix.noise.Code(f.sourceID, f.path) != "" {
			ix.hiddenFiles++
			continue
		}
		f.comp = ownerOf(prefixes, f.sourceID, f.path)
		ix.files[f.id] = f
		ix.fileByPath[pathKey(f.sourceID, f.path)] = f.id
		if s := ix.srcByID[f.sourceID]; s != nil {
			s.files++
		}
	}
	return rows.Err()
}

// ownerOf walks the path up to the source root and returns the first
// component prefix found (the longest).
func ownerOf(prefixes map[[2]string]string, src, p string) string {
	for cur := p; ; cur = path.Dir(cur) {
		if cur == "." || cur == "/" {
			return prefixes[[2]string{src, ""}]
		}
		if c, ok := prefixes[[2]string{src, cur}]; ok {
			return c
		}
	}
}

func (ix *index) loadSymbols(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT y.id, y.file_id, y.name, y.symbol_path, y.kind, COALESCE(y.start_line, 0) FROM symbols y
		JOIN files f ON f.id = y.file_id WHERE f.snapshot_id IN (`+latestExtracted+`) ORDER BY y.file_id, y.start_line, y.id`)
	if err != nil {
		return fmt.Errorf("flow symbols: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		s := &symbol{}
		if err := rows.Scan(&s.id, &s.fileID, &s.name, &s.path, &s.kind, &s.line); err != nil {
			return err
		}
		if ix.files[s.fileID] == nil {
			continue
		}
		ix.symbols[s.id] = s
		ix.fileSyms[s.fileID] = append(ix.fileSyms[s.fileID], s.id)
		if s.kind == "method" || s.kind == "function" {
			m := ix.methods[s.fileID]
			if m == nil {
				m = map[string][]int64{}
				ix.methods[s.fileID] = m
			}
			m[s.name] = append(m[s.name], s.id)
		}
	}
	return rows.Err()
}

func (ix *index) loadRoutes(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT r.id, r.file_id, COALESCE(r.method,''), r.path_pattern, COALESCE(r.framework,''), COALESCE(r.handler_symbol, 0),
		COALESCE(r.title, '') FROM routes r JOIN files f ON f.id = r.file_id WHERE f.snapshot_id IN (`+latestExtracted+`) ORDER BY r.id`)
	if err != nil {
		return fmt.Errorf("flow routes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		r := &route{}
		if err := rows.Scan(&r.id, &r.fileID, &r.method, &r.path, &r.framework, &r.handler, &r.title); err != nil {
			return err
		}
		f := ix.files[r.fileID]
		if f == nil {
			continue
		}
		if ix.symbols[r.handler] == nil {
			r.handler = 0
		}
		r.method = strings.ToUpper(r.method)
		r.server = serverFrameworks(r.framework)
		ix.routes[r.id] = r
		ix.fileRoutes[r.fileID] = append(ix.fileRoutes[r.fileID], r.id)
		if r.server {
			ix.srcByID[f.sourceID].routes++
		}
	}
	return rows.Err()
}

func (ix *index) loadTables(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT t.file_id, t.name, t.columns_json, COALESCE(t.line, 0) FROM db_tables t JOIN files f ON f.id = t.file_id
		WHERE f.snapshot_id IN (`+latestExtracted+`) ORDER BY t.id`)
	if err != nil {
		return fmt.Errorf("flow tables: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var fid int64
		var name, cols string
		var line int
		if err := rows.Scan(&fid, &name, &cols, &line); err != nil {
			return err
		}
		f := ix.files[fid]
		if f == nil {
			continue
		}
		if _, ok := ix.tables[tableKey(f.sourceID, name)]; ok {
			continue
		}
		def, err := parseTableDef(cols, line)
		if err != nil {
			return fmt.Errorf("table %s columns: %w", name, err)
		}
		ix.tables[tableKey(f.sourceID, name)] = fid
		ix.tableDefs[tableKey(f.sourceID, name)] = def
	}
	return rows.Err()
}

func parseTableDef(cols string, line int) (tableDef, error) {
	var list []struct {
		Name    string `json:"name"`
		DBName  string `json:"dbName"`
		PK      bool   `json:"pk"`
		NotNull bool   `json:"notNull"`
		Ref     *struct {
			Table string `json:"table"`
		} `json:"ref"`
	}
	if err := json.Unmarshal([]byte(cols), &list); err != nil {
		return tableDef{}, err
	}
	def := tableDef{line: line, columns: make([]string, 0, len(list)), marks: make([]string, 0, len(list))}
	for _, c := range list {
		def.columns = append(def.columns, cmp.Or(c.DBName, c.Name))
		mark := ""
		switch {
		case c.PK:
			mark = MarkPK
		case c.Ref != nil:
			mark = MarkFK
		case c.NotNull:
			mark = MarkNotNull
		}
		def.marks = append(def.marks, mark)
		if c.Ref != nil && c.Ref.Table != "" && !slices.Contains(def.refs, c.Ref.Table) {
			def.refs = append(def.refs, c.Ref.Table)
		}
	}
	return def, nil
}

// edgeRows runs an edges query restricted to the latest files (from side).
func edgeRows(ctx context.Context, db *sql.DB, cols, kinds string) (*sql.Rows, error) {
	return db.QueryContext(ctx, `SELECT `+cols+` FROM edges e JOIN files f ON f.id = e.from_file
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND e.kind IN (`+kinds+`) ORDER BY e.id`)
}

func (ix *index) loadHTTP(ctx context.Context, db *sql.DB) error {
	rows, err := edgeRows(ctx, db, `e.from_file, COALESCE(e.from_symbol, 0), COALESCE(json_extract(e.detail_json, '$.route'), 0),
		COALESCE(e.site_line, 0), COALESCE(json_extract(e.detail_json, '$.method'), ''), COALESCE(json_extract(e.detail_json, '$.url'), ''),
		COALESCE(e.certainty, ''), COALESCE(json_extract(e.detail_json, '$.unnamed'), 0)`, `'http'`)
	if err != nil {
		return fmt.Errorf("flow http edges: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var h httpEdge
		if err := rows.Scan(&h.fromFile, &h.fromSym, &h.route, &h.line, &h.method, &h.url, &h.certainty, &h.unnamed); err != nil {
			return err
		}
		r, f := ix.routes[h.route], ix.files[h.fromFile]
		if r == nil || f == nil {
			continue
		}
		if ix.symbols[h.fromSym] == nil {
			h.fromSym = 0
		}
		h.method = strings.ToUpper(h.method)
		r.callers++
		ix.httpByFile[h.fromFile] = append(ix.httpByFile[h.fromFile], h)
		ix.httpByRt[h.route] = append(ix.httpByRt[h.route], h)
		if h.fromSym != 0 {
			ix.httpBySym[h.fromSym] = append(ix.httpBySym[h.fromSym], h)
		}
	}
	return rows.Err()
}

func (ix *index) loadCalls(ctx context.Context, db *sql.DB) error {
	rows, err := edgeRows(ctx, db, `e.from_file, COALESCE(e.from_symbol, 0), COALESCE(e.to_symbol, 0), COALESCE(e.site_line, 0)`, `'call_resolved','call_name_only'`)
	if err != nil {
		return fmt.Errorf("flow call edges: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var fromFile, from, to int64
		var line int
		if err := rows.Scan(&fromFile, &from, &to, &line); err != nil {
			return err
		}
		if to == 0 || ix.symbols[to] == nil || ix.files[fromFile] == nil {
			continue
		}
		if from == 0 || ix.symbols[from] == nil {
			ix.fileCalls[fromFile] = append(ix.fileCalls[fromFile], to)
		} else if from != to {
			ix.calls[from] = append(ix.calls[from], to)
			ix.callSites[from] = append(ix.callSites[from], callSite{to, line})
		}
	}
	return rows.Err()
}

func (ix *index) loadDB(ctx context.Context, db *sql.DB) error {
	rows, err := edgeRows(ctx, db, `e.from_file, COALESCE(e.from_symbol, 0), COALESCE(json_extract(e.detail_json, '$.table'), ''),
		COALESCE(e.to_file, 0), COALESCE(json_extract(e.detail_json, '$.op'), ''), COALESCE(e.certainty, '')`, `'db'`)
	if err != nil {
		return fmt.Errorf("flow db edges: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var d dbEdge
		if err := rows.Scan(&d.fromFile, &d.fromSym, &d.table, &d.tableFile, &d.op, &d.certainty); err != nil {
			return err
		}
		if d.table == "" || ix.files[d.tableFile] == nil || ix.files[d.fromFile] == nil {
			continue
		}
		if ix.symbols[d.fromSym] == nil {
			d.fromSym = 0
		}
		ix.dbByFile[d.fromFile] = append(ix.dbByFile[d.fromFile], d)
		if d.fromSym != 0 {
			ix.dbBySym[d.fromSym] = append(ix.dbBySym[d.fromSym], d)
		}
	}
	return rows.Err()
}

func (ix *index) loadImports(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT e.from_file, e.to_file, COUNT(*) FROM edges e JOIN files f ON f.id = e.from_file
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND e.kind IN ('import','submodule') AND e.to_file IS NOT NULL GROUP BY 1, 2 ORDER BY 1, 2`)
	if err != nil {
		return fmt.Errorf("flow import edges: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var from, to int64
		var n int
		if err := rows.Scan(&from, &to, &n); err != nil {
			return err
		}
		a, b := ix.files[from], ix.files[to]
		if a == nil || b == nil {
			continue
		}
		ix.fileImports[from] = append(ix.fileImports[from], to)
		if a.sourceID != b.sourceID {
			ix.imports = append(ix.imports, importEdge{from, to, n})
		}
	}
	return rows.Err()
}

func (ix *index) loadAreas(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `SELECT id, name, confirmed, band FROM areas ORDER BY id`)
	if err != nil {
		return fmt.Errorf("flow areas: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		a := &area{}
		if err := rows.Scan(&a.id, &a.name, &a.confirmed, &a.band); err != nil {
			return err
		}
		ix.areas[a.id] = a
	}
	return rows.Err()
}

// finish sorts and dedupes the call lists, sets each source's role (the role
// of most of its component files) and fills the areas' components.
func (ix *index) finish() {
	for k, v := range ix.calls {
		slices.Sort(v)
		ix.calls[k] = slices.Compact(v)
	}
	for k, v := range ix.fileCalls {
		slices.Sort(v)
		ix.fileCalls[k] = slices.Compact(v)
	}
	for _, s := range ix.sources {
		s.role = "other"
		if s.roleFiles["be"] > 0 && s.roleFiles["fe"] > 0 {
			s.role = "be" // a full-stack repository (its screen components are fe, see fileRole)
			continue
		}
		best := 0
		for _, role := range sortedKeys(s.roleFiles) {
			if n := s.roleFiles[role]; n > best {
				s.role, best = role, n
			}
		}
	}
	for _, s := range ix.symbols {
		if s.kind == "component" {
			ix.screens[s.fileID] = true
		}
	}
	for _, r := range ix.routes {
		if r.server || r.handler == 0 {
			continue
		}
		fid := ix.symbols[r.handler].fileID
		ix.screens[fid] = true // registered in a client router
		if t := ix.titled[fid]; r.title != "" && (t == nil || r.id < t.id) {
			ix.titled[fid] = r
		}
	}
	for id, f := range ix.files {
		switch strings.ToLower(path.Ext(f.path)) {
		case ".vue", ".tsx", ".jsx", ".svelte":
			ix.screens[id] = true
		}
	}
	for _, id := range sortedKeys(ix.comps) {
		c := ix.comps[id]
		if a := ix.areas[c.areaID]; a != nil {
			a.comps = append(a.comps, c.id)
			a.files += c.files
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// policies holds the live policy cards linked to symbols (links card →
// symbol, to_id "file#Symbol") and to components. Cards change outside the
// graph run, so this is read on every call.
type policies struct {
	bySym     map[string][]string // symbol path → card ids
	byComp    map[string][]string // component id → card ids
	confirmed map[string]bool     // card ids a person confirmed (the rest are candidates)
}

// confirmedIn counts the confirmed cards of a set.
func (p policies) confirmedIn(set cardSet) int {
	n := 0
	for id := range set {
		if p.confirmed[id] {
			n++
		}
	}
	return n
}

func loadPolicies(ctx context.Context, db *sql.DB) (policies, error) {
	p := policies{bySym: map[string][]string{}, byComp: map[string][]string{}, confirmed: map[string]bool{}}
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT l.to_kind, l.to_id, c.id, c.status = 'confirmed' FROM links l JOIN cards c ON c.id = l.from_id
		WHERE l.from_kind = 'card' AND l.rel = 'implements' AND l.to_kind IN ('symbol', 'component') AND c.kind = 'policy'
		AND c.archived_at IS NULL AND c.status != 'rejected' ORDER BY 1, 2, 3`)
	if err != nil {
		return p, fmt.Errorf("flow policy links: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind, to, card string
		var confirmed bool
		if err := rows.Scan(&kind, &to, &card, &confirmed); err != nil {
			return p, err
		}
		p.confirmed[card] = confirmed
		if kind == "component" {
			p.byComp[to] = append(p.byComp[to], card)
		} else {
			p.bySym[to] = append(p.bySym[to], card)
		}
	}
	return p, rows.Err()
}

// cardSet collects distinct card ids.
type cardSet map[string]bool

func (s cardSet) add(ids []string) {
	for _, id := range ids {
		s[id] = true
	}
}

// symCards adds the policy cards of a symbol.
func (ix *index) symCards(p policies, set cardSet, sym int64) {
	if s := ix.symbols[sym]; s != nil {
		set.add(p.bySym[s.path])
	}
}

// fileCards adds the policy cards of every symbol of a file.
func (ix *index) fileCards(p policies, set cardSet, fileID int64) {
	for _, sym := range ix.fileSyms[fileID] {
		ix.symCards(p, set, sym)
	}
}

// topOwners keeps the n heaviest names (ties by name).
func topOwners(weights map[string]int, n int) []string {
	names := sortedKeys(weights)
	slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(weights[b], weights[a]) })
	return names[:min(n, len(names))]
}

// addOwners adds a component's top people to weights (the first weighs
// most), scaled by scale (for example the component's file count).
func (ix *index) addOwners(weights map[string]int, compID string, scale int) {
	c := ix.comps[compID]
	if c == nil {
		return
	}
	for i, o := range c.owners {
		weights[o] += (len(c.owners) - i) * max(scale, 1)
	}
}

func (ix *index) sourceName(id string) string {
	if s := ix.srcByID[id]; s != nil {
		return s.name
	}
	return id
}

// isScreen: a front-end file that draws a screen — a component file (.vue,
// .tsx, .jsx, .svelte, or one declaring a component) or one a client router
// registers. Other front-end files that make http calls are FE API modules.
func (ix *index) isScreen(fileID int64) bool { return ix.screens[fileID] }

func (ix *index) role(sourceID string) string {
	if s := ix.srcByID[sourceID]; s != nil {
		return s.role
	}
	return "other"
}

// fileRole is the role of a file's component (fe | be | lib | other) — in a
// full-stack repository its screens are fe while the repository is be —
// else of its repository.
func (ix *index) fileRole(f *file) string {
	if c := ix.comps[f.comp]; c != nil && c.role != "" {
		return c.role
	}
	return ix.role(f.sourceID)
}

// fileKey is the trace/impact key of a file: "<source name>:<path>".
func (ix *index) fileKey(f *file) string { return ix.sourceName(f.sourceID) + ":" + f.path }

// routeKey is the trace key of a route: "<source name>:<METHOD> <path>".
func (ix *index) routeKey(r *route) string {
	return ix.sourceName(ix.files[r.fileID].sourceID) + ":" + routeLabel(r)
}

func routeLabel(r *route) string {
	m := r.method
	if m == "" {
		m = "ANY"
	}
	return m + " " + r.path
}
