// Package flowtest seeds a small two-repository workspace for the user
// journey tests of flow, narrate and the HTTP API: a payment screen whose
// onPay and onLoad functions call an API that writes and reads tables.
package flowtest

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// Names of the fixture.
const (
	Web       = "orbit-web"
	API       = "orbit-api"
	ScreenKey = Web + ":src/pages/PaymentPage.vue"
	PostRoute = API + ":POST /v1/payments"
	GetRoute  = API + ":GET /v1/payments/:id"
	// Cards: CardCap is confirmed and on PaymentService.create, CardComp is
	// unreviewed and on the API component, CardRejected is rejected.
	CardCap, CardComp, CardRejected = "K_CAP", "K_COMP", "K_REJ"
	// ServiceFile is the service path; its line 5 is the cap condition.
	ServiceFile = "src/payment/service.ts"
	// Unresolved is the http call of onPay that reaches no API.
	Unresolved = "POST /v1/export"
)

const pageVue = `<template>
  <button @click="onPay">결제</button>
</template>
<script setup>
import { postPayment, getPayment } from '../api/payment'
const props = defineProps(['visitId'])
let payment = null
let amount = 0

async function onPay() {
  await postPayment({ visitId: props.visitId, amount })
  await onLoad()
  await fetch('/v1/export', { method: 'POST' })
}
async function onLoad() {
  payment = await getPayment(props.visitId)
}
function format(n) {
  return n.toLocaleString()
}
</script>
`

const routesTS = `export async function paymentRoutes(app, service) {
  app.post('/v1/payments', async (req) => {
    return service.create(req.body)
  })
  app.get('/v1/payments/:id', async (req) => {
    return service.get(req.params.id)
  })
}
`

const serviceTS = `export class PaymentService {
  async create(body) {
    const visit = await this.db.select().from(visits).where(eq(visits.id, body.visitId))
    const discount = calcDiscount(visit)
    if (discount > visit.cap) {
      return this.db.insert(payments).values({ ...body, amount: 0 })
    }
    return this.db.insert(payments).values({ ...body, amount: discount })
  }

  async get(id) {
    return this.db.select().from(payments).where(eq(payments.id, id))
  }
}
`

func run(t testing.TB, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// Open returns a migrated workspace database with Seed applied.
func Open(t testing.TB) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background(), wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	Seed(t, st.DB(), "WS")
	return st.DB()
}

// Seed stores the fixture in a migrated workspace database.
func Seed(t testing.TB, db *sql.DB, workspaceID string) {
	t.Helper()
	for _, s := range []string{Web, API} {
		run(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'git', ?, '{}')`, "S_"+s, workspaceID, s)
		run(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, 'c3d4e5f9a', '2026-11-26T00:00:00Z', '1', 'done')`, "SN_"+s, "S_"+s)
		run(t, db, `INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES (?, ?, '2026-11-26T00:00:00Z', '{}')`, "SN_"+s, extract.Version)
	}
	files := []struct {
		id        int64
		src, path string
		text      string
	}{
		{1, Web, "src/pages/PaymentPage.vue", pageVue}, {2, Web, "src/api/payment.ts", ""}, {3, Web, "src/router.ts", ""},
		{11, API, "src/payment/routes.ts", routesTS}, {12, API, ServiceFile, serviceTS}, {13, API, "src/schema.ts", ""},
	}
	for _, f := range files {
		hash := fmt.Sprintf("jh%d", f.id)
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, ?, 'ts', 20, ?)`, f.id, "SN_"+f.src, f.path, hash)
		run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, f.text)
	}
	seedSymbols(t, db)
	seedEdges(t, db)
	seedComponents(t, db, workspaceID)
	seedCards(t, db, workspaceID)
}

func seedSymbols(t testing.TB, db *sql.DB) {
	for _, s := range []struct {
		id, file   int64
		kind, path string
		start, end int
		filePath   string
	}{
		{101, 1, "component", "PaymentPage", 1, 21, "src/pages/PaymentPage.vue"},
		{102, 1, "function", "onPay", 10, 14, "src/pages/PaymentPage.vue"},
		{103, 1, "function", "onLoad", 15, 17, "src/pages/PaymentPage.vue"},
		{104, 1, "function", "format", 18, 20, "src/pages/PaymentPage.vue"},
		{105, 2, "function", "postPayment", 3, 6, "src/api/payment.ts"},
		{106, 2, "function", "getPayment", 8, 10, "src/api/payment.ts"},
		{111, 11, "function", "paymentRoutes", 1, 8, "src/payment/routes.ts"},
		{112, 12, "class", "PaymentService", 1, 14, ServiceFile},
		{113, 12, "method", "PaymentService.create", 2, 9, ServiceFile},
		{114, 12, "method", "PaymentService.get", 11, 13, ServiceFile},
		{115, 13, "const", "payments", 1, 4, "src/schema.ts"},
		{116, 13, "const", "visits", 6, 9, "src/schema.ts"},
	} {
		name := s.path
		for i := len(name) - 1; i >= 0; i-- {
			if name[i] == '.' {
				name = name[i+1:]
				break
			}
		}
		run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, ?, ?, ?, ?, ?, 1, 'x')`,
			s.id, s.file, s.kind, name, s.filePath+"#"+s.path, s.start, s.end)
	}
	for _, r := range []struct {
		id, file, handler int64
		method, path, fw  string
	}{{1, 11, 111, "POST", "/v1/payments", "fastify"}, {2, 11, 111, "GET", "/v1/payments/:id", "fastify"}, {3, 3, 101, "", "/payment/:visitId", "vue-router"}} {
		run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol, framework) VALUES (?, ?, NULLIF(?, ''), ?, ?, ?)`, r.id, r.file, r.method, r.path, r.handler, r.fw)
	}
	run(t, db, `INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (13, 'payments', '[{"name":"id"},{"name":"amount"},{"name":"visitId","dbName":"visit_id"}]', 1)`)
	run(t, db, `INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (13, 'visits', '[{"name":"id"},{"name":"cap"}]', 6)`)
	for _, h := range []struct {
		file, sym   int64
		method, url string
		line        int
	}{{2, 105, "POST", "/v1/payments", 4}, {2, 106, "GET", "/v1/payments/${id}", 9}, {1, 102, "POST", "/v1/export", 13}} {
		run(t, db, `INSERT INTO http_calls (file_id, method, url_pattern, symbol, line) VALUES (?, ?, ?, ?, ?)`, h.file, h.method, h.url, h.sym, h.line)
	}
}

func seedEdges(t testing.TB, db *sql.DB) {
	for _, x := range []struct {
		fromFile, fromSym, toFile, toSym any
		kind, detail                     string
		line                             int
	}{
		{1, 102, 2, 105, "call_resolved", `{}`, 11},
		{1, 102, 1, 103, "call_resolved", `{}`, 12},
		{1, 103, 2, 106, "call_resolved", `{}`, 16},
		{2, 105, 11, 111, "http", `{"method":"POST","url":"/v1/payments","route":1}`, 4},
		{2, 106, 11, 111, "http", `{"method":"GET","url":"/v1/payments/${id}","route":2}`, 9},
		{11, 111, 12, 113, "call_resolved", `{}`, 3},
		{11, 111, 12, 114, "call_resolved", `{}`, 6},
		{12, 113, 13, 116, "db", `{"op":"select","table":"visits"}`, 3},
		{12, 113, 13, 115, "db", `{"op":"insert","table":"payments"}`, 6},
		{12, 114, 13, 115, "db", `{"op":"select","table":"payments"}`, 12},
	} {
		run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, ?, 'static', ?, ?)`,
			x.fromSym, x.fromFile, x.toSym, x.toFile, x.kind, x.line, x.detail)
	}
}

