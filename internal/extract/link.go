package extract

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
)

// symRef points at a symbol: file-local (file index + symbol index) in
// this snapshot, or a stored symbols.id in another snapshot.
type symRef struct {
	file int   // index into linker.files, -1 when other snapshot / none
	sym  int32 // -1: none
	db   int64 // other snapshot symbol id, 0 if none
}

var noSym = symRef{file: -1, sym: -1}

// edgeRow is one edges row before symbol ids exist.
type edgeRow struct {
	fromFile        int
	fromSym         int32
	toFileID        int64
	to              symRef
	kind, certainty string
	line            int
	detail          map[string]any
}

// pendingBind is an import edge whose names are resolved once every file's
// bindings exist (an imported-then-exported name needs the next file's).
type pendingBind struct {
	edge, file int
	im         importStmt
	res        resolution
}

// bindingTarget is where an import binding points.
type bindingTarget struct {
	res      resolution
	imported string
}

// linker turns per-file facts of one snapshot into rows.
type linker struct {
	ctx    context.Context
	db     *sql.DB
	rules  *rulepack.Set
	fs     *fileSet
	files  []fileRef
	facts  []*facts
	byPath map[string]int
	// per file: import local → target; top-level symbol name → index
	bindings []map[string]bindingTarget
	topSyms  []map[string]int32
	quals    []map[string]int32
	exported map[string][]symRef // top-level exported name → symbols (name-only lookup)
	props    map[string][]symRef // object property name → functions object literals bind to it (propcalls.go)
	resCache map[[2]string]resolution
	other    map[int64]map[string]int64 // other snapshot file id → exported name → symbol id
	paths    map[int64]string           // other snapshot symbol id → symbol_path

	edges  []edgeRow
	binds  []pendingBind
	unseen []unseenRow
	stats  Result
}

type unseenRow struct {
	file int
	unseenFact
}

func newLinker(ctx context.Context, db *sql.DB, rs *rulepack.Set, fs *fileSet, files []fileRef, fa []*facts) *linker {
	l := &linker{ctx: ctx, db: db, rules: rs, fs: fs, files: files, facts: fa, byPath: map[string]int{},
		bindings: make([]map[string]bindingTarget, len(fa)), topSyms: make([]map[string]int32, len(fa)),
		quals: make([]map[string]int32, len(fa)), exported: map[string][]symRef{},
		resCache: map[[2]string]resolution{}, other: map[int64]map[string]int64{}, paths: map[int64]string{}}
	for i, f := range fa {
		l.byPath[f.path] = i
		l.topSyms[i], l.quals[i] = map[string]int32{}, map[string]int32{}
		for j, s := range f.symbols {
			if _, dup := l.quals[i][s.qual]; !dup {
				l.quals[i][s.qual] = int32(j)
			}
			if s.qual != s.name {
				continue
			}
			if _, dup := l.topSyms[i][s.name]; !dup {
				l.topSyms[i][s.name] = int32(j)
			}
			if s.exported && s.kind != "interface" && s.kind != "type" {
				l.exported[s.name] = append(l.exported[s.name], symRef{file: i, sym: int32(j)})
			}
		}
	}
	return l
}

func (l *linker) resolve(from, spec string) resolution {
	k := [2]string{from, spec}
	if r, ok := l.resCache[k]; ok {
		return r
	}
	r := l.fs.resolve(from, spec)
	l.resCache[k] = r
	return r
}

// run links everything; the order matters only for statistics.
func (l *linker) run() (*linkOutput, error) {
	for i := range l.facts {
		l.linkImports(i)
	}
	if err := l.bindImports(); err != nil {
		return nil, err
	}
	if err := l.collectProps(); err != nil {
		return nil, err
	}
	for i := range l.facts {
		if err := l.linkCalls(i); err != nil {
			return nil, err
		}
	}
	if err := l.linkTemplates(); err != nil {
		return nil, err
	}
	out := &linkOutput{}
	if err := l.linkRoutes(out); err != nil {
		return nil, err
	}
	l.linkHTTP(out)
	if err := l.linkWrapCalls(out); err != nil {
		return nil, err
	}
	l.resolveBuildConsts(out)
	l.linkTargets(out)
	l.linkTables(out)
	for i, f := range l.facts {
		for _, u := range f.unseen {
			l.unseen = append(l.unseen, unseenRow{file: i, unseenFact: u})
		}
	}
	out.edges, out.unseen = dedupeEdges(l.edges), l.unseen
	return out, nil
}

