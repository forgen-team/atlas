package ask

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
)

// Where a screen is registered to be opened: the client route table naming
// the page the screen is drawn on, and the menu list linking to that
// route's path (or a path above it). A component two or three template
// levels under a page has no importer naming it as a page, so the page is
// found by climbing its users until a file some client route renders.
const (
	pageHops    = 4  // import levels climbed from a screen to its page
	pageVisited = 60 // files looked at on the way up
	pageMax     = 2  // pages listed for one set of screens
)

// clientRoute is a client route rendering a page file.
type clientRoute struct {
	path string     // the route's full path
	file aroundFile // the route table
}

// pages climbs from the roots through the files drawing or importing them
// (breadth first, pageHops levels) to the files a client route renders,
// stopping at each one found, and lists for each such page (pageMax at
// most, nearest first) the page itself, the route table's line naming it
// and the menu entry linking to its path or the nearest path above it.
func (a *around) pages(prio int, roots []aroundFile, tree map[int64]bool) error {
	type step struct {
		f     aroundFile
		depth int
	}
	queue := make([]step, 0, len(roots))
	seen := map[int64]bool{}
	for _, r := range roots {
		if !seen[r.id] {
			seen[r.id] = true
			queue = append(queue, step{r, 0})
		}
	}
	found := 0
	for i := 0; i < len(queue) && found < pageMax; i++ {
		st := queue[i]
		routes, err := a.routesOf(st.f)
		if err != nil {
			return err
		}
		if len(routes) > 0 {
			found++
			if err := a.page(prio, st.f, routes[0], tree); err != nil {
				return err
			}
			continue // the page's own users are routers and layouts
		}
		if st.depth >= pageHops {
			continue
		}
		users, err := a.importers(st.f, []string{"template", "static", "dynamic"})
		if err != nil {
			return err
		}
		for _, u := range users {
			if seen[u.id] || len(seen) >= pageVisited || !isScreenFile(u.path) {
				continue
			}
			seen[u.id] = true
			queue = append(queue, step{u, st.depth + 1})
		}
	}
	return nil
}

// page lists a page, the route table line naming it and the menu entry
// linking to its path (or the nearest path above it).
func (a *around) page(prio int, p aroundFile, r clientRoute, tree map[int64]bool) error {
	if !tree[p.id] {
		a.add(prio, "entry", p, 0, "", "page of route "+r.path)
	}
	lines, err := a.lines(r.file)
	if err != nil {
		return err
	}
	a.add(prio, "entry", r.file, routeLine(lines, r.path), r.path, "routes "+filepath.Base(p.path))
	menu, line, err := a.menuOf(p.snap, r.path)
	if err != nil || menu.id == 0 {
		return err
	}
	a.add(prio, "entry", menu, line, "", "menu entry linking "+r.path)
	return nil
}

// routesOf are the client routes rendering f (their handler is a symbol of
// f, a screen file), shortest path first.
func (a *around) routesOf(f aroundFile) ([]clientRoute, error) {
	return a.s.clientRoutes(a.ctx, f)
}

// clientRoutes are the client routes rendering f (their handler is a symbol
// of f, a screen file), shortest path first: f is a page.
func (s searcher) clientRoutes(ctx context.Context, f aroundFile) ([]clientRoute, error) {
	if !isScreenFile(f.path) {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT r.path_pattern, rf.id, rf.path FROM symbols h JOIN routes r ON r.handler_symbol = h.id
		JOIN files rf ON rf.id = r.file_id WHERE h.file_id = ? AND rf.excluded_reason IS NULL
		ORDER BY length(r.path_pattern), r.id`, f.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []clientRoute
	for rows.Next() {
		r := clientRoute{file: aroundFile{snap: f.snap}}
		if err := rows.Scan(&r.path, &r.file.id, &r.file.path); err != nil {
			return nil, err
		}
		if strings.HasPrefix(r.path, "/") {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// menuOf is the menu entry (ui_labels kind menu) of the snapshot linking to
// path, or else to the nearest path above it, with its line.
func (a *around) menuOf(snap, path string) (aroundFile, int, error) {
	for p := strings.TrimSuffix(path, "/"); p != ""; p = parentPath(p) {
		var f aroundFile
		var line int
		err := a.s.db.QueryRowContext(a.ctx, `SELECT f.id, f.path, COALESCE(l.line, 0) FROM ui_labels l JOIN files f ON f.id = l.file_id
			WHERE f.snapshot_id = ? AND l.kind = 'menu' AND l.path = ? AND f.excluded_reason IS NULL ORDER BY l.id LIMIT 1`, snap, p).Scan(&f.id, &f.path, &line)
		if err == nil {
			f.snap = snap
			return f, line, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return aroundFile{}, 0, err
		}
	}
	return aroundFile{}, 0, nil
}

// parentPath drops the last segment of a route path (/a/b → /a, /a → "").
func parentPath(p string) string {
	i := strings.LastIndex(p, "/")
	if i <= 0 {
		return ""
	}
	return p[:i]
}

// routeLine is the line of the route table naming path: the full path
// quoted, else its last segment quoted as a nested route's path.
func routeLine(lines []string, path string) int {
	full := regexp.MustCompile("['\"`]" + regexp.QuoteMeta(path) + "/?['\"`]")
	seg := path[strings.LastIndex(path, "/")+1:]
	nested := regexp.MustCompile(`\bpath\s*:\s*['"` + "`" + `]` + regexp.QuoteMeta(seg) + `['"` + "`" + `]`)
	for _, re := range []*regexp.Regexp{full, nested} {
		for i, l := range lines {
			if seg != "" && re.MatchString(l) {
				return i + 1
			}
		}
	}
	return 0
}
