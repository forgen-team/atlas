package extract

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

type routeRow struct {
	file                    int
	method, path, framework string
	handler                 symRef
	line                    int
	title                   string // client routes: human-written name
}

type httpRow struct {
	file                int
	method, url, client string
	sym                 int32
	line                int
	test                bool // a test's request to the app under test (http_calls.test)
}

type tableRow struct {
	file    int
	name    string
	columns []column
	line    int
	sym     int32
	orm     string // tableDef.orm
	local   string
}

// binding is a top-level local name of a file in this snapshot.
type bindingKey struct {
	file  int
	local string
}

var noBinding = bindingKey{file: -1}

// canonical follows an import binding to the declaring file's local name.
func (l *linker) canonical(fi int, local string, depth int) bindingKey {
	b, ok := l.bindings[fi][local]
	if !ok {
		return bindingKey{fi, local}
	}
	fj := l.fileIndex(b.res)
	if fj < 0 || b.imported == "*" {
		return noBinding
	}
	return l.exportLocal(fj, b.imported, depth+1)
}

// exportLocal maps an exported name of file fi to its declaring binding.
func (l *linker) exportLocal(fi int, name string, depth int) bindingKey {
	if depth > 8 {
		return noBinding
	}
	f := l.facts[fi]
	if local, ok := f.exports[name]; ok {
		return l.canonical(fi, local, depth)
	}
	for _, re := range f.reexports {
		imp, named := re.names[name]
		if !named && (!re.star || name == "default") {
			continue
		}
		if !named {
			imp = name
		}
		fj := l.fileIndex(l.resolve(f.path, re.spec))
		if fj < 0 {
			continue
		}
		if k := l.exportLocal(fj, imp, depth+1); k != noBinding || named {
			return k
		}
	}
	return noBinding
}

// framework names the server framework from the file's package deps (serverRoutes rules).
func (l *linker) framework(fi int) string {
	return l.rules.ServerFramework(l.depsOf(l.facts[fi].path))
}

func (l *linker) depsOf(p string) deps {
	out := deps{}
	if root := l.fs.pkgByDir[""]; root != nil {
		for k := range root.deps {
			out[k] = true
		}
	}
	if pkg := l.fs.nearestPkg(p); pkg != nil {
		for k := range pkg.deps {
			out[k] = true
		}
	}
	return out
}

type incoming struct {
	parent bindingKey
	prefix string
}