// linkImports resolves every module reference of file i into an edge.
func (l *linker) linkImports(i int) {
	f := l.facts[i]
	l.bindings[i] = map[string]bindingTarget{}
	for _, im := range f.imports {
		r := l.resolve(f.path, im.spec)
		for _, b := range im.names {
			if im.kind != "reexport" {
				l.bindings[i][b.local] = bindingTarget{res: r, imported: b.imported}
			}
		}
		l.countImport(r)
		switch r.status {
		case resExternal:
			continue
		case resUnresolved:
			l.unseen = append(l.unseen, unseenRow{file: i, unseenFact: unseenFact{line: im.line, kind: UnseenImportUnresolved, note: im.spec}})
			continue
		case resUnlinked:
			l.unseen = append(l.unseen, unseenRow{file: i, unseenFact: unseenFact{line: im.line, kind: UnseenSubmoduleUnlink, note: im.spec}})
			continue
		}
		kind, detail := "import", map[string]any{"spec": im.spec, "via": r.via, "form": im.kind}
		if im.typeOnly {
			detail["typeOnly"] = true
		}
		if r.sub != nil {
			kind = "submodule"
			detail["submodule"] = r.sub.path
			detail["pointerCommit"] = r.sub.commit
			detail["targetCommit"] = r.sub.linkedCommit
		}
		l.binds = append(l.binds, pendingBind{edge: len(l.edges), file: i, im: im, res: r})
		l.edges = append(l.edges, edgeRow{fromFile: i, fromSym: -1, toFileID: r.id, to: noSym,
			kind: kind, certainty: "static", line: im.line, detail: detail})
	}
}

// bindImports writes which names each import edge binds (detail "names",
// "symbols"), so a symbol's impact keeps only the files that import it:
//   - names: the exported names taken — a named import (the name before
//     `as`), "default", the members read on a namespace / default / require
//     binding (ns.calc), the names a re-export passes on;
//   - symbols: the symbol paths ("file#name") those names resolve to,
//     through re-export chains (paths, not ids: ids change on re-extraction);
//   - open: the module is used whole (a namespace passed on, import(),
//     require() without a binding) — any export may be used;
//   - star: `export * from` passes every name on;
//   - reexports: a name is imported and exported again (a barrel).
//
// A side-effect import (`import './x'`) has no names and is not open.
func (l *linker) bindImports() error {
	for _, p := range l.binds {
		f := l.facts[p.file]
		e := &l.edges[p.edge]
		names, syms := []string{}, []string{}
		reStmt := p.im.kind == "reexport"
		open, star, re := false, false, reStmt
		add := func(name string) error {
			if name == "*" {
				open = true
				return nil
			}
			names = append(names, name)
			s, err := l.exportSym(p.res, name, 0)
			if err != nil || s == noSym {
				return err
			}
			sp, err := l.symPath(s)
			if sp != "" && !slices.Contains(syms, sp) {
				syms = append(syms, sp)
			}
			return err
		}
		exportedLocals := map[string]bool{}
		for _, local := range f.exports {
			exportedLocals[local] = true
		}
		for _, b := range p.im.names {
			if reStmt {
				if err := add(b.imported); err != nil {
					return err
				}
				continue
			}
			if exportedLocals[b.local] {
				re = true
			}
			whole := b.imported == "*" || p.im.kind == "require"
			if !whole {
				if err := add(b.imported); err != nil {
					return err
				}
				if b.imported != "default" {
					continue
				}
				if s, err := l.exportSym(p.res, "default", 0); err != nil || s != noSym {
					if err != nil {
						return err
					}
					continue // a real default export
				}
				// no default export: CommonJS interop, read like a namespace
			}
			if f.bare[b.local] || len(f.members[b.local]) == 0 {
				open = true
				continue
			}
			for _, m := range f.members[b.local] {
				if err := add(m); err != nil {
					return err
				}
			}
		}
		switch {
		case reStmt && len(p.im.names) == 0:
			star = true
		case len(p.im.names) == 0 && (p.im.kind == "dynamic" || p.im.kind == "require"):
			open = true
		}
		e.detail["names"] = names
		if len(syms) > 0 {
			e.detail["symbols"] = syms
		}
		if open {
			e.detail["open"] = true
		}
		if star {
			e.detail["star"] = true
		}
		if re {
			e.detail["reexports"] = true
		}
	}
	return nil
}

