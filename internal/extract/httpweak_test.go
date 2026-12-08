package extract

import (
	"fmt"
	"slices"
	"testing"
)

// TestPlanHTTPLinksUnrelatedRepos pins R4-U3: in a workspace of unrelated
// repositories, common paths must not link them. Shapes from the measured
// workspace: vue3-antdv-admin (front end, no routes) really calls nest-admin
// (global prefix unknown) under /api; umami serves /api/auth/login too; trpc's
// fastify adapter serves /:param/:path; outline calls https://slack.com/api/….
func TestPlanHTTPLinksUnrelatedRepos(t *testing.T) {
	routes := []wsRoute{
		{id: 1, source: "N", sourceName: "nest-admin", method: "POST", path: "/auth/login", prefixUnknown: true},
		{id: 2, source: "N", sourceName: "nest-admin", method: "GET", path: "/users", prefixUnknown: true},
		{id: 3, source: "N", sourceName: "nest-admin", method: "GET", path: "/menus", prefixUnknown: true},
		{id: 4, source: "N", sourceName: "nest-admin", method: "GET", path: "/roles", prefixUnknown: true},
		{id: 5, source: "U", sourceName: "umami", method: "POST", path: "/api/auth/login"},
		{id: 6, source: "U", sourceName: "umami", method: "POST", path: "/api/batch"},
		{id: 7, source: "T", sourceName: "trpc", method: "GET", path: "/:param/:path"},
		{id: 8, source: "O", sourceName: "outline", method: "POST", path: "/auth.info"},
	}
	for i := range routes {
		routes[i].segs = urlSegments(routes[i].path)
	}
	calls := []wsCall{
		{id: 1, source: "F", method: "POST", url: "/api/auth/login", path: "src/api/backend/api/auth.ts"},
		{id: 2, source: "F", method: "GET", url: "/api/users", path: "src/api/backend/system/user.ts"},
		{id: 3, source: "F", method: "GET", url: "/api/menus", path: "src/api/backend/system/menu.ts"},
		{id: 4, source: "F", method: "GET", url: "/api/roles", path: "src/api/backend/system/role.ts"},
		{id: 5, source: "F", method: "GET", url: "/images/rocket.jpeg", path: "src/App.tsx"},
		{id: 6, source: "O", method: "POST", url: "https://slack.com/api/:param", path: "plugins/slack/server/slack.ts"},
		{id: 7, source: "U", method: "POST", url: "https://api.umami.is/v1/telemetry", path: "scripts/telemetry.js"},
		{id: 8, source: "E", method: "GET", url: "woff2.wasm", path: "packages/subset/woff2-bindings.ts"},
	}
	matches, gateway, _ := planHTTPLinks(routes, calls, serviceTokens(routes))
	got := map[int64]string{}
	for i, c := range calls {
		var ids []int64
		for _, ri := range matches[i] {
			ids = append(ids, routes[ri].id)
		}
		got[c.id] = fmt.Sprint(ids, gateway[i])
	}
	want := map[int64]string{
		1: "[1] true", // the real back end behind its unknown /api prefix, not umami's same path
		2: "[2] true",
		3: "[3] true",
		4: "[4] true",
		5: "[] false", // trpc's all-parameter route shares no literal segment
		6: "[] false", // an outside host is not umami
		7: "[] false", // umami's own telemetry host is not one of its routes either
		8: "[] false",
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("call %d: %s, want %s", id, got[id], w)
		}
	}
}

// A front end that reaches two back ends by name keeps both; only path-only
// minor targets are dropped.
func TestDropMinorTargetsKeepsNamed(t *testing.T) {
	routes := []wsRoute{
		{id: 1, source: "A", sourceName: "acme-auth-backend", method: "POST", path: "/login"},
		{id: 2, source: "C", sourceName: "acme-crm-backend", method: "GET", path: "/customers"},
		{id: 3, source: "C", sourceName: "acme-crm-backend", method: "GET", path: "/orders"},
		{id: 4, source: "C", sourceName: "acme-crm-backend", method: "GET", path: "/invoices"},
	}
	for i := range routes {
		routes[i].segs = urlSegments(routes[i].path)
	}
	calls := []wsCall{
		{id: 1, source: "F", client: "base:VITE_AUTH_URL", method: "POST", url: "/login", path: "src/api/session.ts"},
		{id: 2, source: "F", client: "base:VITE_API", method: "GET", url: "/customers", path: "src/api/a.ts"},
		{id: 3, source: "F", client: "base:VITE_API", method: "GET", url: "/orders", path: "src/api/b.ts"},
		{id: 4, source: "F", client: "base:VITE_API", method: "GET", url: "/invoices", path: "src/api/c.ts"},
	}
	matches, _, _ := planHTTPLinks(routes, calls, serviceTokens(routes))
	for i := range calls {
		if len(matches[i]) != 1 || routes[matches[i][0]].id != int64(i+1) {
			t.Errorf("call %d: %v", calls[i].id, matches[i])
		}
	}
}

