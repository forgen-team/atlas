package ask

import (
	"database/sql"
	"path/filepath"
	"sort"
	"strings"
)

// The other requests a screen sends besides the chain's (the lookups and
// checks behind its fields: an eligibility check, the amounts it reads)
// are part of the feature too. They are listed by place: the client
// calling them, the route file and the server files its handler calls.
const (
	aroundCalls       = 6 // other requests listed for the screens
	aroundCallHops    = 2 // calls followed from a screen to a client sending a request (screen → hook → client)
	aroundClientRoute = 3 // a client sending more requests than this dispatches many (a generic api), not one
	aroundCallServer  = 2 // server files listed per request below its route file
	aroundCallShared  = 3 // a server file the handlers of more modules than this call is shared ground (auth, entities), not the request's
)

type screenCall struct {
	label    string // METHOD pattern
	route    int64
	client   aroundFile
	callers  map[int64]bool // the screen files reaching it
	write    bool           // not a GET: an action or a check people trigger
	resource bool           // shares a path word with the chain's route
	firstUse int            // the first screen file (in order) reaching it
}

// calls lists the requests the screen files send through their hooks and
// clients other than skip (the chain's and the sibling requests), actions
// and checks first, then the ones more of the files send.
func (a *around) calls(prio int, files []aroundFile, skip map[string]bool) error {
	byRoute := map[int64]*screenCall{}
	for i, f := range files {
		rows, err := a.s.db.QueryContext(a.ctx, `WITH RECURSIVE r(sym, d) AS (
				SELECT DISTINCT to_symbol, 1 FROM edges WHERE from_file = ? AND kind = 'call_resolved' AND to_symbol IS NOT NULL
				UNION SELECT e.to_symbol, r.d + 1 FROM edges e JOIN r ON e.from_symbol = r.sym
				WHERE +e.kind = 'call_resolved' AND r.d < ? AND e.to_symbol IS NOT NULL)
			SELECT DISTINCT CAST(json_extract(h.detail_json, '$.route') AS INTEGER), COALESCE(json_extract(h.detail_json, '$.method'), ''),
				COALESCE(json_extract(h.detail_json, '$.pattern'), ''), c.id, c.path
			FROM r CROSS JOIN edges h ON h.from_symbol = r.sym AND +h.kind = 'http' JOIN files c ON c.id = h.from_file
			WHERE json_extract(h.detail_json, '$.route') IS NOT NULL AND c.excluded_reason IS NULL
				AND (SELECT COUNT(*) FROM edges x WHERE x.from_symbol = r.sym AND x.kind = 'http') <= ?`,
			f.id, aroundCallHops, aroundClientRoute)
		if err != nil {
			return err
		}
		for rows.Next() {
			var route int64
			var method, pattern, path string
			var cid int64
			if err := rows.Scan(&route, &method, &pattern, &cid, &path); err != nil {
				rows.Close()
				return err
			}
			label := strings.ToUpper(method) + " " + pattern
			if skip[label] {
				continue
			}
			c := byRoute[route]
			if c == nil {
				c = &screenCall{label: label, route: route, client: aroundFile{cid, f.snap, path}, callers: map[int64]bool{}, write: !strings.EqualFold(method, "GET"), resource: a.sharesWord(pattern), firstUse: i}
				byRoute[route] = c
			}
			c.callers[f.id] = true
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	list := make([]*screenCall, 0, len(byRoute))
	for _, c := range byRoute {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		x, y := list[i], list[j]
		if x.write != y.write {
			return x.write
		}
		if x.resource != y.resource {
			return x.resource
		}
		if len(x.callers) != len(y.callers) {
			return len(x.callers) > len(y.callers)
		}
		if x.firstUse != y.firstUse {
			return x.firstUse < y.firstUse
		}
		return x.label < y.label
	})
	if len(list) == 0 {
		return nil
	}
	handlers, err := a.routeHandlers()
	if err != nil {
		return err
	}
	for _, c := range list[:min(len(list), aroundCalls)] {
		a.add(prio, "client", c.client, 0, "", "sends "+c.label)
		server, err := a.routeServer(c.route, handlers)
		if err != nil {
			return err
		}
		for _, f := range server {
			a.add(prio, "server", f, 0, "", "serves "+c.label+" (sent by the screens)")
		}
	}
	return nil
}

// routeServer is the route's file and the files its handler calls into
// directly (its services), aroundCallServer at most, leaving out shared
// ground. handlers maps the routes' handler symbols to their route files.
func (a *around) routeServer(route int64, handlers map[int64]string) ([]aroundFile, error) {
	var rf aroundFile
	var handler sql.NullInt64
	err := a.s.db.QueryRowContext(a.ctx, `SELECT f.id, f.snapshot_id, f.path, r.handler_symbol FROM routes r JOIN files f ON f.id = r.file_id WHERE r.id = ?`, route).
		Scan(&rf.id, &rf.snap, &rf.path, &handler)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := []aroundFile{rf}
	if !handler.Valid {
		return out, nil
	}
	rows, err := a.s.db.QueryContext(a.ctx, `SELECT f.id, f.snapshot_id, f.path FROM edges e JOIN symbols y ON y.id = e.to_symbol JOIN files f ON f.id = y.file_id
		WHERE e.from_symbol = ? AND e.kind = 'call_resolved' AND f.id <> ? AND f.excluded_reason IS NULL
		GROUP BY f.id ORDER BY MIN(e.site_line), f.path`, handler.Int64, rf.id)
	if err != nil {
		return nil, err
	}
	var callees []aroundFile
	for rows.Next() {
		var f aroundFile
		if err := rows.Scan(&f.id, &f.snap, &f.path); err != nil {
			rows.Close()
			return nil, err
		}
		if !strings.Contains(f.path, "node_modules/") && !strings.Contains(filepath.ToSlash(f.path), "/submodules/") {
			callees = append(callees, f)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, f := range callees {
		if len(out) > aroundCallServer {
			break
		}
		shared, err := a.sharedServer(f, handlers)
		if err != nil {
			return nil, err
		}
		if !shared {
			out = append(out, f)
		}
	}
	return out, nil
}

// routeHandlers maps every route's handler symbol to its route file.
func (a *around) routeHandlers() (map[int64]string, error) {
	rows, err := a.s.db.QueryContext(a.ctx, `SELECT r.handler_symbol, f.path FROM routes r JOIN files f ON f.id = r.file_id WHERE r.handler_symbol IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, rows.Err()
}

// sharedServer: the handlers calling into f sit in more modules (the route
// file's top folders) than aroundCallShared.
func (a *around) sharedServer(f aroundFile, handlers map[int64]string) (bool, error) {
	rows, err := a.s.db.QueryContext(a.ctx, `SELECT DISTINCT e.from_symbol FROM symbols y JOIN edges e ON e.to_symbol = y.id
		WHERE y.file_id = ? AND +e.kind = 'call_resolved' AND e.from_symbol IS NOT NULL`, f.id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	mods := map[string]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return false, err
		}
		if p, ok := handlers[id]; ok {
			mods[routeModule(p)] = true
		}
	}
	return len(mods) > aroundCallShared, rows.Err()
}

// routeModule is the folder a route file's module sits in (src/desk/routes/x.ts → src/desk).
func routeModule(path string) string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	return strings.Join(parts[:min(len(parts)-1, 2)], "/")
}

// sharesWord: a literal segment of pattern, or a dash-separated word of one,
// is a word of the chain's route.
func (a *around) sharesWord(pattern string) bool {
	for _, seg := range strings.Split(pattern, "/") {
		if seg == "" || strings.HasPrefix(seg, ":") || strings.HasPrefix(seg, "{") {
			continue
		}
		seg = strings.ToLower(seg)
		if a.resource[seg] {
			return true
		}
		for _, w := range strings.Split(seg, "-") {
			if a.resource[w] {
				return true
			}
		}
	}
	return false
}
