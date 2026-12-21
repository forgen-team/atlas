package flow

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

func TestMainStep(t *testing.T) {
	table := func(parent, ref, op string) Step {
		return Step{ID: parent + ref + op, Kind: "table", Parent: parent, Ref: ref, Op: op}
	}
	// a handler first calls a helper preparing the request (reads, one
	// write), then the service making the feature's rows (two tables)
	tr := Trace{Steps: []Step{
		{ID: "r", Kind: "route"},
		{ID: "h", Kind: "handler", Parent: "r", Level: 1},
		{ID: "a", Kind: "function", Parent: "h", Level: 2},
		table("a", "links", "select"), table("a", "links", "insert"),
		{ID: "b", Kind: "function", Parent: "h", Level: 2},
		table("b", "groups", "insert"), table("b", "targets", "insert"), table("b", "groups", "update"),
		{ID: "c", Kind: "function", Parent: "b", Level: 3},
		table("c", "x", "insert"), table("c", "y", "insert"), table("c", "z", "insert"),
	}}
	if got := MainStep(tr); got != 5 {
		t.Fatalf("main step %d, want the service writing the most tables itself (5)", got)
	}
	// a tie goes to the first called; reads count for nothing
	tie := Trace{Steps: []Step{
		{ID: "h", Kind: "handler"},
		{ID: "a", Kind: "function", Parent: "h"}, table("a", "p", "select"),
		{ID: "b", Kind: "function", Parent: "h"}, table("b", "q", "select"),
	}}
	if got := MainStep(tie); got != 1 {
		t.Fatalf("tie %d, want 1", got)
	}
	// a handler calling nothing has none; with no handler, the first
	// function of level 2 at most
	if got := MainStep(Trace{Steps: []Step{{ID: "h", Kind: "handler"}, {ID: "t", Kind: "table", Parent: "h", Op: "insert"}}}); got != -1 {
		t.Fatalf("no function %d", got)
	}
	if got := MainStep(Trace{Steps: []Step{{ID: "x", Kind: "function", Level: 3}, {ID: "y", Kind: "function", Level: 2}}}); got != 1 {
		t.Fatalf("no handler %d", got)
	}
}

func TestEntryRoutes(t *testing.T) {
	db := fixture(t)
	// payRoutes registers GET /pay/:id calling getPay (line 5) and POST
	// /pay calling createPay (line 9)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, 'call_resolved', 'static', 5, '{}')`, sPayRoutes, fRoutes, sGetPay, fService)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, 'call_resolved', 'static', 9, '{}')`, sPayRoutes, fRoutes, sCreatePay, fService)
	ix, err := load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	keys := func(rs []*route) string {
		var out []string
		for _, r := range rs {
			out = append(out, r.method+" "+r.path)
		}
		return strings.Join(out, ",")
	}
	// the route whose registration calls a function the climb reached
	if got := keys(ix.entryRoutes(ctx, db, sPayRoutes, sCreatePay, map[int64]bool{sCreatePay: true})); got != "POST /v1/pay" {
		t.Fatalf("reached createPay: %q", got)
	}
	if got := keys(ix.entryRoutes(ctx, db, sPayRoutes, sGetPay, map[int64]bool{sGetPay: true})); got != "GET /v1/pay/:id" {
		t.Fatalf("reached getPay: %q", got)
	}
	// none reached: the ones calling into the file of the function below
	if got := keys(ix.entryRoutes(ctx, db, sPayRoutes, sCreatePay, nil)); got != "GET /v1/pay/:id,POST /v1/pay" {
		t.Fatalf("by file: %q", got)
	}
	// a function below in another file: none
	if got := keys(ix.entryRoutes(ctx, db, sPayRoutes, sMe, nil)); got != "" {
		t.Fatalf("other file: %q", got)
	}
}

// typeIndex is an index of a module whose consumer imports a types-only
// file of its module, imported by other declared handlers too.
func typeIndex(handlerPaths ...string) (*index, map[int64]bool) {
	ix := &index{files: map[int64]*file{}, symbols: map[int64]*symbol{}, fileSyms: map[int64][]int64{}, fileImports: map[int64][]int64{}}
	addFile := func(id int64, path string, syms ...*symbol) {
		ix.files[id] = &file{id: id, path: path}
		for _, s := range syms {
			s.fileID = id
			ix.symbols[s.id] = s
			ix.fileSyms[id] = append(ix.fileSyms[id], s.id)
		}
	}
	addFile(1, "src/notify/types.ts", &symbol{id: 11, kind: "interface", name: "Job"}, &symbol{id: 12, kind: "type", name: "Kind"})
	addFile(2, "src/notify/sender.ts", &symbol{id: 21, kind: "const", name: "handler"})
	addFile(3, "src/notify/helpers.ts", &symbol{id: 31, kind: "function", name: "fmt"})
	addFile(4, "src/other/types.ts", &symbol{id: 41, kind: "interface", name: "Other"})
	ix.fileImports[2] = []int64{1, 3, 4}
	handlers := map[int64]bool{2: true}
	for i, p := range handlerPaths {
		id := int64(10 + i)
		addFile(id, p, &symbol{id: id * 10, kind: "function", name: "handler"}, &symbol{id: id*10 + 1, kind: "function", name: "inner"})
		ix.fileImports[id] = []int64{1}
		handlers[id] = true
	}
	return ix, handlers
}

