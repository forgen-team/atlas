package impact

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

var ctx = context.Background()

const wsID = "WS1"

// Source ids of the fake monorepo: backend, frontend and the shared
// utilities submodule both import.
const (
	srcBE = "SRC_BE"
	srcFE = "SRC_FE"
	srcUT = "SRC_UT"
)

// Symbol ids of the fixture (node ids are "s<id>").
const (
	symCalc     = 101 // BE src/pay/service.ts#calcDiscount — the usual change
	symRoute    = 102 // BE src/pay/routes.ts#payRoute — route handler, calls calcDiscount
	symWrite    = 103 // BE src/pay/repo.ts#writePayment — writes table payments
	symRead     = 104 // BE src/report/read.ts#readPayments — reads table payments
	symTable    = 105 // BE src/schema.ts#payments — drizzle table
	symSpec     = 106 // BE src/pay/service.spec.ts#suite
	symFetch    = 201 // FE src/api/pay.ts#fetchPay — http call to the route
	symPage     = 202 // FE src/pages/PayPage.vue#PayPage — component using fetchPay
	symLegacy   = 203 // FE src/util/legacy.ts#legacyCalc — name-only call
	symPayment  = 301 // UT src/types/payment.ts#Payment — shared type
	fileService = 11
	fileRoutes  = 12
	fileRepo    = 13
	fileRead    = 14
	fileSchema  = 15
	fileSpec    = 16
	fileLoader  = 17
	fileConst   = 18
	fileAPI     = 21
	filePage    = 22
	fileLegacy  = 23
	filePayment = 31
)

// serviceTS is the content of src/pay/service.ts (calcDiscount spans lines 3-7).
const serviceTS = "import { Payment } from '@utils/types/payment'\nimport { writePayment } from './repo'\nexport function calcDiscount(p: Payment) {\n  const rate = 0.3\n  const v = p.amount * rate\n  writePayment(v)\n  return v\n}\n"

func newDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	return st.DB()
}

func run(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// fixture builds the fake monorepo: BE function → route → FE http call →
// component; a utilities type both FE and BE import over the submodule; two
// symbols on the same table; a file only history couples; a dynamic import.
// bePath is the BE git folder (diff tests), "" for none.
func fixture(t *testing.T, bePath string) *sql.DB {
	t.Helper()
	db := newDB(t)
	for _, s := range []struct{ id, name, path string }{{srcBE, "shop-backend", bePath}, {srcFE, "shop-frontend", "/nowhere/fe"}, {srcUT, "shop-utilities", "/nowhere/ut"}} {
		cfg, _ := json.Marshal(map[string]string{"path": s.path})
		run(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'git', ?, ?)`, s.id, wsID, s.name, string(cfg))
		snap, subs := "SNAP_"+s.id, "[]"
		if s.id == srcBE {
			subs = `[{"path":"utilities"}]`
		}
		run(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status, submodules_json)
			VALUES (?, ?, 'abc', '2026-01-02T00:00:00Z', '1', 'done', ?)`, snap, s.id, subs)
		run(t, db, `INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES (?, ?, '2026-01-02T00:00:00Z', '{}')`, snap, extract.Version)
	}
	files := []struct {
		id    int64
		src   string
		path  string
		lines int
	}{
		{fileService, srcBE, "src/pay/service.ts", 8}, {fileRoutes, srcBE, "src/pay/routes.ts", 20}, {fileRepo, srcBE, "src/pay/repo.ts", 20},
		{fileRead, srcBE, "src/report/read.ts", 20}, {fileSchema, srcBE, "src/schema.ts", 20}, {fileSpec, srcBE, "src/pay/service.spec.ts", 20},
		{fileLoader, srcBE, "src/loader.ts", 20}, {fileConst, srcBE, "src/pay/constants.ts", 5},
		{fileAPI, srcFE, "src/api/pay.ts", 20}, {filePage, srcFE, "src/pages/PayPage.vue", 40}, {fileLegacy, srcFE, "src/util/legacy.ts", 10},
		{filePayment, srcUT, "src/types/payment.ts", 10},
	}
	for _, f := range files {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, ?, 'ts', ?, ?)`, f.id, "SNAP_"+f.src, f.path, f.lines, fmt.Sprint("h", f.id))
		content := strings.Repeat("x\n", f.lines)
		if f.id == fileService {
			content = serviceTS
		}
		run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("h", f.id), content)
	}
	syms := []struct {
		id, file int64
		kind     string
		path     string
		start    int
		end      int
		exported bool
	}{
		{symCalc, fileService, "function", "src/pay/service.ts#calcDiscount", 3, 8, true},
		{symRoute, fileRoutes, "function", "src/pay/routes.ts#payRoute", 5, 15, true},
		{symWrite, fileRepo, "function", "src/pay/repo.ts#writePayment", 3, 10, true},
		{symRead, fileRead, "function", "src/report/read.ts#readPayments", 3, 10, true},
		{symTable, fileSchema, "const", "src/schema.ts#payments", 1, 10, true},
		{symSpec, fileSpec, "function", "src/pay/service.spec.ts#suite", 1, 20, false},
		{symFetch, fileAPI, "function", "src/api/pay.ts#fetchPay", 3, 9, true},
		{symPage, filePage, "component", "src/pages/PayPage.vue#PayPage", 1, 40, true},
		{symLegacy, fileLegacy, "function", "src/util/legacy.ts#legacyCalc", 1, 10, false},
		{symPayment, filePayment, "interface", "src/types/payment.ts#Payment", 1, 6, true},
	}
	for _, s := range syms {
		run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'x')`,
			s.id, s.file, s.kind, s.path[strings.IndexByte(s.path, '#')+1:], s.path, s.start, s.end, s.exported)
	}
	fixtureEdges(t, db)
	run(t, db, `INSERT INTO unseen (snapshot_id, file_id, line, kind, note) VALUES ('SNAP_SRC_BE', ?, 4, 'dynamic_import', 'import(name)')`, fileLoader)
	run(t, db, `INSERT INTO couplings (workspace_id, a_path, b_path, support, confidence, window) VALUES (?, ?, ?, 6, 0.8, '365d')`,
		wsID, srcBE+":src/pay/constants.ts", srcBE+":src/pay/service.ts")
	for _, id := range []string{"alice", "bob", "carol", "dave"} {
		run(t, db, `INSERT INTO identities (id, workspace_id, display_name) VALUES (?, ?, ?)`, "ID_"+id, wsID, strings.ToUpper(id[:1])+id[1:])
	}
	for _, o := range []struct {
		src, path, who string
		share          float64
	}{{srcBE, "src/pay/service.ts", "alice", 0.7}, {srcBE, "src/pay/service.ts", "bob", 0.3}, {srcBE, "src/pay/routes.ts", "bob", 1},
		{srcFE, "src/api/pay.ts", "carol", 0.6}, {srcFE, "src/api/pay.ts", "alice", 0.4}, {srcBE, "src/pay/constants.ts", "dave", 1}} {
		run(t, db, `INSERT INTO metrics (workspace_id, subject_kind, subject_id, name, value, window, params_json, computed_at, snapshot_group)
			VALUES (?, 'file', ?, 'ownership', ?, '365d', ?, '2026-01-02', 'g')`, wsID, o.src+":"+o.path, o.share, `{"identity":"ID_`+o.who+`"}`)
	}
	run(t, db, `INSERT INTO components (id, workspace_id, name, rule, paths_json) VALUES ('C_PAY', ?, '결제', 'dir:src/pay', '[]')`, wsID)
	run(t, db, `INSERT INTO component_files (component_id, source_id, path_prefix) VALUES ('C_PAY', ?, 'src/pay')`, srcBE)
	return db
}

