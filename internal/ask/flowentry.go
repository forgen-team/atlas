package ask

import (
	"context"

	"github.com/forgen-team/atlas/internal/flow"
)

// moduleAround are the places framing the chain in its module, past the
// screens' own surroundings: the module's helpers and the shared packages'
// files the chain calls (the calculations its steps apply), and the server
// file registering the chain's route with the other routes of its module,
// those route files, the services behind them and the screen sending their
// requests (the module's other APIs). Only for a chain in a module (a registering
// file listing its other route files: RouteModule): an app's root has no
// module to frame the chain in. Files of known are left out.
func (s searcher) moduleAround(ctx context.Context, snaps map[string]string, start string, tr flow.Trace, screens []*screen, known map[string]bool) ([]FlowPlace, error) {
	mod, err := flow.RouteModule(ctx, s.db, start)
	if err != nil || len(mod) < 2 {
		return nil, err
	}
	var out []FlowPlace
	put := func(kind string, p flow.Place) {
		k := snaps[p.Source] + ":" + p.Path
		if snaps[p.Source] == "" || known[k] {
			return
		}
		known[k] = true
		out = append(out, FlowPlace{Kind: kind, Label: p.Label, Source: p.Source, Path: p.Path, Line: p.Line, Via: "module"})
	}
	// the module's helpers and the shared packages' files the chain's files call most
	helpers, shared, err := flow.ModuleHelpers(ctx, s.db, start, tr, moduleHelpers, sharedHelpers)
	if err != nil {
		return nil, err
	}
	for _, p := range append(helpers, shared...) {
		put("logic", p)
	}
	app, own := "", map[int64]bool{}
	for _, sc := range screens {
		own[sc.id] = true
	}
	if len(screens) > 0 {
		app = sourceOf(snaps, screens[0].snap)
	}
	for i, p := range mod {
		put("server", p)
		if i == 0 {
			continue // the registering file
		}
		for _, h := range p.Through {
			put("server", flow.Place{Label: h.Label, Source: p.Source, Path: h.Path, Line: h.Line})
		}
		// the screen sending the module route's requests (one per route file)
		var callers []flow.Step
		for _, route := range p.Routes[:min(len(p.Routes), moduleRoutes)] {
			cs, err := flow.RouteCallers(ctx, s.db, route)
			if err != nil {
				return nil, err
			}
			callers = append(callers, cs...)
		}
		roots, err := s.screenRoots(ctx, snaps, callers)
		if err != nil {
			return nil, err
		}
		if roots, err = s.outermost(ctx, roots); err != nil {
			return nil, err
		}
		sel := s.senderRoots(roots, callers, app, own)
		for _, r := range sel[:min(1, len(sel))] {
			put("screen", flow.Place{Label: fileBase(r.path), Source: callers[r.caller].Source, Path: r.path, Line: r.hook})
		}
	}
	return out, nil
}

// moduleHelpers is how many files of the chain's module its files call are listed.
const moduleHelpers = 2

// sharedHelpers is how many files of the shared packages its files call are listed.
const sharedHelpers = 4

// moduleRoutes is how many routes of one module route file are looked up
// for the screen sending them.
const moduleRoutes = 6

// outermost are the screens of roots no other of them draws (in its
// template, pageHops up at most): the screen holding the others.
func (s searcher) outermost(ctx context.Context, roots []*screen) ([]*screen, error) {
	ids := map[int64]bool{}
	for _, r := range roots {
		ids[r.id] = true
	}
	var out []*screen
	for _, r := range roots {
		under, err := s.drawnUnder(ctx, r.id, ids)
		if err != nil {
			return nil, err
		}
		if !under {
			out = append(out, r)
		}
	}
	return out, nil
}

// drawnUnder reports whether a file is drawn, pageHops template users up
// at most, by one of others.
func (s searcher) drawnUnder(ctx context.Context, fileID int64, others map[int64]bool) (bool, error) {
	seen := map[int64]bool{fileID: true}
	level := []int64{fileID}
	for hop := 0; hop < pageHops && len(level) > 0; hop++ {
		var next []int64
		for _, id := range level {
			rows, err := s.db.QueryContext(ctx, `SELECT from_file FROM edges WHERE to_file = ? AND kind = 'import' AND json_extract(detail_json, '$.form') = 'template'`, id)
			if err != nil {
				return false, err
			}
			for rows.Next() {
				var from int64
				if err := rows.Scan(&from); err != nil {
					rows.Close()
					return false, err
				}
				if others[from] && from != fileID {
					rows.Close()
					return true, nil
				}
				if !seen[from] {
					seen[from] = true
					next = append(next, from)
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return false, err
			}
		}
		level = next
	}
	return false, nil
}
