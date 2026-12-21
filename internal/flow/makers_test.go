package flow

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// makersFixture adds to the pay fixture: a webhook calling createPay on a
// new Service (the edge resolves to the class), a sync writing pays with a
// worker above it, a one-off script writing pays, a rule createPay calls (no
// table below it) and a helper called from everywhere, and a trigger module
// (index.ts → handler.ts → notify.ts, and a shared util).
func makersFixture(t *testing.T) *sql.DB {
	db := fixture(t)
	files := []struct {
		id   int64
		path string
		text string
	}{
		{31, "src/hook/webhook.ts", "export async function onHook(db, x) {\n  return new Service(db).createPay(x)\n}\n"},
		{32, "src/import/sync.ts", ""},
		{33, "src/import/worker.ts", ""},
		{34, "scripts/seed.ts", ""},
		{35, "src/pay/rules.ts", ""},
		{36, "src/lib/plumbing.ts", ""},
		{41, "src/trigger/index.ts", ""},
		{42, "src/trigger/handler.ts", ""},
		{43, "src/trigger/notify.ts", ""},
		{44, "src/lib/util.ts", ""},
	}
	for _, f := range files {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAP_SRC_BE', ?, 'ts', 10, ?)`, f.id, f.path, fmt.Sprint("h", f.id))
		run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("h", f.id), f.text)
	}
	syms := []struct {
		id, file int64
		path     string
	}{
		{301, 31, "onHook"}, {302, 32, "syncPay"}, {303, 33, "work"}, {304, 34, "seed"},
		{305, 35, "payRule"}, {306, 36, "plumb"}, {401, 41, "entry"}, {402, 42, "handle"}, {403, 43, "notify"}, {404, 44, "util"},
	}
	for _, s := range syms {
		var fp string
		for _, f := range files {
			if f.id == s.file {
				fp = f.path
			}
		}
		run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, 'function', ?, ?, 1, 5, 1, 'x')`, s.id, s.file, s.path, fp+"#"+s.path)
	}
	edge := func(fromFile, fromSym, toFile, toSym int64, kind, detail string, line int) {
		run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, ?, 'static', ?, ?)`,
			fromSym, fromFile, toSym, toFile, kind, line, detail)
	}
	edge(31, 301, fService, sService, "call_resolved", `{}`, 2) // new Service(db).createPay(x)
	edge(32, 302, fSchema, sPays, "db", `{"op":"insert","table":"pays"}`, 0)
	edge(33, 303, 32, 302, "call_resolved", `{}`, 1)
	edge(34, 304, fSchema, sPays, "db", `{"op":"insert","table":"pays"}`, 0)
	edge(fService, sCreatePay, 35, 305, "call_resolved", `{}`, 12)
	edge(fService, sCreatePay, 36, 306, "call_resolved", `{}`, 13)
	// plumb is called from everywhere
	for i := range ruleFanIn {
		id := int64(500 + i)
		run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, 44, 'function', ?, ?, 10, 12, 1, 'x')`, id, fmt.Sprint("u", i), fmt.Sprint("src/lib/util.ts#u", i))
		edge(44, id, 36, 306, "call_resolved", `{}`, 11)
	}
	edge(41, 401, 42, 402, "call_resolved", `{}`, 2)
	edge(41, 401, 44, 404, "call_resolved", `{}`, 3)
	edge(42, 402, 43, 403, "call_resolved", `{}`, 2)
	return db
}

func TestMakers(t *testing.T) {
	db := makersFixture(t)
	tr, err := TraceFeature(ctx, db, "", "shop-backend:POST /v1/pay", 3)
	if err != nil {
		t.Fatal(err)
	}
	oneOff := func(p string) bool { return strings.HasPrefix(p, "scripts/") }
	got, err := Makers(ctx, db, tr, 10, oneOff)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, p := range got {
		paths = append(paths, p.Path+"<"+p.Via+strings.Join(append([]string{""}, hopPaths(p.Through)...), " > "))
	}
	// one place per way in: the class-resolved caller (an entry itself),
	// then the worker above the other writer with the writer's file; no script
	want := []string{"src/hook/webhook.ts<Service.createPay", "src/import/worker.ts<pays > src/import/sync.ts"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("makers %v, want %v", paths, want)
	}
	if got, _ := Makers(ctx, db, tr, 1, oneOff); len(got) != 1 {
		t.Fatalf("limit: %v", got)
	}
}

func TestRuleCalls(t *testing.T) {
	db := makersFixture(t)
	tr, err := TraceFeature(ctx, db, "", "shop-backend:POST /v1/pay", 3)
	if err != nil {
		t.Fatal(err)
	}
	got, err := RuleCalls(ctx, db, tr, 4)
	if err != nil {
		t.Fatal(err)
	}
	// payRule (no table below it) joins under createPay; plumb, called from everywhere, does not
	if len(got) != 1 || got[0].Label != "payRule" || got[0].Parent != tr.Steps[2].ID || got[0].Level != 3 || got[0].Impact != "shop-backend:src/pay/rules.ts" {
		t.Fatalf("rule calls %+v", got)
	}
}

func TestFileCallees(t *testing.T) {
	db := makersFixture(t)
	got, err := FileCallees(ctx, db, "shop-backend:src/trigger/index.ts", 2)
	if err != nil {
		t.Fatal(err)
	}
	// its own module only: handler.ts (same folder), not the shared util
	if len(got) != 1 || got[0].Path != "src/trigger/handler.ts" {
		t.Fatalf("callees %+v", got)
	}
	if fileStem("src/services/ingest.service.ts") != "ingest" || fileStem("src/lambdas/ingest.ts") != "ingest" {
		t.Fatal("file stem")
	}
}

func TestMainCalls(t *testing.T) {
	db := makersFixture(t)
	tr, err := TraceFeature(ctx, db, "", "shop-backend:POST /v1/pay", 3)
	if err != nil {
		t.Fatal(err)
	}
	// payRule by name and place; plumb, called from everywhere, not
	got, err := MainCalls(ctx, db, tr, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Label != "payRule" || got[0].Path != "src/pay/rules.ts" || got[0].Via != "Service.createPay" {
		t.Fatalf("main calls %+v", got)
	}
	// the ones already on the chain are not listed again
	rules, err := RuleCalls(ctx, db, tr, 4)
	if err != nil {
		t.Fatal(err)
	}
	tr.Steps = append(tr.Steps, rules...)
	if got, _ := MainCalls(ctx, db, tr, 4); len(got) != 0 {
		t.Fatalf("on the chain: %+v", got)
	}
}

// A handler doing the work itself (no service writing the rows) has its own
// helpers listed: those called on its route's lines, not another route's.
func TestMainCallsHandlerOwn(t *testing.T) {
	db := makersFixture(t)
	for _, f := range []struct {
		id   int64
		path string
	}{{37, "src/lib/token.ts"}, {38, "src/lib/cache.ts"}} {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAP_SRC_BE', ?, 'ts', 10, ?)`, f.id, f.path, fmt.Sprint("h", f.id))
		run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, '')`, fmt.Sprint("h", f.id))
	}
	run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (307, 37, 'function', 'signToken', 'src/lib/token.ts#signToken', 1, 5, 1, 'x')`)
	run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (308, 38, 'function', 'cacheGet', 'src/lib/cache.ts#cacheGet', 1, 5, 1, 'x')`)
	// signToken on the POST route's lines, cacheGet on the GET route's
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, 307, 37, 'call_resolved', 'static', 7, '{}')`, sPayRoutes, fRoutes)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, 308, 38, 'call_resolved', 'static', 4, '{}')`, sPayRoutes, fRoutes)
	tr, err := TraceFeature(ctx, db, "", "shop-backend:POST /v1/pay", 3)
	if err != nil {
		t.Fatal(err)
	}
	got, err := MainCalls(ctx, db, tr, 4)
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, p := range got {
		labels = append(labels, p.Label)
	}
	if !slices.Contains(labels, "signToken") || slices.Contains(labels, "cacheGet") {
		t.Fatalf("main calls %v", labels)
	}
}

// A route whose main function writes no table (GET /v1/pay/:id reads pays)
// acts on rows made elsewhere: the writers of pays are its makers, each
// climbed to its way in (the chain's own files and a script left out).
func TestMakersOfReadRows(t *testing.T) {
	db := makersFixture(t)
	tr, err := TraceFeature(ctx, db, "", "shop-backend:GET /v1/pay/:id", 3)
	if err != nil {
		t.Fatal(err)
	}
	oneOff := func(p string) bool { return strings.HasPrefix(p, "scripts/") }
	got, err := Makers(ctx, db, tr, 10, oneOff)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, p := range got {
		paths = append(paths, p.Path+"#"+p.Label+"<"+p.Via+strings.Join(append([]string{""}, hopPaths(p.Through)...), " > "))
	}
	want := []string{"src/hook/webhook.ts#onHook<pays", "src/import/worker.ts#work<pays > src/import/sync.ts"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("makers %q, want %q", paths, want)
	}
}
