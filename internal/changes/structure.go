package changes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/filerole"
)

// Break is a change that can break what uses the code (깨지는 변경): a route
// gone or moved to another path, a table or a column gone or renamed, an
// exported name gone or renamed — between the snapshots of two rows.
type Break struct {
	Kind   string `json:"kind"`   // route | table | column | export
	Change string `json:"change"` // removed | renamed
	Name   string `json:"name"`   // "GET /orders", "orders", "orders.status", "createOrder"
	To     string `json:"to,omitempty"`
	// File and Line: where it is now (renamed, or a column of a table still
	// there), else where it was.
	File string `json:"file"` // "<repo>:<path>"
	Line int    `json:"line,omitempty"`
	// Users: the places that used it before (at most ShownUsers, MoreUsers
	// the rest), Still of them still using it — filled when a row is read;
	// Checked: they were looked for (both snapshots were there).
	Users     []User `json:"users,omitempty"`
	MoreUsers int    `json:"moreUsers,omitempty"`
	Still     int    `json:"still,omitempty"`
	Checked   bool   `json:"checked,omitempty"`
	// Was is its code before the change (at most ShownWas lines, WasMore the
	// rest), Is a renamed one's code now — filled when a row is read.
	Was     []Line `json:"was,omitempty"`
	WasMore int    `json:"wasMore,omitempty"`
	Is      []Line `json:"is,omitempty"`
}

// BreaksKept bounds the breaking changes stored on one row (BreaksMore: the rest).
const BreaksKept = 200

// breakOrder sorts routes, then tables, columns and exported names.
var breakOrder = map[string]int{"route": 0, "table": 1, "column": 2, "export": 3}

type routeDef struct {
	method, path, framework, file, handler string
	line                                   int
}

func (r routeDef) key() string   { return r.framework + " " + r.label() }
func (r routeDef) label() string { return strings.TrimSpace(r.method + " " + r.path) }

type column struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type tableDef struct {
	name, file string
	line       int
	columns    []column
}

type exportDef struct {
	name, kind, symbolPath, file string
	line                         int
}

// structure is what a snapshot offers to other code: its routes, tables and
// exported names (tests and generated files left out).
type structure struct {
	routes   []routeDef
	tables   map[string]*tableDef
	exports  []exportDef
	excluded map[string]bool // paths read but left out of the analysis
}

// noiseOf tells test and generated files, each path once.
type noiseOf map[string]bool

func (m noiseOf) is(path string) bool {
	n, ok := m[path]
	if !ok {
		n = filerole.Noise(filerole.Of(path))
		m[path] = n
	}
	return n
}