func seedComponents(t testing.TB, db *sql.DB, ws string) {
	for _, c := range []struct{ id, src, role string }{{"C_WEB", Web, "fe"}, {"C_API", API, "be"}} {
		run(t, db, `INSERT INTO components (id, workspace_id, area_id, name, rule, paths_json, source_id, files, detail_json) VALUES (?, ?, 'A_PAY', ?, 'dir', '[]', ?, 3, ?)`,
			c.id, ws, c.id, "S_"+c.src, fmt.Sprintf(`{"role":%q,"people":[]}`, c.role))
		run(t, db, `INSERT INTO component_files (component_id, source_id, path_prefix) VALUES (?, ?, 'src')`, c.id, "S_"+c.src)
	}
	run(t, db, `INSERT INTO areas (id, workspace_id, name, confirmed) VALUES ('A_PAY', ?, '결제', 1)`, ws)
}

func seedCards(t testing.TB, db *sql.DB, ws string) {
	for _, c := range []struct{ id, title, status, kind, to string }{
		{CardCap, "할인 상한을 넘으면 초과분은 0원", "confirmed", "symbol", ServiceFile + "#PaymentService.create"},
		{CardComp, "결제 API 는 방문 기록을 먼저 읽는다", "unreviewed", "component", "C_API"},
		{CardRejected, "결제는 하루에 한 번", "rejected", "symbol", ServiceFile + "#PaymentService.create"},
	} {
		run(t, db, `INSERT INTO cards (id, workspace_id, kind, title, body_json, grade, status, origin, snapshot_group, created_at, updated_at)
			VALUES (?, ?, 'policy', ?, '{}', 'code', ?, 'extracted', 'g', '2026-11-26T00:00:00Z', '2026-11-26T00:00:00Z')`, c.id, ws, c.title, c.status)
		run(t, db, `INSERT INTO claims (id, card_id, ord, text, grade, status) VALUES (?, ?, 0, ?, 'code', 'unreviewed')`, c.id+"_1", c.id, c.title+"이에요.")
		run(t, db, `INSERT INTO links (workspace_id, from_kind, from_id, to_kind, to_id, rel, method) VALUES (?, 'card', ?, ?, ?, 'implements', 'static')`, ws, c.id, c.kind, c.to)
	}
}

// Names of the journey material SeedJourneyMaterial adds.
const (
	ScreenTitle = "결제 화면"
	PayButton   = "결제"
	CapCond     = "discount > visit.cap"
)

// SeedJourneyMaterial adds what extractor version 5 collects for the
// fixture: the client route's title, the [결제] button bound to onPay and
// the cap condition of PaymentService.create (line 5).
func SeedJourneyMaterial(t testing.TB, db *sql.DB) {
	t.Helper()
	run(t, db, `UPDATE routes SET title = ? WHERE id = 3`, ScreenTitle)
	run(t, db, `INSERT INTO ui_actions (file_id, line, event, handler, symbol, bound, label) VALUES (1, 2, 'click', 'onPay', 102, 'name', ?)`, PayButton)
	run(t, db, `INSERT INTO branch_points (file_id, symbol, line, kind, cond) VALUES (12, 113, 5, 'guard', ?)`, CapCond)
}
