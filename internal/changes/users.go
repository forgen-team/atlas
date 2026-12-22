package changes

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/impact"
)

// User is a place that used what a breaking change took away, in the
// snapshots before the change: who calls the route, imports the name or
// reads the table. Still: it uses it in the snapshots of the change too —
// the change breaks it.
type User struct {
	File   string `json:"file"` // "<repo>:<path>"
	Line   int    `json:"line,omitempty"`
	Symbol string `json:"symbol,omitempty"`
	Via    string `json:"via"` // http, import, call_resolved, call_name_only, db
	Still  bool   `json:"still,omitempty"`
	// Text is the code at Line: where it still uses it in the change when
	// Still, else where it used it before.
	Text string `json:"text,omitempty"`
}

// ShownUsers is how many users a breaking change lists (MoreUsers: the rest).
const ShownUsers = 5

// world is the snapshots code is read from at one time: the changed
// repository's own, and each other repository's newest by then.
type world map[string]string // snapshot id → repository name

type httpCall struct {
	snap, repo, path, method, url, symbol string
	line                                  int
}

// usage finds the users of a row's breaking changes, reading each world once.
type usage struct {
	db          *sql.DB
	t           *texts
	repo        string
	before, now world
	nowOf       map[string]string // repository → its snapshot in now
	calls       map[string][]httpCall
	noise       noiseOf
}

// newUsage reads the other repositories as they were when the row's snapshot
// was taken (each one's newest by then), before and now alike.
func newUsage(ctx context.Context, db *sql.DB, t *texts, sourceID, repo, prev, now string) (*usage, error) {
	return newUsageOf(ctx, db, t, sourceID, repo, prev, now, false)
}

// newUsageOf is newUsage; latest: the row is judged against the code as it
// is now — the changed repository keeps the row's snapshot, every other one
// its newest done snapshot whenever it was taken (the world before stays as
// it was), so a place fixed after the change no longer still uses it.
func newUsageOf(ctx context.Context, db *sql.DB, t *texts, sourceID, repo, prev, now string, latest bool) (*usage, error) {
	u := &usage{db: db, t: t, repo: repo, before: world{prev: repo}, now: world{now: repo},
		nowOf: map[string]string{repo: now}, calls: map[string][]httpCall{}, noise: noiseOf{}}
	others := func(q string, args ...any) (map[string]string, []string, error) {
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, nil, fmt.Errorf("snapshots of other repositories: %w", err)
		}
		defer rows.Close()
		byName := map[string]string{}
		var order []string
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				return nil, nil, err
			}
			if _, ok := byName[name]; ok || name == repo {
				continue
			}
			byName[name] = id
			order = append(order, name)
		}
		return byName, order, rows.Err()
	}
	then, order, err := others(`SELECT s.id, src.name FROM snapshots s JOIN sources src ON src.id = s.source_id
		WHERE s.status = 'done' AND s.source_id != ? AND s.taken_at <= (SELECT taken_at FROM snapshots WHERE id = ?)
		ORDER BY s.taken_at DESC, s.id DESC`, sourceID, now)
	if err != nil {
		return nil, err
	}
	for _, name := range order {
		u.before[then[name]] = name
	}
	if !latest {
		for _, name := range order {
			u.now[then[name]], u.nowOf[name] = name, then[name]
		}
		return u, nil
	}
	newest, order, err := others(`SELECT s.id, src.name FROM snapshots s JOIN sources src ON src.id = s.source_id
		WHERE s.status = 'done' AND s.source_id != ? ORDER BY s.taken_at DESC, s.id DESC`, sourceID)
	if err != nil {
		return nil, err
	}
	for _, name := range order {
		u.now[newest[name]], u.nowOf[name] = name, newest[name]
	}
	return u, nil
}

func (w world) ids() []any {
	out := make([]any, 0, len(w))
	for id := range w {
		out = append(out, id)
	}
	return out
}