func TestTypeSenders(t *testing.T) {
	// the consumer's own module's types-only files (not a helper with a
	// function, not another module's types)
	ix, handlers := typeIndex("src/notify/finder.ts")
	if got := ix.typeModules(2); fmt.Sprint(got) != "[1]" {
		t.Fatalf("type modules %v", got)
	}
	// a scheduler of the module importing the type: its entries, not the
	// functions it calls itself
	up := map[int64][]int64{101: {100}}
	if got := ix.typeSenders(handlers, 2, []int64{1}, up); fmt.Sprint(got) != "[100]" {
		t.Fatalf("senders %v", got)
	}
	// a handler of another module importing it: a shared model, none
	ix, handlers = typeIndex("src/notify/finder.ts", "src/billing/job.ts")
	if got := ix.typeSenders(handlers, 2, []int64{1}, up); len(got) != 0 {
		t.Fatalf("other module %v", got)
	}
	// more than typeSenderMax handlers importing it: a shared model too
	ix, handlers = typeIndex("src/notify/a.ts", "src/notify/b.ts", "src/notify/c.ts")
	if got := ix.typeSenders(handlers, 2, []int64{1}, map[int64][]int64{}); len(got) != 0 {
		t.Fatalf("shared %v", got)
	}
	if moduleDir("src/notify/x.ts") != "src/notify" || moduleDir("x.ts") != "" {
		t.Fatal("moduleDir")
	}
}

// updatersFixture adds to the queue fixture the functions updating pays
// (status.ts: markPaid, retryPay) and the declared handlers calling them: a
// delivery callback reaching both, the dead-letter handler reaching one.
func updatersFixture(t *testing.T) *sql.DB {
	db := queueFixture(t)
	files := []struct {
		id         int64
		path, lang string
		text       string
	}{
		{66, "src/queue/status.ts", "ts", ""},
		{67, "src/queue/callback.ts", "ts", ""},
		{68, "src/queue/callback.yml", "yaml", "callback:\n  handler: src/queue/callback.handler\n"},
	}
	for _, f := range files {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAP_SRC_BE', ?, ?, 10, ?)`, f.id, f.path, f.lang, fmt.Sprint("h", f.id))
		run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("h", f.id), f.text)
	}
	for _, s := range []struct {
		id, file int64
		name     string
		line     int
	}{{661, 66, "markPaid", 1}, {662, 66, "retryPay", 10}, {671, 67, "handler", 1}} {
		var fp string
		for _, f := range files {
			if f.id == s.file {
				fp = f.path
			}
		}
		run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, 'function', ?, ?, ?, ?, 1, 'x')`, s.id, s.file, s.name, fp+"#"+s.name, s.line, s.line+5)
	}
	edge := func(fromFile, fromSym, toFile, toSym int64, kind, detail string) {
		run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, ?, 'static', 1, ?)`,
			fromSym, fromFile, toSym, toFile, kind, detail)
	}
	edge(66, 661, fSchema, sPays, "db", `{"op":"update","table":"pays"}`)
	edge(66, 662, fSchema, sPays, "db", `{"op":"update","table":"pays"}`)
	edge(67, 671, 66, 661, "call_resolved", `{}`)
	edge(67, 671, 66, 662, "call_resolved", `{}`)
	edge(64, 641, 66, 662, "call_resolved", `{}`)
	return db
}

func TestUpdaters(t *testing.T) {
	db := updatersFixture(t)
	tr, err := TraceFeature(ctx, db, "", "shop-backend:POST /v1/pay", 3)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Updaters(ctx, db, tr, 4, nil)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, p := range got {
		lines = append(lines, p.Label+"@"+p.Path+"("+p.Via+")"+strings.Join(append([]string{""}, hopPaths(p.Through)...), " > "))
	}
	// the handlers updating the rows createPay inserts, the one reaching
	// more updating functions first
	want := []string{
		"handler@src/queue/callback.ts(pays) > src/queue/status.ts",
		"handler@src/queue/dlq.ts(pays) > src/queue/status.ts",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("updaters\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	// limit, and the known files left out
	if got, _ := Updaters(ctx, db, tr, 1, nil); len(got) != 1 || got[0].Path != "src/queue/callback.ts" {
		t.Fatalf("limit %+v", got)
	}
	if got, _ := Updaters(ctx, db, tr, 4, map[string]bool{"shop-backend:src/queue/callback.ts": true}); len(got) != 1 || got[0].Path != "src/queue/dlq.ts" {
		t.Fatalf("known %+v", got)
	}
}

func TestSymbolWrites(t *testing.T) {
	db := updatersFixture(t)
	// the callback's handler writes pays through markPaid
	got, err := SymbolWrites(ctx, db, "shop-backend:src/queue/callback.ts", 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Label != "pays" || got[0].Path != "src/schema.ts" || got[0].Via != "markPaid" {
		t.Fatalf("writes %+v", got)
	}
	// reads are no outcome; an unknown file has none
	if got, _ := SymbolWrites(ctx, db, "shop-backend:src/pay/service.ts", 3, 2); len(got) != 0 {
		t.Fatalf("getPay reads only: %+v", got)
	}
	if got, _ := SymbolWrites(ctx, db, "shop-backend:src/nope.ts", 1, 2); got != nil {
		t.Fatalf("unknown %+v", got)
	}
}
