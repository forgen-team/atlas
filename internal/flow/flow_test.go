package flow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

var ctx = context.Background()

const (
	srcFE   = "SRC_FE"
	srcBE   = "SRC_BE"
	srcAuth = "SRC_AUTH"
)

// File ids of the fixture.
const (
	fAPI, fPage, fOther                       = 1, 2, 3
	fRoutes, fService, fSchema                = 11, 12, 13
	fAuthRoutes, fAuthService, fAuthSchema    = 21, 22, 23
	sFetch, sCreate, sPage, sOther            = 101, 102, 103, 104
	sPayRoutes, sService, sGetPay, sCreatePay = 111, 112, 113, 114
	sWriteLog, sPays, sLogs                   = 115, 116, 117
	sAuthRoutes, sMe, sUsers                  = 121, 122, 123
	rGetPay, rCreatePay, rMe                  = 1, 2, 3
)

// routesTS registers two routes; the POST literal is on the next line.
const routesTS = `import Service from './service'
export default async function payRoutes(app) {
  const service = new Service(app.db)
  app.get('/pay/:id', async (req) => {
    return service.getPay(req.params.id)
  })
  app.post(
    '/pay',
    async (req) => service.createPay(req.body),
  )
}
`

func run(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// fixture: a front end (api.ts fetchPay/createPay, Page.vue calling
// fetchPay), a pay back end (routes.ts with two routes on one plugin
// function, a service whose methods use tables and call the auth service
// over http) and an auth back end.
func fixture(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	for _, s := range []struct{ id, name string }{{srcFE, "shop-frontend"}, {srcBE, "shop-backend"}, {srcAuth, "auth-backend"}} {
		run(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, 'WS', 'git', ?, '{}')`, s.id, s.name)
		run(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, 'abc', '2026-01-02T00:00:00Z', '1', 'done')`, "SNAP_"+s.id, s.id)
		run(t, db, `INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES (?, ?, '2026-01-02T00:00:00Z', '{}')`, "SNAP_"+s.id, extract.Version)
	}
	files := []struct {
		id        int64
		src, path string
		text      string
	}{
		{fAPI, srcFE, "src/api/pay.ts", ""}, {fPage, srcFE, "src/pages/Page.vue", ""}, {fOther, srcFE, "src/util/other.ts", ""},
		{fRoutes, srcBE, "src/pay/routes.ts", routesTS}, {fService, srcBE, "src/pay/service.ts", ""}, {fSchema, srcBE, "src/schema.ts", ""},
		{fAuthRoutes, srcAuth, "src/routes.ts", "export async function authRoutes(app) {\n  app.get('/me', async () => me())\n}\n"},
		{fAuthService, srcAuth, "src/me.ts", ""}, {fAuthSchema, srcAuth, "src/schema.ts", ""},
	}
	for _, f := range files {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, ?, 'ts', 10, ?)`, f.id, "SNAP_"+f.src, f.path, fmt.Sprint("h", f.id))
		run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("h", f.id), f.text)
	}
	syms := []struct {
		id, file   int64
		kind, path string
		line       int
	}{
		{sFetch, fAPI, "function", "fetchPay", 3}, {sCreate, fAPI, "function", "createPay", 9}, {sPage, fPage, "component", "Page", 1},
		{sOther, fOther, "function", "other", 1},
		{sPayRoutes, fRoutes, "function", "payRoutes", 2}, {sService, fService, "class", "Service", 1}, {sGetPay, fService, "method", "Service.getPay", 3},
		{sCreatePay, fService, "method", "Service.createPay", 9}, {sWriteLog, fService, "function", "writeLog", 20},
		{sPays, fSchema, "const", "pays", 1}, {sLogs, fSchema, "const", "logs", 5},
		{sAuthRoutes, fAuthRoutes, "function", "authRoutes", 1}, {sMe, fAuthService, "function", "me", 1}, {sUsers, fAuthSchema, "const", "users", 1},
	}
	for _, s := range syms {
		name := s.path[strings.LastIndexByte(s.path, '.')+1:]
		var fp string
		for _, f := range files {
			if f.id == s.file {
				fp = f.path
			}
		}
		run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, ?, ?, ?, ?, ?, 1, 'x')`,
			s.id, s.file, s.kind, name, fp+"#"+s.path, s.line, s.line+5)
	}
	for _, r := range []struct {
		id, file, handler int64
		method, path      string
	}{{rGetPay, fRoutes, sPayRoutes, "GET", "/v1/pay/:id"}, {rCreatePay, fRoutes, sPayRoutes, "POST", "/v1/pay"}, {rMe, fAuthRoutes, sAuthRoutes, "GET", "/me"}} {
		run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol, framework) VALUES (?, ?, ?, ?, ?, 'fastify')`, r.id, r.file, r.method, r.path, r.handler)
	}
	for _, tb := range []struct {
		file int64
		name string
	}{{fSchema, "pays"}, {fSchema, "logs"}, {fAuthSchema, "users"}} {
		run(t, db, `INSERT INTO db_tables (file_id, name, columns_json) VALUES (?, ?, '[]')`, tb.file, tb.name)
	}
	type e struct {
		fromFile, fromSym, toFile, toSym any
		kind, detail                     string
		line                             int
	}
	for _, x := range []e{
		{fAPI, sFetch, fRoutes, sPayRoutes, "http", `{"method":"GET","url":"/v1/pay/${id}","route":1}`, 4},
		{fAPI, sCreate, fRoutes, sPayRoutes, "http", `{"method":"POST","url":"/v1/pay","route":2,"unnamed":true}`, 10},
		{fPage, sPage, fAPI, sFetch, "call_resolved", `{}`, 5},
		{fPage, nil, fAPI, nil, "import", `{}`, 1},
		{fRoutes, nil, fService, nil, "import", `{}`, 1},
		{fRoutes, sPayRoutes, fService, sService, "call_resolved", `{}`, 3},
		{fService, sCreatePay, fService, sWriteLog, "call_resolved", `{}`, 11},
		{fService, sGetPay, fSchema, sPays, "db", `{"op":"select","table":"pays"}`, 0},
		{fService, sCreatePay, fSchema, sPays, "db", `{"op":"insert","table":"pays"}`, 0},
		{fService, sWriteLog, fSchema, sLogs, "db", `{"op":"insert","table":"logs"}`, 0},
		{fService, sGetPay, fAuthRoutes, sAuthRoutes, "http", `{"method":"GET","url":"/me","route":3}`, 4},
		{fAuthRoutes, sAuthRoutes, fAuthService, sMe, "call_resolved", `{}`, 2},
		{fAuthService, sMe, fAuthSchema, sUsers, "db", `{"op":"select","table":"users"}`, 0},
	} {
		run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, ?, 'static', ?, ?)`,
			x.fromSym, x.fromFile, x.toSym, x.toFile, x.kind, x.line, x.detail)
	}
	for _, c := range []struct{ id, src, prefix, area, role, people string }{
		{"C_FE", srcFE, "src", "A_PAY", "fe", `[{"displayName":"Carol"}]`},
		{"C_BE", srcBE, "src/pay", "A_PAY", "be", `[{"displayName":"Alice"},{"displayName":"Bob"}]`},
		{"C_BE_ROOT", srcBE, "", "", "be", `[{"displayName":"Bob"}]`},
		{"C_AUTH", srcAuth, "", "", "be", `[{"displayName":"Dave"}]`},
	} {
		run(t, db, `INSERT INTO components (id, workspace_id, area_id, name, rule, paths_json, source_id, files, detail_json) VALUES (?, 'WS', NULLIF(?, ''), ?, 'dir', '[]', ?, 3, ?)`,
			c.id, c.area, c.id, c.src, fmt.Sprintf(`{"role":%q,"people":%s}`, c.role, c.people))
		run(t, db, `INSERT INTO component_files (component_id, source_id, path_prefix) VALUES (?, ?, ?)`, c.id, c.src, c.prefix)
	}
	run(t, db, `INSERT INTO areas (id, workspace_id, name) VALUES ('A_PAY', 'WS', '결제')`)
	for _, c := range []struct{ id, status string }{{"P1", "unreviewed"}, {"P2", "confirmed"}, {"P3", "rejected"}} {
		run(t, db, `INSERT INTO cards (id, workspace_id, kind, title, body_json, grade, status, origin, snapshot_group, created_at, updated_at)
			VALUES (?, 'WS', 'policy', ?, '{}', 'code', ?, 'extracted', 'g', 'x', 'x')`, c.id, c.id, c.status)
	}
	for _, l := range []struct{ card, kind, to string }{
		{"P1", "symbol", "src/pay/service.ts#Service.createPay"}, {"P2", "component", "C_BE"}, {"P3", "symbol", "src/pay/service.ts#Service.getPay"},
	} {
		run(t, db, `INSERT INTO links (workspace_id, from_kind, from_id, to_kind, to_id, rel, method) VALUES ('WS', 'card', ?, ?, ?, 'implements', 'static')`, l.card, l.kind, l.to)
	}
	return db
}