// A second back end reached on the path alone over several routes stays,
// even with far less than half of the main back end's routes (a front end
// with its auth service beside the main API); a target reached over one or
// two routes is still dropped.
func TestDropMinorTargetsKeepsASecondBackEnd(t *testing.T) {
	var routes []wsRoute
	var calls []wsCall
	add := func(src, name, path string, call bool) {
		routes = append(routes, wsRoute{id: int64(len(routes) + 1), source: src, sourceName: name, method: "GET", path: path, segs: urlSegments(path)})
		if call {
			calls = append(calls, wsCall{id: int64(len(calls) + 1), source: "F", method: "GET", url: path, path: "src/remote/x.ts"})
		}
	}
	for i := range 10 {
		add("M", "core-server", fmt.Sprintf("/orders/o%d", i), true)
	}
	for _, p := range []string{"/accounts/applications", "/accounts/agreements", "/sessions/devices"} {
		add("A", "auth-svc", p, true)
	}
	add("S", "zeta-site", "/api/auth/login", true)
	add("S", "zeta-site", "/api/auth/logout", true)
	// three routes of another app that only match through its parameters (/posts/drafts on /posts/:postId)
	add("R", "post-board", "/posts/:postId", false)
	add("R", "post-board", "/posts/:postId/:commentId", false)
	for _, mu := range [][2]string{{"GET", "/posts/drafts"}, {"GET", "/posts/templates/:param"}, {"DELETE", "/posts/templates/:param"}} {
		calls = append(calls, wsCall{id: int64(len(calls) + 1), source: "F", method: mu[0], url: mu[1], path: "src/remote/m.ts"})
	}
	routes = append(routes, wsRoute{id: int64(len(routes) + 1), source: "R", sourceName: "post-board", method: "DELETE", path: "/posts/:postId/:commentId", segs: urlSegments("/posts/:postId/:commentId")})
	matches, _, _ := planHTTPLinks(routes, calls, serviceTokens(routes))
	reached := map[string]int{}
	for i := range calls {
		for _, ri := range matches[i] {
			reached[routes[ri].sourceName]++
		}
	}
	if reached["core-server"] != 10 || reached["auth-svc"] != 3 || reached["zeta-site"] != 0 || reached["post-board"] != 0 {
		t.Errorf("reached %v, want core-server 10, auth-svc 3, zeta-site 0, post-board 0", reached)
	}
}

func TestExternalHostAndCrossLiteral(t *testing.T) {
	for u, want := range map[string]bool{
		"https://slack.com/api/:param":   true,
		"https://fonts.googleapis.com/x": true,
		"http://localhost:3000/api/x":    false,
		"http://127.0.0.1/api/x":         false,
		"/api/x":                         false,
		"https://:param/api/x":           false,
	} {
		if externalHost(u) != want {
			t.Errorf("externalHost(%q) = %v", u, !want)
		}
	}
	for _, tc := range []struct {
		call, route string
		want        bool
	}{
		{"/api/todos", "/:param/:path", false},
		{"/woff2.wasm", "/:id", false},
		{"/api/users", "/users", true},
		{"/api/auth/register", "/api/auth/:nextauth*", true},
	} {
		if got := crossLiteral(urlSegments(tc.call), urlSegments(tc.route)); got != tc.want {
			t.Errorf("crossLiteral(%s, %s) = %v", tc.call, tc.route, got)
		}
	}
	if !slices.Equal(urlSegments("/:param.callback"), []string{":"}) {
		t.Fatal("a :param segment is a parameter")
	}
}
