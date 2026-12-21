package flow

import (
	"fmt"
	"strings"
	"testing"
)

// moduleIndex is an index of one repository: a module "src/bill" whose
// registrar (index.ts) imports its three route files, an app root
// (app.ts) importing the registrar and other modules' route files, the
// module's services and helpers and a shared package file.
func moduleIndex() *index {
	ix := &index{
		files: map[int64]*file{}, symbols: map[int64]*symbol{}, fileSyms: map[int64][]int64{},
		fileImports: map[int64][]int64{}, callSites: map[int64][]callSite{}, routes: map[int64]*route{},
		menus: map[string]menuLabel{}, srcByID: map[string]*source{},
	}
	addFile := func(id int64, src, p string) {
		ix.files[id] = &file{id: id, path: p, sourceID: src}
		sym := id * 10
		ix.symbols[sym] = &symbol{id: sym, fileID: id, name: "fn" + fmt.Sprint(id), kind: "function", path: p + "#fn"}
		ix.fileSyms[id] = []int64{sym}
	}
	addRoute := func(id, fileID int64, method, p string, server bool, handler int64) {
		ix.routes[id] = &route{id: id, fileID: fileID, method: method, path: p, server: server, handler: handler}
	}
	call := func(from, to int64, n int) {
		for range n {
			ix.callSites[from*10] = append(ix.callSites[from*10], callSite{to: to * 10})
		}
	}
	addFile(1, "be", "src/bill/index.ts")
	addFile(2, "be", "src/bill/routes/claim.ts")
	addFile(3, "be", "src/bill/routes/exam.ts")
	addFile(4, "be", "src/bill/routes/jeju.ts")
	addFile(5, "be", "src/app.ts")
	addFile(6, "be", "src/desk/routes/a.ts")
	addFile(7, "be", "src/bill/services/claim.ts")
	addFile(8, "be", "src/bill/services/exam.ts")
	addFile(9, "be", "src/bill/utils/target.ts")
	addFile(10, "be", "src/bill/utils/codes.ts")
	addFile(11, "be", "src/submodules/shared/price.ts")
	addFile(12, "be", "src/desk/utils.ts")
	addFile(13, "be", "src/desk/routes/b.ts")
	addFile(14, "be", "src/desk/routes/c.ts")
	addRoute(1, 2, "POST", "/bill/claim", true, 20)
	addRoute(2, 3, "GET", "/bill/exam", true, 30)
	addRoute(3, 3, "POST", "/bill/exam", true, 30)
	addRoute(4, 4, "GET", "/bill/jeju", true, 40)
	addRoute(5, 6, "GET", "/desk/a", true, 60)
	addRoute(6, 13, "GET", "/desk/b", true, 130)
	addRoute(7, 14, "GET", "/desk/c", true, 140)
	ix.fileImports[1] = []int64{2, 3, 4}
	ix.fileImports[5] = []int64{1, 2, 6, 13, 14} // the root: imports more route files
	call(2, 7, 2)                                // claim route → claim service
	call(3, 8, 3)                                // exam route → exam service
	call(3, 9, 1)                                // and a helper, less
	call(4, 6, 5)                                // jeju calls another module's route file: not its service
	call(4, 12, 5)                               // and another module's file: not its service either
	call(3, 2, 5)                                // exam calls its module's other route file: not a service
	call(7, 9, 6)                                // claim service → target helper, most calls
	call(7, 10, 1)                               // → codes
	call(8, 10, 4)                               // exam service → codes (another caller)
	call(7, 11, 1)                               // → shared price
	call(7, 12, 1)                               // → another module's file
	call(7, 3, 1)                                // → a route file: never a helper
	return ix
}

func TestRouteModule(t *testing.T) {
	ix := moduleIndex()
	best, others, routeFiles := ix.routeModule(ix.routes[1])
	// the registrar importing the fewest other route files, not the root
	if best != 1 || fmt.Sprint(others) != "[3 4]" {
		t.Fatalf("module %d %v", best, others)
	}
	if len(routeFiles[3]) != 2 || len(routeFiles[21]) != 0 {
		t.Fatalf("route files %v", routeFiles)
	}
	// the module's service behind a route file: the module file it calls
	// most, the function called first; none outside the module
	if svc, label := ix.moduleCallee(3, routeFiles); svc != 8 || label != symLabel(ix.symbols[80]) {
		t.Fatalf("callee %d %q", svc, label)
	}
	if svc, _ := ix.moduleCallee(4, routeFiles); svc != 0 {
		t.Fatalf("other module's route file as service: %d", svc)
	}
	// a route no file registers with others: no module
	if best, _, _ := ix.routeModule(ix.routes[5]); best != 5 {
		// the root imports a.ts together with other route files
		t.Fatalf("root %d", best)
	}
	delete(ix.fileImports, 5)
	if best, _, _ := ix.routeModule(ix.routes[5]); best != 0 {
		t.Fatalf("lone route file %d", best)
	}
}

func TestChainCallees(t *testing.T) {
	ix := moduleIndex()
	inModule := func(f *file) bool { return moduleDir(f.path) == "src/bill" }
	label := func(ps []Place) string {
		var out []string
		for _, p := range ps {
			out = append(out, p.Path)
		}
		return strings.Join(out, ",")
	}
	// the claim service alone: its module's helpers, the most called
	// first, route files and other modules left out
	if got := label(ix.chainCallees(map[int64]bool{7: true}, 5, inModule)); got != "src/bill/utils/target.ts,src/bill/utils/codes.ts" {
		t.Fatalf("one caller %q", got)
	}
	// with the module's other service: the file more of them call first
	if got := label(ix.chainCallees(map[int64]bool{7: true, 8: true}, 1, inModule)); got != "src/bill/utils/codes.ts" {
		t.Fatalf("two callers %q", got)
	}
	shared := func(f *file) bool { return strings.Contains(f.path, "submodules/") }
	if got := label(ix.chainCallees(map[int64]bool{7: true}, 3, shared)); got != "src/submodules/shared/price.ts" {
		t.Fatalf("shared %q", got)
	}
}

func TestRouteModulePlaces(t *testing.T) {
	ix := moduleIndex()
	paths := func(ps []Place) string {
		var out []string
		for _, p := range ps {
			s := p.Path
			for _, h := range p.Through {
				s += ">" + h.Path
			}
			out = append(out, s+fmt.Sprint(len(p.Routes)))
		}
		return strings.Join(out, ",")
	}
	// the registrar, then the module's other route files with their routes
	// and the service behind them
	if got := paths(ix.routeModulePlaces(ix.routes[1])); got != "src/bill/index.ts0,src/bill/routes/exam.ts>src/bill/services/exam.ts2,src/bill/routes/jeju.ts1" {
		t.Fatalf("module %q", got)
	}
	// past moduleRouteMax other route files: an app's root, the registrar only
	for i := range int64(moduleRouteMax) {
		id := 100 + i
		ix.files[id] = &file{id: id, path: fmt.Sprintf("src/bill/routes/x%d.ts", i), sourceID: "be"}
		ix.routes[id] = &route{id: id, fileID: id, method: "GET", path: fmt.Sprintf("/bill/x%d", i), server: true}
		ix.fileImports[1] = append(ix.fileImports[1], id)
		ix.fileImports[5] = append(ix.fileImports[5], id) // the root imports them too
	}
	if got := paths(ix.routeModulePlaces(ix.routes[1])); got != "src/bill/index.ts0" {
		t.Fatalf("big module %q", got)
	}
}