func TestSystemFlow(t *testing.T) {
	db := fixture(t)
	v, err := SystemFlow(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, n := range v.Nodes {
		ids = append(ids, n.ID)
	}
	want := []string{"src:SRC_FE", "src:SRC_AUTH", "src:SRC_BE", "db:SRC_AUTH", "db:SRC_BE"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("nodes %v, want %v (fe, be by name, tables)", ids, want)
	}
	nodes := map[string]SysNode{}
	for _, n := range v.Nodes {
		nodes[n.ID] = n
	}
	be := nodes["src:SRC_BE"]
	if be.Kind != "be" || be.Routes != 2 || be.Called != 2 || be.Tables != 2 || be.Policies != 2 || be.Component == "" {
		t.Errorf("pay back end %+v", be)
	}
	if !reflect.DeepEqual(be.Owners, []string{"Alice", "Bob"}) {
		t.Errorf("owners %v", be.Owners)
	}
	if len(be.Areas) != 1 || be.Areas[0].Name != "결제" || len(be.Items) != 2 || be.Items[0].Trace == "" {
		t.Errorf("areas %+v items %+v", be.Areas, be.Items)
	}
	if fe := nodes["src:SRC_FE"]; fe.Kind != "fe" || len(fe.Items) != 1 || fe.Items[0].Trace != "file=shop-frontend:src/api/pay.ts" {
		t.Errorf("front end %+v", fe)
	}
	if tb := nodes["db:SRC_BE"]; tb.Tables != 2 || tb.Items[0].Label != "pays" || tb.Items[0].Count != 2 {
		t.Errorf("tables %+v", tb)
	}
	edges := map[string]SysEdge{}
	for _, e := range v.Edges {
		edges[e.ID] = e
	}
	if e := edges["src:SRC_FE>src:SRC_BE:http"]; e.Count != 2 || e.Distinct != 2 || e.Unnamed != 1 {
		t.Errorf("fe → be %+v", e)
	}
	if e := edges["src:SRC_BE>src:SRC_AUTH:http"]; e.Count != 1 {
		t.Errorf("service call %+v", e)
	}
	if e := edges["src:SRC_BE>db:SRC_BE:db"]; e.Count != 3 || e.Distinct != 2 || e.Reads != 1 || e.Writes != 2 {
		t.Errorf("db %+v", e)
	}
	if v.Totals.Sources != 3 || v.Totals.Routes != 3 || v.Totals.Tables != 3 || v.Totals.HTTP != 3 || len(v.Areas) != 1 {
		t.Errorf("totals %+v areas %+v", v.Totals, v.Areas)
	}
	again, err := SystemFlow(ctx, db)
	if err != nil || !reflect.DeepEqual(v, again) {
		t.Errorf("not deterministic: %v", err)
	}
}

func TestAreaFlow(t *testing.T) {
	db := fixture(t)
	v, err := Area(ctx, db, "A_PAY")
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string][]string{}
	stages := map[string]Stage{}
	for _, s := range v.Stages {
		stages[s.Key] = s
		for _, it := range s.Items {
			labels[s.Key] = append(labels[s.Key], it.Label)
		}
	}
	want := map[string][]string{
		StageScreen:  {"Page.vue"},
		StageClient:  {"pay.ts"}, // makes the http calls, draws nothing
		StageRoute:   {"GET /v1/pay/:id", "POST /v1/pay"},
		StageHandler: {"Service.createPay", "Service.getPay"},
		StageTable:   {"pays", "logs"},
	}
	if !reflect.DeepEqual(labels, want) {
		t.Fatalf("stages %v, want %v", labels, want)
	}
	if h := stages[StageHandler]; h.Policies != 1 || !h.Items[0].ByName || h.Items[0].Policies != 1 {
		t.Errorf("handler stage %+v", h)
	}
	if v.Policies != 2 || !reflect.DeepEqual(v.Owners, []string{"Alice", "Bob", "Carol"}) || v.Area.Name != "결제" {
		t.Errorf("area %+v policies %d owners %v", v.Area, v.Policies, v.Owners)
	}
	edges := map[string]int{}
	for _, e := range v.Edges {
		edges[e.From+">"+e.To] = e.Count
	}
	for _, k := range []string{"f2>f1", "f1>r1", "f1>r2", "r1>s113", "r2>s114", "s113>tSRC_BE:pays", "s114>tSRC_BE:logs"} {
		if edges[k] == 0 {
			t.Errorf("edge %s missing in %v", k, edges)
		}
	}
	if _, err := Area(ctx, db, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown area: %v", err)
	}
}

