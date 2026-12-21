package flow

import (
	"context"
	"database/sql"
	"path"
	"slices"
	"strings"
)

// moduleRouteMax is how many other route files a registering file may
// import for them to be listed: a feature's module has a few (claims: its
// review results, a region's claims); past it, it is a domain of several
// features (records: lists, templates, home visits …) or an app's root.
const moduleRouteMax = 4

// RouteModule is the module of a server route (key "<source>:<METHOD>
// <path>"): the file of its repository importing its route file together
// with other route files (registering them under the module's prefix),
// then those other route files when it imports moduleRouteMax at most, each
// with the keys of its routes (Routes) and the file of its module its
// handlers call most (Through: the module's service behind those routes).
// Nil when no such file imports it.
func RouteModule(ctx context.Context, db *sql.DB, key string) ([]Place, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	r := ix.findRoute(key)
	if r == nil || !r.server {
		return nil, nil
	}
	return ix.routeModulePlaces(r), nil
}

// routeModulePlaces is RouteModule of a server route.
func (ix *index) routeModulePlaces(r *route) []Place {
	best, others, routeFiles := ix.routeModule(r)
	if best == 0 {
		return nil
	}
	src := ix.files[r.fileID].sourceID
	place := func(id int64) Place {
		f := ix.files[id]
		return Place{Label: path.Base(f.path), Source: ix.sourceName(f.sourceID), Path: f.path}
	}
	out := []Place{place(best)}
	if len(others) > moduleRouteMax {
		return out
	}
	for _, id := range others {
		p := place(id)
		for _, x := range routeFiles[id] {
			p.Routes = append(p.Routes, ix.sourceName(src)+":"+routeLabel(x))
		}
		if svc, label := ix.moduleCallee(id, routeFiles); svc != 0 {
			p.Through = []Hop{{Path: ix.files[svc].path, Label: label}}
		}
		out = append(out, p)
	}
	return out
}

// moduleCallee is the file of the same module (top two folders) a file's
// functions call most, other than route files, with the function called
// first there ("" ties broken by path); 0 when none.
func (ix *index) moduleCallee(fileID int64, routeFiles map[int64][]*route) (int64, string) {
	own := moduleDir(ix.files[fileID].path)
	count := map[int64]int{}
	first := map[int64]string{}
	for _, sym := range ix.fileSyms[fileID] {
		for _, site := range ix.callSites[sym] {
			t := ix.symbols[site.to]
			if t == nil || t.fileID == fileID || len(routeFiles[t.fileID]) > 0 {
				continue
			}
			f := ix.files[t.fileID]
			if f == nil || f.sourceID != ix.files[fileID].sourceID || own == "" || moduleDir(f.path) != own {
				continue
			}
			count[t.fileID]++
			if _, ok := first[t.fileID]; !ok {
				first[t.fileID] = symLabel(t)
			}
		}
	}
	var best int64
	for id, n := range count {
		if best == 0 || n > count[best] || n == count[best] && ix.files[id].path < ix.files[best].path {
			best = id
		}
	}
	return best, first[best]
}

// ModuleHelpers are the files of the chain's module (the top two folders of
// its main function's file) the chain's files call most and the chain does
// not hold (shared calculations and lookups of the module: the rules its
// steps apply), route files left out, limit at most (sharedLimit for Shared): the ones more of its
// files call first, then the most called; the files of the services behind
// the module's other routes (RouteModule) count as its files. Shared are the
// same of the
// vendored shared packages (a submodule's files: the calculators and
// schemas the module uses from another repository).
func ModuleHelpers(ctx context.Context, db *sql.DB, start string, tr Trace, limit, sharedLimit int) (helpers, shared []Place, err error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	main, onChain := chainMain(tr)
	ms := ix.symbols[main]
	if ms == nil {
		return nil, nil, nil
	}
	own := moduleDir(ix.files[ms.fileID].path)
	src := ix.files[ms.fileID].sourceID
	from := map[int64]bool{}
	for sym := range onChain {
		if s := ix.symbols[sym]; s != nil {
			from[s.fileID] = true
		}
	}
	if r := ix.findRoute(start); r != nil && r.server {
		// the services behind the module's other routes call them too
		if best, others, routeFiles := ix.routeModule(r); best != 0 && len(others) <= moduleRouteMax {
			for _, id := range others {
				if svc, _ := ix.moduleCallee(id, routeFiles); svc != 0 {
					from[svc] = true
				}
			}
		}
	}
	helpers = ix.chainCallees(from, limit, func(f *file) bool {
		return f.sourceID == src && own != "" && moduleDir(f.path) == own
	})
	shared = ix.chainCallees(from, sharedLimit, func(f *file) bool { return strings.Contains(f.path, "submodules/") })
	return helpers, shared, nil
}

// chainCallees are the files keep accepts the files of chainFiles call,
// not those nor route files, ranked as ModuleHelpers says, limit at most.
func (ix *index) chainCallees(chainFiles map[int64]bool, limit int, keep func(*file) bool) []Place {
	routeFiles := map[int64]bool{}
	for _, r := range ix.routes {
		routeFiles[r.fileID] = true
	}
	count := map[int64]int{}
	callers := map[int64]map[int64]bool{} // callee file → chain files calling it
	for _, cf := range sortedIDs(chainFiles) {
		for _, sym := range ix.fileSyms[cf] {
			for _, site := range ix.callSites[sym] {
				t := ix.symbols[site.to]
				if t == nil || chainFiles[t.fileID] || routeFiles[t.fileID] {
					continue
				}
				if f := ix.files[t.fileID]; f != nil && keep(f) {
					count[t.fileID]++
					if callers[t.fileID] == nil {
						callers[t.fileID] = map[int64]bool{}
					}
					callers[t.fileID][cf] = true
				}
			}
		}
	}
	ids := make([]int64, 0, len(count))
	for id := range count {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b int64) int {
		if len(callers[a]) != len(callers[b]) {
			return len(callers[b]) - len(callers[a])
		}
		if count[a] != count[b] {
			return count[b] - count[a]
		}
		return strings.Compare(ix.files[a].path, ix.files[b].path)
	})
	var out []Place
	for _, id := range ids[:min(len(ids), limit)] {
		f := ix.files[id]
		out = append(out, Place{Label: path.Base(f.path), Source: ix.sourceName(f.sourceID), Path: f.path})
	}
	return out
}

// routeModule is the file registering a server route's file with other
// route files of its repository (the one with the fewest), those others,
// and every route file's routes; 0 when none.
func (ix *index) routeModule(r *route) (best int64, others []int64, routeFiles map[int64][]*route) {
	routeFiles = map[int64][]*route{}
	for _, id := range sortedIDs(ix.routes) {
		if x := ix.routes[id]; x.server {
			routeFiles[x.fileID] = append(routeFiles[x.fileID], x)
		}
	}
	src := ix.files[r.fileID].sourceID
	for _, from := range sortedIDs(ix.files) {
		imps := ix.fileImports[from]
		if from == r.fileID || ix.files[from].sourceID != src || !slices.Contains(imps, r.fileID) {
			continue
		}
		var rs []int64
		for _, to := range imps {
			if to != r.fileID && len(routeFiles[to]) > 0 {
				rs = append(rs, to)
			}
		}
		if len(rs) > 0 && (best == 0 || len(rs) < len(others)) {
			best, others = from, rs // the closest module: the fewest routes
		}
	}
	return best, others, routeFiles
}