func marks(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

// fill gives each breaking change its users (both worlds must exist).
func (u *usage) fill(ctx context.Context, list []Break) error {
	for i := range list {
		var all []User
		var err error
		switch list[i].Kind {
		case "route":
			all, err = u.routeUsers(ctx, list[i])
		case "export":
			all, err = u.exportUsers(ctx, list[i])
		case "table", "column":
			all, err = u.tableUsers(ctx, list[i])
		}
		if err != nil {
			return err
		}
		sort.SliceStable(all, func(a, b int) bool {
			if all[a].Still != all[b].Still {
				return all[a].Still
			}
			return all[a].File < all[b].File
		})
		list[i].Still = 0
		for _, x := range all {
			if x.Still {
				list[i].Still++
			}
		}
		if len(all) > ShownUsers {
			list[i].MoreUsers = len(all) - ShownUsers
			all = all[:ShownUsers]
		}
		list[i].Users, list[i].Checked = all, true
		if err := u.code(ctx, &list[i]); err != nil {
			return err
		}
	}
	return nil
}

func (u *usage) callsOf(ctx context.Context, w world, key string) ([]httpCall, error) {
	if c, ok := u.calls[key]; ok {
		return c, nil
	}
	rows, err := u.db.QueryContext(ctx, `SELECT f.snapshot_id, f.path, COALESCE(h.method, ''), h.url_pattern, COALESCE(h.line, 0), COALESCE(y.name, '')
		FROM http_calls h JOIN files f ON f.id = h.file_id LEFT JOIN symbols y ON y.id = h.symbol
		WHERE f.snapshot_id IN (`+marks(len(w))+`)`, w.ids()...)
	if err != nil {
		return nil, fmt.Errorf("api calls: %w", err)
	}
	defer rows.Close()
	var out []httpCall
	for rows.Next() {
		var c httpCall
		if err := rows.Scan(&c.snap, &c.path, &c.method, &c.url, &c.line, &c.symbol); err != nil {
			return nil, err
		}
		if u.noise.is(c.path) {
			continue
		}
		c.repo = w[c.snap]
		out = append(out, c)
	}
	u.calls[key] = out
	return out, rows.Err()
}

// routeUsers are the API calls that reach the route (its method, its path
// with up to two leading segments more for a gateway or prefix).
func (u *usage) routeUsers(ctx context.Context, b Break) ([]User, error) {
	method, pattern, ok := strings.Cut(b.Name, " ")
	if !ok {
		method, pattern = "", b.Name
	}
	before, err := u.callsOf(ctx, u.before, "before")
	if err != nil {
		return nil, err
	}
	now, err := u.callsOf(ctx, u.now, "now")
	if err != nil {
		return nil, err
	}
	still := map[string]httpCall{}
	for _, c := range now {
		k := c.repo + ":" + c.path
		if _, ok := still[k]; !ok && callReaches(c.method, c.url, method, pattern) {
			still[k] = c
		}
	}
	var out []User
	seen := map[string]bool{}
	for _, c := range before {
		k := c.repo + ":" + c.path
		if seen[k] || !callReaches(c.method, c.url, method, pattern) {
			continue
		}
		seen[k] = true
		x := User{File: k, Line: c.line, Symbol: c.symbol, Via: "http"}
		at := c
		if n, ok := still[k]; ok {
			x.Still, x.Line, x.Symbol, at = true, n.line, n.symbol, n
		}
		text, err := u.lineText(ctx, at.snap, at.path, at.line)
		if err != nil {
			return nil, err
		}
		x.Text = text
		out = append(out, x)
	}
	return out, nil
}

// segments of a URL or route pattern: no host, query or empty segment, a
// parameter (:id, {id}, *, ${…}) as ":".
func segments(u string) []string {
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
		if j := strings.IndexByte(u, '/'); j >= 0 {
			u = u[j:]
		} else {
			u = ""
		}
	}
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	var out []string
	for s := range strings.SplitSeq(u, "/") {
		switch {
		case s == "":
		case strings.HasPrefix(s, ":") || strings.HasPrefix(s, "{") || s == "*" || strings.Contains(s, "${"):
			out = append(out, ":")
		default:
			out = append(out, s)
		}
	}
	return out
}