func kinds(steps []Step) []string {
	var out []string
	for _, s := range steps {
		out = append(out, fmt.Sprintf("%d:%s:%s", s.Level, s.Kind, s.Label))
	}
	return out
}

func TestTraceFile(t *testing.T) {
	db := fixture(t)
	v, err := TraceFeature(ctx, db, "shop-frontend:src/pages/Page.vue", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"0:screen:Page.vue",
		"1:function:Page",
		"2:function:fetchPay",
		"3:http:GET /v1/pay/${id}",
		"4:route:GET /v1/pay/:id",
		"5:handler:payRoutes",
		"6:function:Service.getPay",
		"7:http:GET /me",
		"8:route:GET /me",
		"9:handler:authRoutes",
		"10:function:me",
		"11:table:users",
		"7:table:pays",
	}
	if got := kinds(v.Steps); !reflect.DeepEqual(got, want) {
		t.Fatalf("steps\n%v\nwant\n%v", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if v.Depth != DefaultDepth || v.Kind != "file" || v.Steps[6].Policies != 0 || !v.Steps[6].ByName || v.Steps[1].Parent != "n0" {
		t.Errorf("trace %+v", v)
	}
	// me() is a resolved call on the /me registration line, not a name match.
	if v.Steps[10].ByName {
		t.Errorf("me is a resolved call: %+v", v.Steps[10])
	}
	if v2, _ := TraceFeature(ctx, db, "shop-frontend:src/pages/Page.vue", "", 1); v2.Depth != 1 {
		t.Errorf("depth 1: %d", v2.Depth)
	}
	if v3, _ := TraceFeature(ctx, db, "shop-frontend:src/pages/Page.vue", "", 99); v3.Depth != MaxDepth {
		t.Errorf("depth clamp: %d", v3.Depth)
	}
	if _, err := TraceFeature(ctx, db, "shop-frontend:nope.ts", "", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown file: %v", err)
	}
	if _, err := TraceFeature(ctx, db, "", "", 0); !errors.Is(err, ErrBadInput) {
		t.Errorf("no input: %v", err)
	}
}

func TestTraceRoute(t *testing.T) {
	db := fixture(t)
	v, err := TraceFeature(ctx, db, "", "shop-backend:POST /v1/pay", 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"0:route:POST /v1/pay", "1:handler:payRoutes", "2:function:Service.createPay", "3:table:pays", "3:function:writeLog", "4:table:logs"}
	if got := kinds(v.Steps); !reflect.DeepEqual(got, want) {
		t.Fatalf("steps %v, want %v", got, want)
	}
	if v.Steps[2].Policies != 1 || v.Steps[3].Op != "insert" {
		t.Errorf("createPay %+v pays %+v", v.Steps[2], v.Steps[3])
	}
	if len(v.Callers) != 1 || v.Callers[0].Label != "pay.ts" || v.Callers[0].Sub != "src/api/pay.ts:10" {
		t.Errorf("callers %+v", v.Callers)
	}
	if _, err := TraceFeature(ctx, db, "", "shop-backend:DELETE /v1/pay", 3); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown route: %v", err)
	}
}

func TestMatchSpans(t *testing.T) {
	ix := &index{routes: map[int64]*route{
		1: {id: 1, method: "GET", path: "/v1/pay/:id"}, 2: {id: 2, method: "POST", path: "/v1/pay"}, 3: {id: 3, method: "PUT", path: "/v1/x"},
	}, fileRoutes: map[int64][]int64{9: {1, 2, 3}}}
	got := ix.matchSpans(9, routesTS)
	want := map[int64]span{1: {4, 7}, 2: {7, 0}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("spans %v, want %v", got, want)
	}
}

func TestSearch(t *testing.T) {
	db := fixture(t)
	hits, err := Search(ctx, db, "PAY")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, h := range hits {
		keys = append(keys, h.Key)
	}
	// Routes first, then files that call http (front end or back end).
	want := []string{"shop-backend:GET /v1/pay/:id", "shop-backend:POST /v1/pay", "shop-frontend:src/api/pay.ts", "shop-backend:src/pay/service.ts"}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("hits %v, want %v", keys, want)
	}
}
