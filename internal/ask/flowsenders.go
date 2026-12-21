package ask

import (
	"context"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
)

// The other makers of a chain's rows are often other ways the same thing is
// sent: another screen's API, or a private API another repository calls.
// Their entry is a route handler, so where its request comes from is found
// the way the chain's own caller is: the client files whose http calls reach
// the route and the screen above them, or, where no http call reaches it (a
// function invoked by name, its event carrying the path), the code of
// another repository naming the route's path as a whole literal and the
// functions calling that code.
const (
	maxSenderRoutes = 8 // maker routes whose senders are looked up
	makerRoutes     = 2 // routes of one maker looked up
	senderScreens   = 2 // screens calling one route's client listed
	senderCallers   = 2 // functions above another repository's code naming a route's path
	minSenderPath   = 2 // path segments a route needs before its literal is looked up
	senderWrites    = 1 // tables listed that a function calling another repository's route writes
)

// makerSenders fills the Senders of the makers entering through routes
// (maxSenderRoutes routes at most), each file once.
func (s searcher) makerSenders(ctx context.Context, snaps map[string]string, makers []flow.Place, app string, own map[int64]bool) error {
	sourceOf := map[string]string{}
	for name, id := range snaps {
		sourceOf[id] = name
	}
	var nf *filerole.Filter
	seen := map[string]bool{}
	for i := range makers {
		seen[makers[i].Source+":"+makers[i].Path+"#"+fileBase(makers[i].Path)] = true
	}
	send := func(p *flow.Place, route string) error {
		callers, err := flow.RouteCallers(ctx, s.db, route)
		if err != nil {
			return err
		}
		var found []flow.Place
		screens := false
		if len(callers) > 0 {
			found, screens, err = s.screenSenders(ctx, snaps, callers, app, own)
		}
		// no screen above any of the route's callers (another repository's
		// server code calling it): the code naming its path, as when no caller
		// is linked
		if err == nil && !screens {
			if nf == nil {
				if nf, err = filerole.LoadFilter(ctx, s.db); err != nil {
					return err
				}
			}
			found, err = s.pathSenders(ctx, snaps, sourceOf, nf, p.Source, route)
		}
		if err != nil {
			return err
		}
		for _, f := range found {
			if k := f.Source + ":" + f.Path + "#" + f.Label; !seen[k] {
				seen[k] = true
				p.Senders = append(p.Senders, f)
			}
		}
		return nil
	}
	looked := 0
	for i := range makers {
		for _, route := range makers[i].Routes[:min(len(makers[i].Routes), makerRoutes)] {
			if looked >= maxSenderRoutes {
				break
			}
			looked++
			if err := send(&makers[i], route); err != nil {
				return err
			}
		}
	}
	return nil
}

// screenSenders are the client files sending a route's request and the
// screens above them (senderRoots; app is the repository of the chain's
// screen) with the page a router opens holding each (the page alone when the
// screen is of its folder). screens: some caller has a screen above it.
func (s searcher) screenSenders(ctx context.Context, snaps map[string]string, callers []flow.Step, app string, own map[int64]bool) (_ []flow.Place, screens bool, _ error) {
	roots, err := s.screenRoots(ctx, snaps, callers)
	if err != nil || len(roots) == 0 {
		return nil, false, err
	}
	roots = s.senderRoots(roots, callers, app, own)
	var out []flow.Place
	have := map[string]bool{}
	put := func(p flow.Place) {
		if !have[p.Path] {
			have[p.Path] = true
			out = append(out, p)
		}
	}
	for _, r := range roots {
		c := callers[r.caller]
		if path, _, _ := strings.Cut(c.Sub, ":"); path != r.path {
			put(flow.Place{Label: fileBase(path), Source: c.Source, Path: path})
		}
		// the screen, unless the page people open holding it is of its folder
		page, err := s.routedPage(ctx, r.id, map[int64]bool{r.id: true}, 0)
		if err != nil {
			return nil, true, err
		}
		if page == "" || filepath.Dir(page) != filepath.Dir(r.path) {
			put(flow.Place{Label: fileBase(r.path), Source: c.Source, Path: r.path, Line: r.hook})
		}
		if page != "" {
			put(flow.Place{Label: fileBase(page), Source: c.Source, Path: page})
		}
	}
	return out, true, nil
}

// senderRoots are the screens of roots listed as a route's senders, at most
// senderScreens: those of app when it holds any, not the chain's own (own:
// shown already), only the ones named like the question (a route many screens
// call is no lead to the question's own screens otherwise), the ones named
// most like it first, pages first.
func (s searcher) senderRoots(roots []*screen, callers []flow.Step, app string, own map[int64]bool) []*screen {
	named := func(r *screen) int {
		_, w := matchConcepts(s.concepts, r.path)
		return w
	}
	if app != "" {
		var mine []*screen
		for _, r := range roots {
			if callers[r.caller].Source == app {
				mine = append(mine, r)
			}
		}
		if len(mine) > 0 {
			roots = mine
		}
	}
	roots = slices.DeleteFunc(slices.Clone(roots), func(r *screen) bool { return own[r.id] || named(r) == 0 })
	score := func(r *screen) int {
		w := named(r)
		if pageDir(r.path) {
			w++
		}
		return w
	}
	sort.SliceStable(roots, func(i, j int) bool { return score(roots[i]) > score(roots[j]) })
	return roots[:min(len(roots), senderScreens)]
}