// callReaches: a call (method, url) reaches the route (method, pattern) —
// same method (or either unknown), the route's segments at the end of the
// call's with at most two more before, and at least one literal in common.
func callReaches(callMethod, url, method, pattern string) bool {
	if callMethod != "" && method != "" && method != "ALL" && !strings.EqualFold(callMethod, method) {
		return false
	}
	c, r := segments(url), segments(pattern)
	extra := len(c) - len(r)
	if len(r) == 0 || extra < 0 || extra > 2 {
		return false
	}
	literal := false
	for k := range r {
		a := c[extra+k]
		switch {
		case a == r[k]:
			literal = literal || a != ":"
		case a == ":" || r[k] == ":":
		default:
			return false
		}
	}
	return literal
}

// fileID is the file's id in the snapshot (0 when it is not there).
func (u *usage) fileID(ctx context.Context, snapshotID, p string) (int64, error) {
	var id int64
	err := u.db.QueryRowContext(ctx, `SELECT id FROM files WHERE snapshot_id = ? AND path = ?`, snapshotID, p).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return id, err
}

// content of a repository's file in the now world ("" and false when it is gone).
func (u *usage) nowContent(ctx context.Context, repo, p string) (string, bool, error) {
	snap, ok := u.nowOf[repo]
	if !ok {
		return "", false, nil
	}
	l, ok, err := u.t.lines(ctx, snap, p)
	return strings.Join(l, "\n"), ok, err
}

type edgeUse struct {
	snap, repo, path, kind, symbol, detail string
	toSymbol                               sql.NullInt64
	line                                   int
}

func (u *usage) edgesTo(ctx context.Context, q string, args ...any) ([]edgeUse, error) {
	rows, err := u.db.QueryContext(ctx, `SELECT f.snapshot_id, src.name, f.path, e.kind, COALESCE(y.name, ''), COALESCE(e.detail_json, '{}'), e.to_symbol, COALESCE(e.site_line, 0)
		FROM edges e JOIN files f ON f.id = e.from_file JOIN snapshots s ON s.id = f.snapshot_id JOIN sources src ON src.id = s.source_id
		LEFT JOIN symbols y ON y.id = e.from_symbol WHERE `+q+` ORDER BY f.path, e.site_line`, args...)
	if err != nil {
		return nil, fmt.Errorf("users: %w", err)
	}
	defer rows.Close()
	var out []edgeUse
	for rows.Next() {
		var e edgeUse
		if err := rows.Scan(&e.snap, &e.repo, &e.path, &e.kind, &e.symbol, &e.detail, &e.toSymbol, &e.line); err != nil {
			return nil, err
		}
		if !u.noise.is(e.path) {
			out = append(out, e)
		}
	}
	return out, rows.Err()
}

