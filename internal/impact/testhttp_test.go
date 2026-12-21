package impact

import (
	"database/sql"
	"fmt"
	"testing"
)

const (
	fileRouteSpec = 19 // BE test/integration/pay/pay.spec.ts — app.inject({ method: 'POST', url: '/v1/payments/:id' })
	fileOtherSpec = 20 // BE test/integration/other.spec.ts — a test request to another route
)

// withRouteTest adds to the fixture the route payRoute declares, a server
// test that sends it a request (http_calls.test = 1, test_http_links) and a
// test whose request matched no route of the seed. No edge is written: the
// extractor keeps a test's requests out of the app's http edges.
func withRouteTest(t *testing.T) *sql.DB {
	t.Helper()
	db := fixture(t, "")
	for _, f := range []struct {
		id   int64
		path string
	}{{fileRouteSpec, "test/integration/pay/pay.spec.ts"}, {fileOtherSpec, "test/integration/other.spec.ts"}} {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAP_SRC_BE', ?, 'ts', 30, ?)`, f.id, f.path, fmt.Sprint("h", f.id))
	}
	run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol, framework) VALUES (1, ?, 'POST', '/v1/payments/:id', ?, 'fastify')`, fileRoutes, symRoute)
	run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol, framework) VALUES (2, ?, 'GET', '/v1/reports', ?, 'fastify')`, fileRead, symRead)
	run(t, db, `INSERT INTO http_calls (id, file_id, method, url_pattern, line, test) VALUES (1, ?, 'POST', '/api/v1/payments/:param', 12, 1)`, fileRouteSpec)
	run(t, db, `INSERT INTO http_calls (id, file_id, method, url_pattern, line, test) VALUES (2, ?, 'GET', '/v1/reports', 8, 1)`, fileOtherSpec)
	run(t, db, `INSERT INTO test_http_links (call_id, route_id, detail_json) VALUES (1, 1, '{"method":"POST","url":"/api/v1/payments/:param","pattern":"/v1/payments/:id","prefix":"/api"}')`)
	run(t, db, `INSERT INTO test_http_links (call_id, route_id, detail_json) VALUES (2, 2, '{"method":"GET","url":"/v1/reports","pattern":"/v1/reports"}')`)
	return db
}

// A route no test imports is tested when a server test sends it a request:
// the test is listed first, reached over http from the seed, and the seed is
// not untested. A test of another route is not listed.
func TestTestsReachRouteOverHTTP(t *testing.T) {
	db := withRouteTest(t)
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/routes.ts#payRoute"}, Depth: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Tests.Files) != 1 || g.Tests.Files[0].ID != fid(fileRouteSpec) {
		t.Fatalf("tests = %+v", g.Tests.Files)
	}
	n := g.Tests.Files[0]
	if n.Via == nil || n.Via.Kind != "http" || n.Via.From != sid(symRoute) || n.Via.Line != 12 || n.Via.Detail != "POST /api/v1/payments/:param → /v1/payments/:id" || n.Depth != 1 {
		t.Errorf("via = %+v depth %d", n.Via, n.Depth)
	}
	if len(g.Tests.Untested) != 0 {
		t.Errorf("untested = %v", g.Tests.Untested)
	}
	if _, ok := byID(g)[fid(fileRouteSpec)]; ok {
		t.Error("a test's request is not an edge of the app's graph")
	}
}

// A changed function the route calls is reached by the route's test too —
// after the spec that imports the function (nearer) — and the test file of
// a route the walk does not reach (other.spec.ts) stays out.
func TestTestsReachCalleeThroughRouteTest(t *testing.T) {
	db := withRouteTest(t)
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}, Depth: 3})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, n := range g.Tests.Files {
		ids = append(ids, n.ID)
	}
	// the spec file and its suite symbol share src/pay/: the route test's directory comes before the second of them
	if fmt.Sprint(ids) != fmt.Sprint([]string{fid(fileSpec), fid(fileRouteSpec), sid(symSpec)}) {
		t.Errorf("tests = %v", ids)
	}
}

// tests orders a reader's first look: a test calling a seed's route over
// HTTP, then imports, then DB strings; within a class one file per
// directory before a second of any directory.
func TestTestsOrder(t *testing.T) {
	seed := Node{ID: "seed", Path: "src/desk/routes/v2/receipts.ts"}
	svc := Node{ID: "svc", Path: "src/desk/services/v2/receipts.ts", Depth: 1, Via: &Via{From: "seed", Kind: "import"}}
	tbl := Node{ID: "tbl", Path: "src/lib/schema/tenants.ts", Depth: 1, Via: &Via{From: "seed", Kind: "db_shared"}}
	nodes := []Node{svc, tbl,
		{ID: "bi1", FileID: 11, Source: "be", Path: "test/integration/bi/a.spec.ts", Test: true, Depth: 2, Via: &Via{From: "tbl", Kind: "import"}},
		{ID: "bi2", FileID: 12, Source: "be", Path: "test/integration/bi/b.spec.ts", Test: true, Depth: 2, Via: &Via{From: "tbl", Kind: "import"}},
		{ID: "imp", FileID: 13, Source: "be", Path: "test/unit/receipts.spec.ts", Test: true, Depth: 2, Via: &Via{From: "svc", Kind: "import"}},
	}
	viaHTTP := []Node{
		{ID: "r1", FileID: 21, Source: "be", Path: "test/integration/receipts/create.spec.ts", Test: true, Depth: 1, Via: &Via{From: "seed", Kind: "http"}},
		{ID: "r2", FileID: 22, Source: "be", Path: "test/integration/receipts/delete.spec.ts", Test: true, Depth: 1, Via: &Via{From: "seed", Kind: "http"}},
		{ID: "p1", FileID: 23, Source: "be", Path: "test/integration/prepaid/use.spec.ts", Test: true, Depth: 1, Via: &Via{From: "seed", Kind: "http"}},
		{ID: "h2", FileID: 24, Source: "be", Path: "test/integration/x/route.spec.ts", Test: true, Depth: 2, Via: &Via{From: "svc", Kind: "http"}},
	}
	got := tests([]Node{seed}, nodes, viaHTTP)
	var ids []string
	for _, n := range got.Files {
		ids = append(ids, n.ID)
	}
	want := []string{"p1", "r1", "r2", "h2", "imp", "bi1", "bi2"}
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Errorf("order = %v, want %v", ids, want)
	}
	if len(got.Untested) != 0 {
		t.Errorf("untested = %v", got.Untested)
	}
	if got := tests([]Node{seed}, nodes[:2], nil); len(got.Untested) != 1 {
		t.Errorf("no test: untested = %v", got.Untested)
	}
}