// routedPage is the page holding a screen that a router file opens (imports
// dynamically): the screen itself or a file using it in its template,
// pageHops up at most, the users of its own folder first. "" when none.
func (s searcher) routedPage(ctx context.Context, fileID int64, seen map[int64]bool, hop int) (string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.id, f.path, COALESCE(json_extract(e.detail_json, '$.form'), ''), t.path FROM edges e
		JOIN files f ON f.id = e.from_file JOIN files t ON t.id = e.to_file
		WHERE e.to_file = ? AND e.kind = 'import' AND f.excluded_reason IS NULL ORDER BY f.path`, fileID)
	if err != nil {
		return "", err
	}
	type user struct {
		id   int64
		same bool
	}
	var users []user
	routed, self := false, ""
	for rows.Next() {
		var id int64
		var path, form, to string
		if err := rows.Scan(&id, &path, &form, &to); err != nil {
			rows.Close()
			return "", err
		}
		self = to
		switch {
		case filerole.Noise(filerole.Of(path)):
		case form == "dynamic" && !isScreenFile(path):
			routed = true
		case form == "template" && !seen[id]:
			seen[id] = true
			users = append(users, user{id, filepath.Dir(path) == filepath.Dir(to)})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}
	if self == "" {
		if err := s.db.QueryRowContext(ctx, `SELECT path FROM files WHERE id = ?`, fileID).Scan(&self); err != nil {
			return "", err
		}
	}
	// a page: a client route renders it (pages), else a router file loads it
	if routes, err := s.clientRoutes(ctx, aroundFile{id: fileID, path: self}); err != nil || len(routes) > 0 || routed {
		return self, err
	}
	if hop >= pageHops {
		return "", nil
	}
	sort.SliceStable(users, func(i, j int) bool { return users[i].same && !users[j].same })
	for _, u := range users {
		page, err := s.routedPage(ctx, u.id, seen, hop+1)
		if err != nil || page != "" {
			return page, err
		}
	}
	return "", nil
}

// pathSenders are the code files of other repositories naming a route's
// path as a whole literal, each with the functions of other files calling
// the function naming it and the table each of those records the outcome in.
func (s searcher) pathSenders(ctx context.Context, snaps, sourceOf map[string]string, nf *filerole.Filter, source, route string) ([]flow.Place, error) {
	path := senderPath(route)
	if path == "" {
		return nil, nil
	}
	found, err := s.quoting(ctx, path, sourceOf, nf)
	if err != nil {
		return nil, err
	}
	var out []flow.Place
	for _, f := range found {
		if f.yaml || f.source == source || filerole.IsTest(f.path) {
			continue
		}
		out = append(out, flow.Place{Label: fileBase(f.path), Source: f.source, Path: f.path, Line: f.line})
		snap := snaps[f.source]
		fileID, err := s.fileID(ctx, snap, f.path)
		if err != nil || fileID == 0 {
			return out, err
		}
		sym, err := s.symbolIDAt(ctx, fileID, f.line)
		if err != nil || sym == 0 {
			return out, err
		}
		ups, err := s.callersOf(ctx, []int64{sym})
		if err != nil {
			return nil, err
		}
		n := 0
		seen := map[string]bool{f.path: true}
		for _, u := range ups {
			if n >= senderCallers || seen[u.path] || u.snap != snap || filerole.Noise(filerole.Of(u.path)) || filerole.IsTest(u.path) {
				continue
			}
			seen[u.path] = true
			n++
			out = append(out, flow.Place{Label: fileBase(u.path), Source: f.source, Path: u.path, Line: u.line})
			// the table it records the call's outcome in
			writes, err := flow.SymbolWrites(ctx, s.db, f.source+":"+u.path, u.line, senderWrites)
			if err != nil {
				return nil, err
			}
			out = append(out, writes...)
		}
		break // one repository's client is enough
	}
	return out, nil
}

// senderPath is the path of a route key ("<source>:<METHOD> <path>") whose
// literal names it: "" for a short or parameterised path (no name of its
// own).
func senderPath(route string) string {
	_, label, _ := strings.Cut(route, ":")
	_, path, _ := strings.Cut(label, " ")
	if len(strings.FieldsFunc(path, func(r rune) bool { return r == '/' })) < minSenderPath || strings.ContainsAny(path, ":*{") {
		return ""
	}
	return path
}
