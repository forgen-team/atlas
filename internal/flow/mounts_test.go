package flow

import "testing"

// TestMountOf: the prefix a caller's URL adds before a server route mounted
// under a router; none when the URL is the route itself, does not end with
// it, or the prefix is a variable (a base URL or an id).
func TestMountOf(t *testing.T) {
	for _, c := range []struct{ url, path, want string }{
		{"/chunggu/before/aggregate", "/before/aggregate", "/chunggu"},
		{"/chunggu/before/:param", "/before/:id", "/chunggu"},
		{"/chunggu/sam/${id}", "/sam/:id", "/chunggu"},
		{"/api/v1/shop/orders?page=1", "/orders", "/api/v1/shop"},
		{"/before/aggregate", "/before/aggregate", ""},
		{"/chunggu/before/generate", "/before/aggregate", ""},
		{"/:base/orders", "/orders", ""},
		{"${API}/orders", "/orders", ""},
		{"/chunggu", "/", ""},
	} {
		if got := mountOf(c.url, c.path); got != c.want {
			t.Errorf("mountOf(%q, %q) = %q, want %q", c.url, c.path, got, c.want)
		}
	}
}

// TestRouteMounts: a route mounted under a router is named by the path its
// callers use — RouteMounts gives the prefix and the route seeds match the
// mount's word — while its key and label stay the handler's path.
func TestRouteMounts(t *testing.T) {
	db := fixture(t)
	const rClaims = 9
	run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol, framework) VALUES (?, ?, 'POST', '/claims', ?, 'fastify')`, rClaims, fRoutes, sPayRoutes)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, 'http', 'static', 12, ?)`,
		sCreate, fAPI, sPayRoutes, fRoutes, `{"method":"POST","url":"/chunggu/claims","route":9}`)
	mounts, err := RouteMounts(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if got := mounts["shop-backend:POST /claims"]; got != "/chunggu" {
		t.Errorf("mount = %q, want /chunggu (all: %v)", got, mounts)
	}
	if got, ok := mounts["shop-backend:GET /v1/pay/:id"]; ok {
		t.Errorf("a route called by its own path has no mount, got %q", got)
	}
	seeds, err := RouteSeeds(ctx, db, []SeedTerm{{Key: "청구", Terms: []string{"chunggu"}, Weight: 1}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(seeds) != 1 || seeds[0].Label != "POST /claims" {
		t.Errorf("seeds = %+v, want POST /claims by its mount", seeds)
	}
}

// TestCommonRouteWords: a concept is common when its word is a whole word of
// at least commonRouteShare of the server route paths — "pay" in 2 of 23
// paths is, "claim" in 1 is not, and "pa" (a piece of "pay") is no word.
func TestCommonRouteWords(t *testing.T) {
	db := fixture(t)
	for i := range 20 {
		path := "/other" + string(rune('a'+i))
		if i == 0 {
			path = "/claims"
		}
		run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol, framework) VALUES (?, ?, 'GET', ?, ?, 'fastify')`, 100+i, fRoutes, path, sPayRoutes)
	}
	got, err := CommonRouteWords(ctx, db, []SeedTerm{
		{Key: "결제", Terms: []string{"pay", "결제"}},
		{Key: "청구", Terms: []string{"claim", "청구"}},
		{Key: "조각", Terms: []string{"pa"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got["결제"] || got["청구"] || got["조각"] {
		t.Fatalf("common = %v, want only 결제", got)
	}
}