// linkRoutes composes server routes with their mount prefixes and adds
// Nest and client-router routes.
func (l *linker) linkRoutes(out *linkOutput) error {
	in := map[bindingKey][]incoming{}
	var nestRoots []string
	for fi, f := range l.facts {
		nestRoots = append(nestRoots, f.nestRoots...)
		for _, m := range f.mounts {
			child := l.mountChild(fi, m)
			if child == noBinding {
				continue
			}
			parent := l.canonical(fi, m.parent, 0)
			if parent == noBinding {
				parent = bindingKey{fi, m.parent}
			}
			in[child] = append(in[child], incoming{parent: parent, prefix: m.prefix})
		}
	}
	nestRoot := ""
	if len(nestRoots) > 0 {
		nestRoot = nestRoots[0]
	}
	for fi, f := range l.facts {
		for _, r := range f.routes {
			if err := l.addRoute(out, in, fi, r, nestRoot); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l *linker) mountChild(fi int, m mountFact) bindingKey {
	if m.spec != "" {
		fj := l.fileIndex(l.resolve(l.facts[fi].path, m.spec))
		if fj < 0 {
			return noBinding
		}
		return l.exportLocal(fj, "default", 0)
	}
	return l.canonical(fi, m.child, 0)
}

func (l *linker) addRoute(out *linkOutput, in map[bindingKey][]incoming, fi int, r routeFact, nestRoot string) error {
	handler, err := l.routeHandler(fi, r)
	if err != nil {
		return err
	}
	row := routeRow{file: fi, method: r.method, framework: r.framework, handler: handler, line: r.line, title: r.title}
	switch {
	case l.rules.IsDecoratorFramework(r.framework):
		row.path = joinPath(nestRoot, r.path)
	case r.framework != "": // client routers: the record path is the full path
		row.path = r.path
	default:
		row.framework = l.framework(fi)
		owner := l.canonical(fi, r.owner, 0)
		if owner == noBinding {
			owner = bindingKey{fi, r.owner}
		}
		for _, p := range prefixes(in, owner, 0, map[bindingKey]bool{}) {
			row.path = joinPath(p, r.path)
			out.routes = append(out.routes, row)
		}
		return nil
	}
	out.routes = append(out.routes, row)
	return nil
}

// prefixes lists the full mount prefixes of a router/plugin (at most 8).
func prefixes(in map[bindingKey][]incoming, k bindingKey, depth int, visiting map[bindingKey]bool) []string {
	ms := in[k]
	if len(ms) == 0 || depth > 12 || visiting[k] {
		return []string{""}
	}
	visiting[k] = true
	defer delete(visiting, k)
	var out []string
	seen := map[string]bool{}
	for _, m := range ms {
		for _, p := range prefixes(in, m.parent, depth+1, visiting) {
			full := joinPath(p, m.prefix)
			if !seen[full] && len(out) < 8 {
				seen[full] = true
				out = append(out, full)
			}
		}
	}
	return out
}

// routeHandler: the handler identifier's symbol, a lazily imported
// component's default export, else the enclosing symbol.
func (l *linker) routeHandler(fi int, r routeFact) (symRef, error) {
	if r.handler != "" {
		if b, ok := l.bindings[fi][r.handler]; ok {
			return l.exportSym(b.res, b.imported, 0)
		}
		if s, ok := l.topSyms[fi][r.handler]; ok {
			return symRef{file: fi, sym: s}, nil
		}
	}
	if r.spec != "" {
		return l.exportSym(l.resolve(l.facts[fi].path, r.spec), "default", 0)
	}
	if r.sym >= 0 {
		return symRef{file: fi, sym: r.sym}, nil
	}
	return noSym, nil
}

// linkHTTP prefixes each call with its client instance's base URL and
// records the instance ("<files.id>:<local>").
func (l *linker) linkHTTP(out *linkOutput) {
	for fi, f := range l.facts {
		for _, h := range f.http {
			row := httpRow{file: fi, method: h.method, url: h.url, sym: h.sym, line: h.line, test: h.test}
			if strings.HasPrefix(h.client, basePrefix) {
				row.client = h.client // the address's env/config name, see matchCall
			} else if h.viaInstance {
				base, client := l.clientOf(fi, h.client)
				row.client = client
				if !isAbsURL(row.url) {
					row.url = joinURL(base, row.url)
				}
			}
			out.http = append(out.http, row)
		}
	}
}

// clientOf returns the base URL and key of the client instance a call goes
// through ("" key when it is not a known instance).
func (l *linker) clientOf(fi int, client string) (base, key string) {
	k := l.canonical(fi, client, 0)
	if k == noBinding {
		return "", ""
	}
	for _, c := range l.facts[k.file].clients {
		if c.local == k.local {
			return c.base, strconv.FormatInt(l.files[k.file].id, 10) + ":" + k.local
		}
	}
	return "", ""
}

func isAbsURL(u string) bool {
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "//")
}

// joinURL appends a call path to a base path ("/auth" + "/unlock" → "/auth/unlock").
func joinURL(base, u string) string {
	if base == "" {
		return u
	}
	if u == "" {
		return base
	}
	return strings.TrimSuffix(base, "/") + "/" + strings.TrimPrefix(u, "/")
}

// linkTables records drizzle tables (with their foreign keys resolved) and
// db edges: symbols that use a table binding (static, with the query op when
// the use is a query builder argument), name it in a kysely call
// (string_match) or query it through db.query.<name> (string_match).
func (l *linker) linkTables(out *linkOutput) {
	tables := map[bindingKey]int{} // → index into out.tables
	byName := map[string][]int{}
	byLocal := map[string][]int{}
	decl := map[symRef]bool{} // table declarations: their references to other tables are foreign keys, not uses
	for fi, f := range l.facts {
		for _, t := range f.tables {
			sym := int32(-1)
			if s, ok := l.topSyms[fi][t.local]; ok {
				sym = s
			}
			tables[bindingKey{fi, t.local}] = len(out.tables)
			byName[t.name] = append(byName[t.name], len(out.tables))
			byLocal[t.local] = append(byLocal[t.local], len(out.tables))
			out.tables = append(out.tables, tableRow{file: fi, name: t.name, columns: slices.Clone(t.columns), line: t.line, sym: sym, orm: t.orm, local: t.local})
			if sym >= 0 {
				decl[symRef{file: fi, sym: sym}] = true
			}
		}
	}
	l.resolveRefs(out, tables)
	for fi, f := range l.facts {
		for name, owners := range f.refs {
			ti, ok := tables[l.canonical(fi, name, 0)]
			if !ok {
				continue
			}
			t := out.tables[ti]
			for _, o := range owners {
				if decl[symRef{file: fi, sym: o}] || l.ormCovers(fi, name, o, t) {
					continue
				}
				ops := f.refOps[refUse{name, o}]
				if len(ops) == 0 {
					l.dbEdge(fi, o, t, "static", map[string]any{"table": t.name, "via": "ident"})
				}
				for _, op := range ops {
					l.dbEdge(fi, o, t, "static", map[string]any{"table": t.name, "via": "ident", "op": op})
				}
			}
		}
		for _, s := range f.tableStrs {
			for _, ti := range byName[s.name] {
				l.dbEdge(fi, s.sym, out.tables[ti], "string_match", map[string]any{"table": s.name, "via": "string", "op": s.op})
			}
		}
		for _, q := range f.relQueries {
			for _, ti := range byLocal[q.name] {
				l.dbEdge(fi, q.sym, out.tables[ti], "string_match", map[string]any{"table": out.tables[ti].name, "via": "query", "op": q.op})
			}
		}
	}
	l.linkORM(out, tables)
}

// resolveRefs turns each column's reference binding (other.id) into the
// referenced table's db name and column name.
func (l *linker) resolveRefs(out *linkOutput, tables map[bindingKey]int) {
	for i := range out.tables {
		t := &out.tables[i]
		for c := range t.columns {
			col := &t.columns[c]
			if col.refLocal == "" {
				continue
			}
			ti, ok := tables[l.canonical(t.file, col.refLocal, 0)]
			if !ok {
				continue
			}
			to := out.tables[ti]
			name := col.refCol
			for _, tc := range to.columns {
				if tc.Name == col.refCol {
					name = cmp.Or(tc.DBName, tc.Name)
				}
			}
			col.Ref = &colRef{Table: to.name, Column: name}
		}
	}
}

func (l *linker) dbEdge(fi int, from int32, t tableRow, certainty string, detail map[string]any) {
	if fi == t.file && from == t.sym {
		return // the table's own declaration
	}
	l.edges = append(l.edges, edgeRow{fromFile: fi, fromSym: from, toFileID: l.files[t.file].id,
		to: symRef{file: t.file, sym: t.sym}, kind: "db", certainty: certainty, detail: detail})
}