func fixtureEdges(t *testing.T, db *sql.DB) {
	t.Helper()
	type e struct {
		fromFile, fromSym, toFile, toSym any
		kind, certainty, detail          string
	}
	edges := []e{
		{fileRoutes, symRoute, fileService, symCalc, "call_resolved", "static", `{}`},
		{fileRoutes, nil, fileService, nil, "import", "static", `{"spec":"./service","names":["calcDiscount"],"symbols":["src/pay/service.ts#calcDiscount"]}`},
		{fileService, symCalc, fileRepo, symWrite, "call_resolved", "static", `{}`},
		{fileService, nil, fileRepo, nil, "import", "static", `{"spec":"./repo","names":["writePayment"],"symbols":["src/pay/repo.ts#writePayment"]}`},
		{fileSpec, nil, fileService, nil, "import", "static", `{"spec":"./service","names":["calcDiscount"],"symbols":["src/pay/service.ts#calcDiscount"]}`},
		{fileSpec, symSpec, fileService, symCalc, "call_resolved", "static", `{}`},
		{fileLoader, nil, fileService, nil, "import", "static", `{"spec":"./pay/service","names":["calcDiscount"],"symbols":["src/pay/service.ts#calcDiscount"]}`},
		{fileAPI, symFetch, fileRoutes, symRoute, "http", "string_match", `{"method":"POST","url":"/v1/payments/${id}","pattern":"/v1/payments/:id"}`},
		{filePage, symPage, fileAPI, symFetch, "call_resolved", "static", `{}`},
		{filePage, nil, fileAPI, nil, "import", "static", `{"spec":"@/api/pay","names":["fetchPay"],"symbols":["src/api/pay.ts#fetchPay"]}`},
		{fileLegacy, symLegacy, fileService, symCalc, "call_name_only", "name_only", `{}`},
		{fileService, nil, filePayment, nil, "submodule", "static", `{"spec":"@utils/types/payment","names":["Payment"],"symbols":["src/types/payment.ts#Payment"]}`},
		{fileAPI, nil, filePayment, nil, "submodule", "static", `{"spec":"@utils/types/payment","names":["Payment"]}`},
		{fileRepo, symWrite, fileSchema, symTable, "db", "static", `{"op":"insert","table":"payments"}`},
		{fileRead, symRead, fileSchema, symTable, "db", "static", `{"op":"select","table":"payments"}`},
	}
	for _, x := range edges {
		run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, ?, ?, 1, ?)`,
			x.fromSym, x.fromFile, x.toSym, x.toFile, x.kind, x.certainty, x.detail)
	}
}

// byID indexes the nodes of a graph.
func byID(g Graph) map[string]Node {
	out := map[string]Node{}
	for _, n := range append(append([]Node{}, g.Seeds...), g.Nodes...) {
		out[n.ID] = n
	}
	return out
}

func sid(id int64) string { return fmt.Sprintf("s%d", id) }
func fid(id int64) string { return fmt.Sprintf("f%d", id) }