// loadStructure reads a snapshot's structure; ok is false when the snapshot
// is gone.
func loadStructure(ctx context.Context, db *sql.DB, snapshotID string) (structure, bool, error) {
	s := structure{tables: map[string]*tableDef{}, excluded: map[string]bool{}}
	noise := noiseOf{}
	if snapshotID == "" {
		return s, false, nil
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM snapshots WHERE id = ?`, snapshotID).Scan(&n); err != nil {
		return s, false, fmt.Errorf("snapshot: %w", err)
	}
	if n == 0 {
		return s, false, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT COALESCE(r.method, ''), r.path_pattern, COALESCE(r.framework, ''), f.path,
		COALESCE(y.symbol_path, ''), COALESCE(y.start_line, 0)
		FROM routes r JOIN files f ON f.id = r.file_id LEFT JOIN symbols y ON y.id = r.handler_symbol
		WHERE f.snapshot_id = ? ORDER BY f.path, y.start_line, r.id`, snapshotID)
	if err != nil {
		return s, false, fmt.Errorf("routes: %w", err)
	}
	for rows.Next() {
		var r routeDef
		if err := rows.Scan(&r.method, &r.path, &r.framework, &r.file, &r.handler, &r.line); err != nil {
			rows.Close()
			return s, false, err
		}
		if !noise.is(r.file) {
			r.method = strings.ToUpper(r.method)
			s.routes = append(s.routes, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return s, false, err
	}
	rows, err = db.QueryContext(ctx, `SELECT t.name, t.columns_json, f.path, COALESCE(t.line, 0)
		FROM db_tables t JOIN files f ON f.id = t.file_id WHERE f.snapshot_id = ? ORDER BY f.path, t.line, t.id`, snapshotID)
	if err != nil {
		return s, false, fmt.Errorf("tables: %w", err)
	}
	for rows.Next() {
		var name, raw, file string
		var line int
		if err := rows.Scan(&name, &raw, &file, &line); err != nil {
			rows.Close()
			return s, false, err
		}
		if noise.is(file) {
			continue
		}
		var cols []column
		_ = json.Unmarshal([]byte(raw), &cols) // a table whose columns were not read is still a table
		t := s.tables[name]
		if t == nil {
			t = &tableDef{name: name, file: file, line: line}
			s.tables[name] = t
		}
		// a table defined in several files: the columns of all of them
		for _, c := range cols {
			if c.Name != "" && !hasColumn(t.columns, c.Name) {
				t.columns = append(t.columns, c)
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return s, false, err
	}
	rows, err = db.QueryContext(ctx, `SELECT y.name, y.kind, y.symbol_path, f.path, COALESCE(y.start_line, 0)
		FROM symbols y JOIN files f ON f.id = y.file_id WHERE f.snapshot_id = ? AND y.exported = 1
		ORDER BY f.path, y.start_line, y.id`, snapshotID)
	if err != nil {
		return s, false, fmt.Errorf("exports: %w", err)
	}
	for rows.Next() {
		var e exportDef
		if err := rows.Scan(&e.name, &e.kind, &e.symbolPath, &e.file, &e.line); err != nil {
			rows.Close()
			return s, false, err
		}
		if !noise.is(e.file) {
			s.exports = append(s.exports, e)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return s, false, err
	}
	rows, err = db.QueryContext(ctx, `SELECT path FROM files WHERE snapshot_id = ? AND excluded_reason IS NOT NULL`, snapshotID)
	if err != nil {
		return s, false, fmt.Errorf("excluded files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return s, false, err
		}
		s.excluded[p] = true
	}
	return s, true, rows.Err()
}

// structures keeps the snapshots read for one request.
type structures map[string]*structure

func (m structures) load(ctx context.Context, db *sql.DB, snapshotID string) (structure, bool, error) {
	if s, ok := m[snapshotID]; ok {
		return *s, s != nil && s.tables != nil, nil
	}
	s, ok, err := loadStructure(ctx, db, snapshotID)
	if err != nil {
		return s, false, err
	}
	if ok {
		m[snapshotID] = &s
	} else {
		m[snapshotID] = &structure{}
	}
	return s, ok, nil
}

func hasColumn(cols []column, name string) bool {
	for _, c := range cols {
		if c.Name == name {
			return true
		}
	}
	return false
}

// snapshotAt is the newest finished snapshot of the source at the commit, "" if none is left.
func snapshotAt(ctx context.Context, db *sql.DB, sourceID, commit string) (string, error) {
	var id string
	err := db.QueryRowContext(ctx, `SELECT id FROM snapshots WHERE source_id = ? AND commit_sha = ? AND status = 'done'
		ORDER BY taken_at DESC, id DESC LIMIT 1`, sourceID, commit).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// compareStructure: what the change took away from or renamed in what other
// code can use. Additions do not break anything and are left out.
func compareStructure(repo string, before, now structure) []Break {
	key := func(p string) string { return repo + ":" + p }
	var out []Break
	out = append(out, routeBreaks(key, before.routes, now.routes)...)
	out = append(out, tableBreaks(key, before.tables, now.tables)...)
	out = append(out, exportBreaks(key, before.exports, now)...)
	sort.SliceStable(out, func(i, j int) bool { return breakOrder[out[i].Kind] < breakOrder[out[j].Kind] })
	return out
}

// routeBreaks: a route of before not served now is renamed when a new route
// has its handler (or, without handlers, is the only new one of its file and
// method next to the only gone one), else removed.
func routeBreaks(key func(string) string, before, now []routeDef) []Break {
	was, is := map[string]bool{}, map[string]bool{}
	for _, r := range before {
		was[r.key()] = true
	}
	for _, r := range now {
		is[r.key()] = true
	}
	var gone, fresh []routeDef
	seen := map[string]bool{}
	for _, r := range before {
		if !is[r.key()] && !seen[r.key()] {
			seen[r.key()] = true
			gone = append(gone, r)
		}
	}
	seen = map[string]bool{}
	for _, r := range now {
		if !was[r.key()] && !seen[r.key()] {
			seen[r.key()] = true
			fresh = append(fresh, r)
		}
	}
	used := map[int]bool{}
	byFile := func(list []routeDef, r routeDef) []int {
		var out []int
		for i, x := range list {
			if x.file == r.file && x.method == r.method && x.framework == r.framework {
				out = append(out, i)
			}
		}
		return out
	}
	var out []Break
	for _, r := range gone {
		to := -1
		if r.handler != "" {
			for i, n := range fresh {
				if !used[i] && n.handler == r.handler && n.method == r.method {
					to = i
					break
				}
			}
		}
		if to < 0 {
			if mine, theirs := byFile(gone, r), byFile(fresh, r); len(mine) == 1 && len(theirs) == 1 && !used[theirs[0]] {
				to = theirs[0]
			}
		}
		if to >= 0 {
			used[to] = true
			n := fresh[to]
			out = append(out, Break{Kind: "route", Change: "renamed", Name: r.label(), To: n.label(), File: key(n.file), Line: n.line})
			continue
		}
		out = append(out, Break{Kind: "route", Change: "removed", Name: r.label(), File: key(r.file), Line: r.line})
	}
	return out
}

// tableBreaks: a table gone is renamed when a new table keeps most of its
// columns; a column gone is renamed when it is the only gone and the only new
// column of its type in the table.
func tableBreaks(key func(string) string, before, now map[string]*tableDef) []Break {
	var out []Break
	var fresh []*tableDef
	for name, t := range now {
		if before[name] == nil {
			fresh = append(fresh, t)
		}
	}
	sort.Slice(fresh, func(i, j int) bool { return fresh[i].name < fresh[j].name })
	names := make([]string, 0, len(before))
	for name := range before {
		names = append(names, name)
	}
	sort.Strings(names)
	used := map[string]bool{}
	for _, name := range names {
		old := before[name]
		cur := now[name]
		if cur == nil {
			var best *tableDef
			bestScore := 0.0
			for _, t := range fresh {
				if s := overlap(columnNames(old.columns), columnNames(t.columns)); !used[t.name] && s > bestScore {
					best, bestScore = t, s
				}
			}
			if best != nil && bestScore >= 0.6 {
				used[best.name] = true
				out = append(out, Break{Kind: "table", Change: "renamed", Name: name, To: best.name, File: key(best.file), Line: best.line})
			} else {
				out = append(out, Break{Kind: "table", Change: "removed", Name: name, File: key(old.file), Line: old.line})
			}
			continue
		}
		if len(old.columns) == 0 || len(cur.columns) == 0 {
			continue // columns not read on one side: nothing to compare
		}
		var gone, added []column
		for _, c := range old.columns {
			if !hasColumn(cur.columns, c.Name) {
				gone = append(gone, c)
			}
		}
		for _, c := range cur.columns {
			if !hasColumn(old.columns, c.Name) {
				added = append(added, c)
			}
		}
		ofType := func(list []column, t string) []column {
			var out []column
			for _, c := range list {
				if strings.EqualFold(c.Type, t) {
					out = append(out, c)
				}
			}
			return out
		}
		for _, c := range gone {
			b := Break{Kind: "column", Change: "removed", Name: name + "." + c.Name, File: key(cur.file), Line: cur.line}
			if g, a := ofType(gone, c.Type), ofType(added, c.Type); len(g) == 1 && len(a) == 1 {
				b.Change, b.To = "renamed", name+"."+a[0].Name
			}
			out = append(out, b)
		}
	}
	return out
}

func columnNames(cols []column) []string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = c.Name
	}
	return out
}

// exportBreaks: an exported name of before that no file exports now (a name
// moved to another file is not gone). It is renamed when its file has one
// new exported name of its kind and lost only this one. A file now left out
// of the analysis tells nothing.
func exportBreaks(key func(string) string, before []exportDef, now structure) []Break {
	isPath, isName := map[string]bool{}, map[string]bool{}
	for _, e := range now.exports {
		isPath[e.symbolPath] = true
		isName[e.name] = true
	}
	wasPath, wasName := map[string]bool{}, map[string]bool{}
	for _, e := range before {
		wasPath[e.symbolPath] = true
		wasName[e.name] = true
	}
	var gone []exportDef
	goneIn := map[string]int{}
	for _, e := range before {
		if isPath[e.symbolPath] || isName[e.name] || now.excluded[e.file] {
			continue
		}
		gone = append(gone, e)
		goneIn[e.file+"\x00"+e.kind]++
	}
	freshIn := map[string][]exportDef{}
	for _, e := range now.exports {
		if !wasPath[e.symbolPath] && !wasName[e.name] {
			k := e.file + "\x00" + e.kind
			freshIn[k] = append(freshIn[k], e)
		}
	}
	var out []Break
	for _, e := range gone {
		k := e.file + "\x00" + e.kind
		if f := freshIn[k]; goneIn[k] == 1 && len(f) == 1 {
			out = append(out, Break{Kind: "export", Change: "renamed", Name: e.name, To: f[0].name, File: key(f[0].file), Line: f[0].line})
			continue
		}
		out = append(out, Break{Kind: "export", Change: "removed", Name: e.name, File: key(e.file), Line: e.line})
	}
	return out
}

// overlap is |a∩b| / min(|a|,|b|) (0 when either is empty).
func overlap(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	in := map[string]bool{}
	for _, x := range a {
		in[x] = true
	}
	n := 0
	seen := map[string]bool{}
	for _, x := range b {
		if in[x] && !seen[x] {
			seen[x] = true
			n++
		}
	}
	return float64(n) / float64(min(len(in), len(b)))
}
