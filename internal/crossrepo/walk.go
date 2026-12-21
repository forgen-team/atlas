// Package crossrepo follows a change into the repositories that are not open:
// from the changed lines through the code graph to an HTTP route or request,
// across to the other side, and to the users of the same tables — each place
// with its code. The text comes from the index, never from a checkout.
package crossrepo

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/filerole"
)

const (
	outsideHops   = 6   // callers walked back from the change to a route
	outsideAhead  = 3   // calls followed from the change to a request
	outsideUnits  = 400 // symbols walked at most
	readerHops    = 3   // callers walked back from a request in the other repository
	readersShown  = 6
	tableUsers    = 6
	excerptBefore = 2
	excerptAfter  = 9
)

type Place struct {
	At   string `json:"at"`
	In   string `json:"in,omitempty"` // the function around it
	Code []Line `json:"code,omitempty"`
}

type Link struct {
	Kind string `json:"kind"` // called_by | calls | same_table
	What string `json:"what"` // GET /orders/:id, or the table name
	// Here is where the change meets the link in this repository.
	Here string `json:"here"`
	// Steps are how many calls away from the changed lines Here is.
	Steps int    `json:"steps"`
	There Place  `json:"there"`
	Op    string `json:"op,omitempty"` // same_table: select, insert, update …
	// Readers use what There returns, in that repository.
	Readers []Place `json:"readers,omitempty"`
}

// Result is what the change is tied to in the other repositories.
type Result struct {
	Changed []string // the functions and files the lines belong to
	Links   []Link
	Notes   []string
	Partial bool // the change reaches more code than was walked
}

// Find follows the changed files ("path:12-40", "repo:path#symbol", "path")
// into the other repositories. repo is the name of the changed repository or
// the folder of a checkout of it (its lines are then matched to the index).
func Find(ctx context.Context, db *sql.DB, files []string, repo string) (*Result, error) {
	o := newWalk(ctx, db)
	changed, notes, err := o.start(files, repo)
	if err != nil {
		return nil, err
	}
	links, err := o.links()
	if err != nil {
		return nil, err
	}
	return &Result{Changed: changed, Links: links, Notes: notes, Partial: len(o.units) >= outsideUnits}, nil
}

// Readers are the places of the same repository that use the function around
// a line of a file, nearest first (at most readersShown), each with the lines
// around the use.
func Readers(ctx context.Context, db *sql.DB, fileID int64, line, around int) ([]Place, error) {
	o := newWalk(ctx, db)
	if _, err := o.file(fileID); err != nil {
		return nil, nil // excluded file: nothing to show
	}
	sym, err := o.around(fileID, line)
	if err != nil {
		return nil, err
	}
	return o.readers(unit{file: fileID, sym: sym, line: line}, around, around)
}

func newWalk(ctx context.Context, db *sql.DB) *outside {
	return &outside{ctx: ctx, db: db, files: map[int64]*File{}, syms: map[int64][]symbol{}, routes: map[int64][]routeAt{}}
}

type symbol struct {
	id         int64
	name, path string
	kind       string
	start, end int
}

type routeAt struct {
	id           int64
	method, path string
	handler      int64
	line, end    int
}

// unit is a place the change reaches: a symbol, or a line of a file outside
// any symbol.
type unit struct {
	file  int64
	sym   symbol
	line  int
	steps int
}

type outside struct {
	ctx    context.Context
	db     *sql.DB
	source string // the changed repository
	files  map[int64]*File
	syms   map[int64][]symbol
	routes map[int64][]routeAt
	units  []unit
}

func (o *outside) file(id int64) (*File, error) {
	if f := o.files[id]; f != nil {
		return f, nil
	}
	f, err := LoadFile(o.ctx, o.db, id)
	if err != nil {
		return nil, err
	}
	o.files[id] = f
	return f, nil
}