func (l *linker) countImport(r resolution) {
	s := &l.stats.Imports
	if r.status == resExternal {
		s.External++
		return
	}
	s.Internal++
	switch r.status {
	case resOK:
		s.Resolved++
		if r.sub != nil {
			s.Submodule++
		}
	case resUnlinked:
		s.Unlinked++
	default:
		s.Unresolved++
	}
}

// fileIndex returns the index of a resolution's target in this snapshot (-1 otherwise).
func (l *linker) fileIndex(r resolution) int {
	if r.status != resOK || r.fs != l.fs {
		return -1
	}
	if i, ok := l.byPath[r.path]; ok {
		return i
	}
	return -1
}

// exportSym finds the symbol a file exports under name, following
// re-exports and imported-then-exported bindings.
func (l *linker) exportSym(r resolution, name string, depth int) (symRef, error) {
	if r.status != resOK || depth > 8 {
		return noSym, nil
	}
	fi := l.fileIndex(r)
	if fi < 0 {
		if r.fs == l.fs || name == "*" {
			return noSym, nil
		}
		id, err := l.otherSym(r.id, name)
		return symRef{file: -1, sym: -1, db: id}, err
	}
	if name == "*" {
		return noSym, nil
	}
	f := l.facts[fi]
	if local, ok := f.exports[name]; ok {
		if s, ok := l.topSyms[fi][local]; ok {
			return symRef{file: fi, sym: s}, nil
		}
		if b, ok := l.bindings[fi][local]; ok {
			return l.exportSym(b.res, b.imported, depth+1)
		}
		return noSym, nil
	}
	for _, re := range f.reexports {
		imp, named := re.names[name]
		if !named && (!re.star || name == "default") {
			continue
		}
		if !named {
			imp = name
		}
		s, err := l.exportSym(l.resolve(f.path, re.spec), imp, depth+1)
		if err != nil || s != noSym || named {
			return s, err
		}
	}
	return noSym, nil
}

// symPath is the symbol_path of s ("" when unknown).
func (l *linker) symPath(s symRef) (string, error) {
	if s.file >= 0 && s.sym >= 0 {
		f := l.facts[s.file]
		return f.path + "#" + f.symbols[s.sym].qual, nil
	}
	if s.db <= 0 {
		return "", nil
	}
	if p, ok := l.paths[s.db]; ok {
		return p, nil
	}
	var p string
	if err := l.db.QueryRowContext(l.ctx, `SELECT symbol_path FROM symbols WHERE id = ?`, s.db).Scan(&p); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("linked symbol path: %w", err)
	}
	l.paths[s.db] = p
	return p, nil
}

// otherSym looks up an exported top-level symbol of a file in another snapshot.
func (l *linker) otherSym(fileID int64, name string) (int64, error) {
	m, ok := l.other[fileID]
	if !ok {
		m = map[string]int64{}
		rows, err := l.db.QueryContext(l.ctx, `SELECT name, id FROM symbols WHERE file_id = ? AND exported = 1 AND kind != 'method' ORDER BY id`, fileID)
		if err != nil {
			return 0, fmt.Errorf("linked symbols: %w", err)
		}
		for rows.Next() {
			var n string
			var id int64
			if err := rows.Scan(&n, &id); err != nil {
				rows.Close()
				return 0, err
			}
			if _, dup := m[n]; !dup {
				m[n] = id
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return 0, err
		}
		l.other[fileID] = m
	}
	return m[name], nil
}

type linkOutput struct {
	edges   []edgeRow
	unseen  []unseenRow
	routes  []routeRow
	http    []httpRow
	tables  []tableRow
	targets []targetRow
}

func dedupeEdges(in []edgeRow) []edgeRow {
	type key struct {
		ff       int
		fs       int32
		tf       int64
		ts       symRef
		kind     string
		lineKind int
		op       string
	}
	seen := map[key]bool{}
	out := in[:0]
	for _, e := range in {
		k := key{e.fromFile, e.fromSym, e.toFileID, e.to, e.kind, 0, ""}
		if e.kind == "import" || e.kind == "submodule" || e.kind == "http" {
			k.lineKind = e.line // one edge per import statement / call site
		}
		if e.kind == "db" {
			k.op, _ = e.detail["op"].(string) // one edge per query op: a select then an insert of the same table are two
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, e)
	}
	return out
}
