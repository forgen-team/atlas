package extract

import (
	"fmt"
	"testing"
)

// TestPlanHTTPLinksLearnedMount: a router file mounted under an unknown
// prefix (/record) is reached by its literal routes (/record/:param/save →
// /:rid/save). Its all-parameter route (DELETE /:rid) shares no literal with
// the call and is reached only through the mount its sibling routes showed;
// another file's DELETE /:id, mounted elsewhere, is not.
func TestPlanHTTPLinksLearnedMount(t *testing.T) {
	routes := []wsRoute{
		{id: 1, file: 10, source: "B", sourceName: "backend", method: "POST", path: "/:rid/save", prefixUnknown: true},
		{id: 2, file: 10, source: "B", sourceName: "backend", method: "DELETE", path: "/:rid", prefixUnknown: true},
		{id: 3, file: 20, source: "B", sourceName: "backend", method: "PATCH", path: "/:id/done", prefixUnknown: true},
		{id: 4, file: 20, source: "B", sourceName: "backend", method: "DELETE", path: "/:id", prefixUnknown: true},
		{id: 5, file: 30, source: "C", sourceName: "other", method: "GET", path: "/ping"},
	}
	for i := range routes {
		routes[i].segs = urlSegments(routes[i].path)
	}
	calls := []wsCall{
		{id: 1, source: "F", method: "POST", url: "/record/:param/save"},
		{id: 2, source: "F", method: "PATCH", url: "/memo/:param/done"},
		{id: 3, source: "F", method: "DELETE", url: "/record/:param"},
		{id: 4, source: "F", method: "DELETE", url: "/memo/:param"},
		{id: 5, source: "F", method: "DELETE", url: "/other/:param"},
		{id: 6, source: "B", method: "DELETE", url: "/record/:param"},
		{id: 7, source: "C", method: "DELETE", url: "/record/:param"},
	}
	matches, gateway, _ := planHTTPLinks(routes, calls, serviceTokens(routes))
	want := map[int64]string{1: "[1] true", 2: "[3] true", 3: "[2] true", 4: "[4] true", 5: "[] false", 6: "[] false", 7: "[] false"}
	for i, c := range calls {
		var ids []int64
		for _, ri := range matches[i] {
			ids = append(ids, routes[ri].id)
		}
		if got := fmt.Sprint(ids, gateway[i]); got != want[c.id] {
			t.Errorf("call %d %s: %s, want %s", c.id, c.url, got, want[c.id])
		}
	}
}