// symbols are the file's symbols, outer before inner.
func (o *outside) symbols(file int64) ([]symbol, error) {
	if l, ok := o.syms[file]; ok {
		return l, nil
	}
	rows, err := o.db.QueryContext(o.ctx, `SELECT id, name, symbol_path, kind, COALESCE(start_line, 0), COALESCE(end_line, 0) FROM symbols
		WHERE file_id = ? ORDER BY start_line, end_line DESC, id`, file)
	if err != nil {
		return nil, fmt.Errorf("symbols: %w", err)
	}
	defer rows.Close()
	out := []symbol{}
	for rows.Next() {
		var s symbol
		if err := rows.Scan(&s.id, &s.name, &s.path, &s.kind, &s.start, &s.end); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	o.syms[file] = out
	return out, rows.Err()
}

// around is the innermost symbol that holds the line (zero when none does).
func (o *outside) around(file int64, line int) (symbol, error) {
	list, err := o.symbols(file)
	if err != nil {
		return symbol{}, err
	}
	var best symbol
	for _, s := range list {
		if s.start <= line && line <= s.end && (best.id == 0 || s.end-s.start <= best.end-best.start) {
			best = s
		}
	}
	return best, nil
}

// start turns the changed lines into the first units.
func (o *outside) start(files []string, dir string) (changed, notes []string, err error) {
	repo := strings.TrimSpace(dir)
	dir = repo
	if strings.ContainsAny(repo, `/\`) {
		repo = baseName(strings.TrimRight(strings.ReplaceAll(repo, `\`, "/"), "/"))
	}
	if repo != "" {
		var n int
		if err := o.db.QueryRowContext(o.ctx, `SELECT COUNT(*) FROM sources WHERE name = ?`, repo).Scan(&n); err != nil {
			return nil, nil, err
		}
		if n == 0 {
			notes, repo = append(notes, "No indexed repository is named "+repo+"; the files were looked up in all of them"), ""
		}
	}
	unmapped := false
	for _, raw := range files {
		loc, from, to := CutRange(strings.TrimSpace(raw))
		loc, name, _ := strings.Cut(loc, "#")
		if loc == "" {
			continue
		}
		look := loc
		if repo != "" && !strings.HasPrefix(loc, repo+":") {
			look = repo + ":" + loc
		}
		ids, err := LookupFile(o.ctx, o.db, look)
		if err != nil {
			return nil, nil, err
		}
		if len(ids) == 0 {
			notes = append(notes, "Not in the index (new or excluded file): "+loc)
			continue
		}
		if len(ids) > 1 {
			notes = append(notes, loc+" matches several files; the first was used. Give repo to choose")
		}
		f, err := o.file(ids[0])
		if err != nil {
			notes = append(notes, err.Error())
			continue
		}
		o.source = f.SourceID
		list, err := o.symbols(f.id)
		if err != nil {
			return nil, nil, err
		}
		before := len(o.units)
		switch {
		case name != "":
			for _, s := range list {
				if s.name == name || strings.HasSuffix(s.path, "#"+name) {
					o.add(unit{file: f.id, sym: s, line: s.start})
				}
			}
		case from > 0:
			if hs, ok := checkoutHunks(o.ctx, dir, f.Commit, f.Path); ok {
				from, to = oldRange(hs, from, max(to, from))
			} else {
				unmapped = true
			}
			end := min(max(to, from), len(f.Lines()))
			for l := from; l <= end; l++ {
				s, err := o.around(f.id, l)
				if err != nil {
					return nil, nil, err
				}
				o.add(unit{file: f.id, sym: s, line: l})
			}
		default:
			for _, s := range list {
				o.add(unit{file: f.id, sym: s, line: s.start})
			}
		}
		if len(o.units) == before {
			o.add(unit{file: f.id, line: max(from, 1)})
		}
	}
	if len(o.units) == 0 {
		return nil, nil, fmt.Errorf("none of the files are in the index: %s", strings.Join(notes, "; "))
	}
	if unmapped {
		notes = append(notes, "Lines were read as lines of the indexed commit. Give repo as the absolute folder of your checkout to match lines you have changed")
	}
	for _, u := range o.units {
		f := o.files[u.file]
		at := where(f.Source, f.Path, 0)
		if u.sym.id != 0 {
			at = where(f.Source, u.sym.path, 0)
		}
		if !slices.Contains(changed, at) {
			changed = append(changed, at)
		}
	}
	return changed[:min(len(changed), 20)], notes, nil
}

// add keeps a unit once: a symbol once, except in a file with routes, where
// each route is its own place.
func (o *outside) add(u unit) bool {
	if len(o.units) >= outsideUnits {
		return false
	}
	for _, x := range o.units {
		if x.file == u.file && x.sym.id == u.sym.id && (x.line == u.line || u.sym.id != 0 && !o.hasRoutes(u.file)) {
			return false
		}
	}
	o.units = append(o.units, u)
	return true
}

func (o *outside) hasRoutes(file int64) bool {
	l, err := o.routesOf(file)
	return err == nil && len(l) > 0
}

// routesOf are the routes a file registers with the line of each: the
// registrations are met in source order, so each is looked for after the last.
func (o *outside) routesOf(file int64) ([]routeAt, error) {
	if l, ok := o.routes[file]; ok {
		return l, nil
	}
	rows, err := o.db.QueryContext(o.ctx, `SELECT id, COALESCE(method, ''), path_pattern, COALESCE(handler_symbol, 0) FROM routes WHERE file_id = ? ORDER BY id`, file)
	if err != nil {
		return nil, fmt.Errorf("routes: %w", err)
	}
	defer rows.Close()
	out := []routeAt{}
	for rows.Next() {
		var r routeAt
		if err := rows.Scan(&r.id, &r.method, &r.path, &r.handler); err != nil {
			return nil, err
		}
		if r.method != "" { // a route without a method is a page of the web app, not an API
			out = append(out, r)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) > 0 {
		f, err := o.file(file)
		if err != nil {
			return nil, err
		}
		placeRoutes(f.Lines(), out)
	}
	o.routes[file] = out
	return out, nil
}

var quoted = regexp.MustCompile("['\"`]([^'\"`]*)['\"`]")

// placeRoutes finds the line of each route: the method word with, there or on
// the next two lines, a quoted path the route's pattern ends in.
func placeRoutes(lines []string, routes []routeAt) {
	from := 0
	for i := range routes {
		m := strings.ToLower(routes[i].method)
		for l := from; l < len(lines) && routes[i].line == 0; l++ {
			low := strings.ToLower(lines[l])
			at := wordIndex(low, m)
			if at < 0 {
				continue
			}
			text := lines[l][min(at, len(lines[l])):]
			for n := l + 1; n < min(len(lines), l+3); n++ {
				text += "\n" + lines[n]
			}
			if q := quoted.FindStringSubmatch(text); q != nil && routeEnds(routes[i].path, q[1]) {
				routes[i].line, routes[i].end, from = l+1, callEnd(lines, l, min(at, len(lines[l]))), l+1
			}
		}
	}
}

// callEnd is the last line of the call that starts on line l at byte at: where
// its brackets close. A decorator or a registration without brackets of its
// own runs to the next route (0).
func callEnd(lines []string, l, at int) int {
	depth, opened := 0, false
	for n := l; n < len(lines); n++ {
		text := lines[n]
		if n == l {
			text = text[at:]
		}
		for _, r := range text {
			switch r {
			case '(', '[', '{':
				depth, opened = depth+1, true
			case ')', ']', '}':
				depth--
			}
			if opened && depth <= 0 {
				if n == l && strings.HasPrefix(strings.TrimSpace(lines[l]), "@") {
					return 0
				}
				return n + 1
			}
		}
	}
	return 0
}

var params = regexp.MustCompile(`\$?\{[^}]*\}|<[^>]*>`)

func routeEnds(pattern, written string) bool {
	norm := func(s string) string { return strings.Trim(params.ReplaceAllString(s, ":p"), "/") }
	p, w := norm(pattern), norm(written)
	return w == "" || p == w || strings.HasSuffix(p, "/"+w)
}

func wordIndex(s, w string) int {
	for from := 0; ; {
		i := strings.Index(s[from:], w)
		if i < 0 {
			return -1
		}
		i += from
		if edge(s[:i], true) && edge(s[i+len(w):], false) {
			return i
		}
		from = i + len(w)
	}
}

// edge: the text next to a name does not go on with it.
func edge(s string, before bool) bool {
	if s == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s)
	if before {
		r, _ = utf8.DecodeLastRuneInString(s)
	}
	return r != '_' && r != '$' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

func hasName(line, name string) bool { return name != "" && wordIndex(line, name) >= 0 }

// routeAtLine is the route whose registration holds the line: the last one
// that starts at or before it.
func routeAtLine(routes []routeAt, line int) (routeAt, bool) {
	var best routeAt
	for _, r := range routes {
		if r.line > 0 && r.line <= line && (r.end == 0 || line <= r.end) && r.line > best.line {
			best = r
		}
	}
	return best, best.line > 0
}

// users are the places in the same repository that call or name a unit.
func (o *outside) users(u unit) ([]unit, error) {
	if u.sym.id == 0 {
		return nil, nil
	}
	type site struct {
		file int64
		line int
	}
	var sites []site
	rows, err := o.db.QueryContext(o.ctx, `SELECT from_file, COALESCE(site_line, 0) FROM edges
		WHERE to_symbol = ? AND kind IN ('call_resolved','call_name_only') AND from_file IS NOT NULL`, u.sym.id)
	if err != nil {
		return nil, fmt.Errorf("callers: %w", err)
	}
	called := map[int64]bool{}
	for rows.Next() {
		var s site
		if err := rows.Scan(&s.file, &s.line); err != nil {
			rows.Close()
			return nil, err
		}
		called[s.file] = true
		if s.line > 0 {
			sites = append(sites, s)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Schemas, constants, types and functions passed as a value are not called:
	// find their name in the files that import them, and in their own file.
	importers := []int64{u.file}
	rows, err = o.db.QueryContext(o.ctx, `SELECT DISTINCT from_file FROM edges WHERE to_file = ? AND kind = 'import' AND from_file IS NOT NULL AND instr(COALESCE(detail_json, ''), ?) > 0`, u.file, u.sym.name)
	if err != nil {
		return nil, fmt.Errorf("importers: %w", err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		if !called[id] && id != u.file {
			importers = append(importers, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if u.sym.kind != "method" { // a method's name alone says too little
		for _, id := range importers {
			f, err := o.file(id)
			if err != nil {
				continue // excluded file
			}
			for _, l := range f.LinesWith(u.sym.name) {
				if id != u.file || l < u.sym.start || l > u.sym.end {
					sites = append(sites, site{id, l})
				}
			}
		}
	}
	src, err := o.file(u.file)
	if err != nil {
		return nil, err
	}
	var out []unit
	for _, s := range sites {
		f, err := o.file(s.file)
		if err != nil || f.SourceID != src.SourceID || filerole.Noise(filerole.Of(f.Path)) {
			continue
		}
		sym, err := o.around(s.file, s.line)
		if err != nil {
			return nil, err
		}
		if sym.id == u.sym.id {
			continue
		}
		out = append(out, unit{file: s.file, sym: sym, line: s.line, steps: u.steps + 1})
	}
	return out, nil
}

// uses are the functions a unit calls in the same repository.
func (o *outside) uses(u unit) ([]unit, error) {
	if u.sym.id == 0 {
		return nil, nil
	}
	rows, err := o.db.QueryContext(o.ctx, `SELECT DISTINCT s.id, s.name, s.symbol_path, s.kind, COALESCE(s.start_line, 0), COALESCE(s.end_line, 0), s.file_id
		FROM edges e JOIN symbols s ON s.id = e.to_symbol WHERE e.from_symbol = ? AND e.kind = 'call_resolved' ORDER BY s.id`, u.sym.id)
	if err != nil {
		return nil, fmt.Errorf("calls: %w", err)
	}
	defer rows.Close()
	var out []unit
	for rows.Next() {
		n := unit{steps: u.steps + 1}
		if err := rows.Scan(&n.sym.id, &n.sym.name, &n.sym.path, &n.sym.kind, &n.sym.start, &n.sym.end, &n.file); err != nil {
			return nil, err
		}
		n.line = n.sym.start
		out = append(out, n)
	}
	return out, rows.Err()
}

// links walks from the change and crosses into the other repositories.
func (o *outside) links() ([]Link, error) {
	first := slices.Clone(o.units)
	var out []Link
	seenRoute := map[int64]bool{}
	for i := 0; i < len(o.units); i++ { // callers, nearest first; o.units grows
		u := o.units[i]
		routes, err := o.routesOf(u.file)
		if err != nil {
			return nil, err
		}
		if len(routes) > 0 {
			if r, ok := routeAtLine(routes, u.line); ok {
				if !seenRoute[r.id] {
					seenRoute[r.id] = true
					l, err := o.calledBy(u, r)
					if err != nil {
						return nil, err
					}
					out = append(out, l...)
				}
				continue
			}
		}
		if u.steps >= outsideHops {
			continue
		}
		next, err := o.users(u)
		if err != nil {
			return nil, err
		}
		for _, n := range next {
			o.add(n)
		}
	}
	ahead := first
	seen := map[int64]bool{}
	for i := 0; i < len(ahead) && i < outsideUnits; i++ {
		u := ahead[i]
		if u.sym.id != 0 && seen[u.sym.id] {
			continue
		}
		seen[u.sym.id] = true
		l, err := o.calls(u)
		if err != nil {
			return nil, err
		}
		out = append(out, l...)
		if u.steps < outsideAhead {
			next, err := o.uses(u)
			if err != nil {
				return nil, err
			}
			ahead = append(ahead, next...)
		}
	}
	tables, err := o.tables(first)
	if err != nil {
		return nil, err
	}
	out = append(out, tables...)
	return dedupeLinks(out), nil
}

func dedupeLinks(in []Link) []Link {
	rank := map[string]int{"called_by": 0, "calls": 0, "same_table": 1}
	slices.SortStableFunc(in, func(a, b Link) int {
		return cmp.Or(cmp.Compare(rank[a.Kind], rank[b.Kind]), cmp.Compare(a.Steps, b.Steps), cmp.Compare(b.score(), a.score()))
	})
	seen := map[string]bool{}
	var out []Link
	for _, l := range in {
		k := l.Kind + "\x00" + l.What + "\x00" + l.There.At
		if !seen[k] {
			seen[k] = true
			out = append(out, l)
		}
	}
	return out
}

func (l Link) score() int { return len(l.Readers) }

type httpDetail struct {
	Method  string `json:"method"`
	Pattern string `json:"pattern"`
	URL     string `json:"url"`
	Route   int64  `json:"route"`
}

// calledBy are the requests other repositories send to a route.
func (o *outside) calledBy(u unit, r routeAt) ([]Link, error) {
	rows, err := o.db.QueryContext(o.ctx, `SELECT e.from_file, COALESCE(e.site_line, 0), COALESCE(e.detail_json, '{}') FROM edges e
		JOIN files f ON f.id = e.from_file JOIN snapshots sn ON sn.id = f.snapshot_id
		WHERE e.kind = 'http' AND e.to_file = ? AND sn.source_id <> ? AND f.snapshot_id IN (`+LatestSnapshots+`) ORDER BY e.id`, u.file, o.source)
	if err != nil {
		return nil, fmt.Errorf("requests: %w", err)
	}
	type req struct {
		file int64
		line int
	}
	var reqs []req
	for rows.Next() {
		var q req
		var raw string
		if err := rows.Scan(&q.file, &q.line, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		var d httpDetail
		if json.Unmarshal([]byte(raw), &d) == nil && d.Route == r.id {
			reqs = append(reqs, q)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	here := o.files[u.file]
	var out []Link
	for _, q := range reqs {
		f, err := o.file(q.file)
		if err != nil || filerole.Noise(filerole.Of(f.Path)) {
			continue
		}
		sym, err := o.around(q.file, q.line)
		if err != nil {
			return nil, err
		}
		l := Link{Kind: "called_by", What: strings.TrimSpace(r.method + " " + r.path), Here: where(here.Source, here.Path, r.line), Steps: u.steps,
			There: Place{At: where(f.Source, f.Path, q.line), In: sym.name, Code: f.excerpt(q.line, excerptBefore, excerptAfter)}}
		if l.Readers, err = o.readers(unit{file: q.file, sym: sym, line: q.line}, 0, 1); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

// readers are the places that use the function a request is sent from, the
// farthest (the screens) last.
func (o *outside) readers(u unit, before, after int) ([]Place, error) {
	seen := map[string]bool{}
	var out []Place
	queue := []unit{{file: u.file, sym: u.sym, line: u.line}}
	for i := 0; i < len(queue) && len(out) < readersShown; i++ {
		if queue[i].steps >= readerHops {
			continue
		}
		next, err := o.users(queue[i])
		if err != nil {
			return nil, err
		}
		for _, n := range next {
			f := o.files[n.file]
			k := fmt.Sprintf("%d:%d", n.file, n.sym.id)
			if seen[k] || n.sym.id != 0 && n.sym.id == u.sym.id {
				continue
			}
			seen[k] = true
			queue = append(queue, n)
			if len(out) < readersShown {
				out = append(out, Place{At: where(f.Source, f.Path, n.line), In: n.sym.name, Code: f.excerpt(n.line, before, after)})
			}
		}
	}
	return out, nil
}

// calls are the routes of other repositories a unit sends requests to.
func (o *outside) calls(u unit) ([]Link, error) {
	from, to := u.sym.start, u.sym.end
	if u.sym.id == 0 {
		from, to = u.line, u.line
	}
	rows, err := o.db.QueryContext(o.ctx, `SELECT e.to_file, COALESCE(e.site_line, 0), COALESCE(e.detail_json, '{}') FROM edges e
		JOIN files f ON f.id = e.to_file JOIN snapshots sn ON sn.id = f.snapshot_id
		WHERE e.kind = 'http' AND e.from_file = ? AND e.site_line BETWEEN ? AND ? AND sn.source_id <> ? ORDER BY e.id`, u.file, from, to, o.source)
	if err != nil {
		return nil, fmt.Errorf("requests: %w", err)
	}
	type hit struct {
		file int64
		line int
		d    httpDetail
	}
	var hits []hit
	for rows.Next() {
		var x hit
		var raw string
		if err := rows.Scan(&x.file, &x.line, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		if json.Unmarshal([]byte(raw), &x.d) == nil {
			hits = append(hits, x)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	here, err := o.file(u.file)
	if err != nil {
		return nil, nil // excluded file: nothing to show
	}
	var out []Link
	for _, x := range hits {
		f, err := o.file(x.file)
		if err != nil {
			continue
		}
		routes, err := o.routesOf(x.file)
		if err != nil {
			return nil, err
		}
		l := Link{Kind: "calls", What: strings.TrimSpace(x.d.Method + " " + cmp.Or(x.d.URL, x.d.Pattern)), Here: where(here.Source, here.Path, x.line), Steps: u.steps,
			There: Place{At: where(f.Source, f.Path, 0)}}
		for _, r := range routes {
			if r.id == x.d.Route && r.line > 0 {
				l.There.At, l.There.Code = where(f.Source, f.Path, r.line), f.excerpt(r.line, 0, excerptBefore+excerptAfter+4)
			}
		}
		out = append(out, l)
	}
	return out, nil
}

// tables are the other repositories' uses of the tables the changed
// functions touch.
func (o *outside) tables(first []unit) ([]Link, error) {
	var out []Link
	seen := map[string]bool{}
	for _, u := range first {
		here, err := o.file(u.file)
		if err != nil {
			return nil, err
		}
		rows, err := o.db.QueryContext(o.ctx, `SELECT DISTINCT json_extract(detail_json, '$.table') FROM edges
			WHERE kind = 'db' AND from_file = ? AND (from_symbol = ? OR from_symbol IS NULL) AND json_extract(detail_json, '$.table') IS NOT NULL`, u.file, u.sym.id)
		if err != nil {
			return nil, fmt.Errorf("tables: %w", err)
		}
		var names []string
		for rows.Next() {
			var t string
			if err := rows.Scan(&t); err != nil {
				rows.Close()
				return nil, err
			}
			names = append(names, t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for _, t := range names {
			at := 0
			for _, l := range here.LinesWith(t) {
				if u.sym.id == 0 && l == u.line || u.sym.id != 0 && l >= u.sym.start && l <= u.sym.end {
					at = l
					break
				}
			}
			if at == 0 || seen[t] {
				continue
			}
			seen[t] = true
			l, err := o.tableUsers(t, where(here.Source, here.Path, at))
			if err != nil {
				return nil, err
			}
			out = append(out, l...)
		}
	}
	return out, nil
}

func (o *outside) tableUsers(table, here string) ([]Link, error) {
	rows, err := o.db.QueryContext(o.ctx, `SELECT e.from_file, group_concat(DISTINCT COALESCE(json_extract(e.detail_json, '$.op'), '')), COUNT(*) FROM edges e
		JOIN files f ON f.id = e.from_file JOIN snapshots sn ON sn.id = f.snapshot_id
		WHERE e.kind = 'db' AND json_extract(e.detail_json, '$.table') = ? AND sn.source_id <> ? AND f.snapshot_id IN (`+LatestSnapshots+`)
		GROUP BY e.from_file ORDER BY COUNT(*) DESC, f.Path`, table, o.source)
	if err != nil {
		return nil, fmt.Errorf("table users: %w", err)
	}
	type user struct {
		file int64
		ops  string
	}
	var users []user
	for rows.Next() {
		var x user
		var n int
		if err := rows.Scan(&x.file, &x.ops, &n); err != nil {
			rows.Close()
			return nil, err
		}
		users = append(users, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []Link
	for _, x := range users {
		f, err := o.file(x.file)
		if err != nil || filerole.Noise(filerole.Of(f.Path)) {
			continue
		}
		if len(out) == tableUsers {
			break
		}
		lines := f.LinesWith(table)
		if len(lines) == 0 {
			continue
		}
		sym, err := o.around(x.file, lines[0])
		if err != nil {
			return nil, err
		}
		out = append(out, Link{Kind: "same_table", What: table, Here: here, Op: strings.Trim(x.ops, ","),
			There: Place{At: where(f.Source, f.Path, lines[0]), In: sym.name, Code: f.excerpt(lines[0], 1, 4)}})
	}
	return out, nil
}