// exportUsers are the files that imported or called the name before; one
// still uses it when, in the change, it still names it next to the module
// it came from.
func (u *usage) exportUsers(ctx context.Context, b Break) ([]User, error) {
	prev, p := u.prevOf(), pathOf(b.File)
	fid, err := u.fileID(ctx, prev, p)
	if err != nil || fid == 0 {
		return nil, err
	}
	var sym sql.NullInt64
	var symPath string
	err = u.db.QueryRowContext(ctx, `SELECT id, symbol_path FROM symbols WHERE file_id = ? AND name = ? AND exported = 1 ORDER BY start_line LIMIT 1`,
		fid, b.Name).Scan(&sym, &symPath)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	edges, err := u.edgesTo(ctx, `e.kind IN ('import','call_resolved','call_name_only') AND (e.to_symbol = ? OR (e.to_file = ? AND e.to_symbol IS NULL AND e.kind = 'import'))`,
		sym, fid)
	if err != nil {
		return nil, err
	}
	module := strings.TrimSuffix(path.Base(p), path.Ext(p))
	if module == "index" {
		module = path.Base(path.Dir(p))
	}
	var out []User
	seen := map[string]bool{}
	for _, e := range edges {
		k := e.repo + ":" + e.path
		if seen[k] || e.repo == u.repo && e.path == p || !e.toSymbol.Valid && !binds(e.detail, b.Name, symPath) {
			continue
		}
		seen[k] = true
		content, ok, err := u.nowContent(ctx, e.repo, e.path)
		if err != nil {
			return nil, err
		}
		x := User{File: k, Line: e.line, Symbol: e.symbol, Via: e.kind}
		if at := named(content, b.Name, false); ok && len(at) > 0 && strings.Contains(content, module) {
			x.Still, x.Line = true, at[0]
			x.Text = strings.TrimSpace(strings.Split(content, "\n")[at[0]-1])
		} else if x.Text, err = u.lineText(ctx, e.snap, e.path, e.line); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

// binds: an import edge's detail takes the name (by name, or resolved to the symbol).
func binds(detail, name, symPath string) bool {
	var d struct {
		Names   *[]string `json:"names"`
		Symbols []string  `json:"symbols"`
	}
	if json.Unmarshal([]byte(detail), &d) != nil || d.Names == nil {
		return false
	}
	return slices.Contains(*d.Names, name) || symPath != "" && slices.Contains(d.Symbols, symPath)
}

// tableUsers are the files whose code used the table before (for a column:
// those of them naming the column); one still uses it when its code still
// names it in the change.
func (u *usage) tableUsers(ctx context.Context, b Break) ([]User, error) {
	table, col := b.Name, ""
	if b.Kind == "column" {
		table, col, _ = strings.Cut(b.Name, ".")
	}
	prev, p := u.prevOf(), pathOf(b.File)
	fid, err := u.fileID(ctx, prev, p)
	if err != nil || fid == 0 {
		return nil, err
	}
	edges, err := u.edgesTo(ctx, `e.kind = 'db' AND e.to_file = ? AND json_extract(e.detail_json, '$.table') = ?`, fid, table)
	if err != nil {
		return nil, err
	}
	var out []User
	seen := map[string]bool{}
	for _, e := range edges {
		k := e.repo + ":" + e.path
		if seen[k] || e.repo == u.repo && e.path == p {
			continue
		}
		seen[k] = true
		line := e.line
		if col != "" {
			l, ok, err := u.t.lines(ctx, e.snap, e.path)
			if err != nil {
				return nil, err
			}
			at := columnLines(strings.Join(l, "\n"), table, col)
			if !ok || len(at) == 0 {
				continue
			}
			line = at[0]
		}
		content, ok, err := u.nowContent(ctx, e.repo, e.path)
		if err != nil {
			return nil, err
		}
		x := User{File: k, Line: line, Symbol: e.symbol, Via: "db"}
		at := named(content, table, false)
		if col != "" {
			at = columnLines(content, table, col)
		}
		if ok && len(at) > 0 {
			x.Still, x.Line = true, at[0]
			x.Text = strings.TrimSpace(strings.Split(content, "\n")[at[0]-1])
		} else if x.Text, err = u.lineText(ctx, e.snap, e.path, line); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

func (u *usage) prevOf() string {
	for id, repo := range u.before {
		if repo == u.repo {
			return id
		}
	}
	return ""
}

func pathOf(file string) string {
	_, p, ok := strings.Cut(file, ":")
	if !ok {
		return file
	}
	return p
}

// nearTable: how many lines before a column's mention its table must be named.
const nearTable = 15

// columnLines are the lines naming the column (as a string or property)
// at most nearTable lines after a line naming its table — the column of
// that table, not a column of the same name of another table.
func columnLines(content, table, col string) []int {
	tables := named(content, table, false)
	var out []int
	for _, n := range named(content, col, true) {
		for _, m := range tables {
			if m <= n && n-m <= nearTable {
				out = append(out, n)
				break
			}
		}
	}
	return out
}

// named are the code lines of content (comments left out) naming name as a
// whole word; field: only as a string ('name') or a property (.name) — a
// column, not the same word in a message.
func named(content, name string, field bool) []int {
	lines := strings.Split(content, "\n")
	var out []int
	for _, n := range impact.CodeMentionLines(content, name) {
		if n >= 1 && n <= len(lines) && wordIn(lines[n-1], name, field) {
			out = append(out, n)
		}
	}
	return out
}

func wordIn(line, name string, field bool) bool {
	ident := func(c byte) bool {
		return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	quote := func(c byte) bool { return c == '\'' || c == '"' || c == '`' }
	for at := 0; ; {
		i := strings.Index(line[at:], name)
		if i < 0 {
			return false
		}
		i += at
		var before, after byte
		if i > 0 {
			before = line[i-1]
		}
		if j := i + len(name); j < len(line) {
			after = line[j]
		}
		whole := !ident(before) && !ident(after)
		if whole && (!field || quote(before) && quote(after) || before == '.') {
			return true
		}
		at = i + len(name)
	}
}
