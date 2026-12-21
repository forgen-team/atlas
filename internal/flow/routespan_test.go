package flow

import (
	"strings"
	"testing"
)

// A route the file's path makes (Next.js app/api/x/route.ts exporting POST)
// has no registration literal: its span is its handler function's.
func TestRouteSpanFileRoute(t *testing.T) {
	db := fixture(t)
	text := "import { save } from './save'\n\nexport async function POST(request: Request) {\n  return save(request)\n}\n"
	run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (61, 'SNAP_SRC_BE', 'src/app/api/send/route.ts', 'ts', 5, 'h61')`)
	run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES ('h61', ?)`, text)
	run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (611, 61, 'function', 'POST', 'src/app/api/send/route.ts#POST', 3, 5, 1, 'x')`)
	run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol, framework) VALUES (61, 61, 'POST', '/api/send', 611, 'nextjs')`)
	sp, ok, err := RouteSpan(ctx, db, "shop-backend:POST /api/send")
	if err != nil || !ok {
		t.Fatalf("span %v %v", ok, err)
	}
	if sp.Path != "src/app/api/send/route.ts" || sp.Start != 3 || sp.End != 5 {
		t.Fatalf("span %+v", sp)
	}
}

// The APIs a client file sends requests to are seeds of what the question
// describes from that side, each at its route's handler.
func TestCalledSeeds(t *testing.T) {
	db := fixture(t)
	seeds, err := CalledSeeds(ctx, db, []string{"shop-frontend:src/api/pay.ts", "shop-frontend:src/pages/Page.vue"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range seeds {
		got = append(got, s.Label+" "+s.Target)
	}
	want := []string{"GET /v1/pay/:id shop-backend:src/pay/routes.ts#payRoutes", "POST /v1/pay shop-backend:src/pay/routes.ts#payRoutes"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("seeds %v, want %v", got, want)
	}
}

// Two routes of one label (a public twin of an internal API, declared first):
// the one the apps call is traced.
func TestFindRouteCalledTwin(t *testing.T) {
	db := fixture(t)
	run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol, framework) VALUES (0, ?, 'POST', '/v1/pay', NULL, 'fastify')`, fService)
	tr, err := TraceFeature(ctx, db, "", "shop-backend:POST /v1/pay", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Callers) == 0 || len(tr.Steps) == 0 || tr.Steps[0].Ref != "r2" {
		t.Fatalf("traced %+v", tr.Steps[:min(1, len(tr.Steps))])
	}
}

// A function named for an act and a thing (createPay: create, pay) gives the
// API it sends to; a function of the thing doing another act does not.
func TestActNamedSeeds(t *testing.T) {
	db := fixture(t)
	seeds, err := ActNamedSeeds(ctx, db, []string{"create", "add"}, []string{"pay"})
	if err != nil {
		t.Fatal(err)
	}
	if len(seeds) != 1 || seeds[0].Label != "POST /v1/pay" {
		t.Fatalf("seeds %+v", seeds)
	}
	if seeds, _ := ActNamedSeeds(ctx, db, []string{"delete"}, []string{"pay"}); len(seeds) != 0 {
		t.Fatalf("no delete function: %+v", seeds)
	}
}

// Twins the apps call alike (one call linked to both): the public copy kept
// in a deeper folder loses to the route of the app's own API.
func TestFindRouteTwinShallow(t *testing.T) {
	db := fixture(t)
	run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (90, ?, 'src/public-api/v1/pay/routes.ts', 'ts', 10, 'h90')`, "SNAP_"+srcBE)
	run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol, framework) VALUES (0, 90, 'POST', '/v1/pay', NULL, 'fastify')`)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, NULL, 90, 'http', 'static', 10, '{"method":"POST","url":"/v1/pay","route":0}')`, sCreate, fAPI)
	tr, err := TraceFeature(ctx, db, "", "shop-backend:POST /v1/pay", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Steps) == 0 || tr.Steps[0].Ref != "r2" {
		t.Fatalf("traced %+v", tr.Steps[:min(1, len(tr.Steps))])
	}
}
