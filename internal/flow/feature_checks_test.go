package flow

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/extract/rulepack"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// 규칙 카드가 기능에 붙는 범위 시험: 주문 API 가 받는 요청 타입의 검증 규칙, 네 단계
// 아래 함수(다른 파일)의 규칙, 사슬 파일의 다른 함수 규칙은 주문 기능에 붙고, 기능 넷이 같이 받는
// 페이지 요청 타입의 규칙은 어디에도 붙지 않는다. 출고 API(자바)는 같은 패키지의 요청
// 타입을 import 없이 받는다.

const (
	rcTS   = "SRC_RC_TS"
	rcJava = "SRC_RC_JAVA"
)

func ctlTS(resource, class string, withCreate bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "import { Body, Controller, Get, Post, Query } from '@nestjs/common'\n")
	fmt.Fprintf(&b, "import { PageDto } from '../common/page.dto'\n")
	if withCreate {
		b.WriteString("import { CreateOrderDto } from './dto/create-order.dto'\n")
		b.WriteString("import { OrdersService } from './orders.service'\n")
	}
	fmt.Fprintf(&b, "@Controller('%s')\nexport class %s {\n", resource, class)
	b.WriteString("  @Get()\n  async list(@Query() query: PageDto) {\n    return []\n  }\n")
	b.WriteString("  @Get(':id')\n  async info(@Param('id') id: string) {\n    return {}\n  }\n")
	if withCreate {
		b.WriteString("  @Post()\n  async create(\n    @Body() dto: CreateOrderDto,\n  ): Promise<void> {\n    await this.service.create(dto)\n  }\n")
	}
	b.WriteString("}\n")
	return b.String()
}

const ordersServiceTS = `export class OrdersService {
  async create(dto) {
    return priceOf(dto)
  }
}
function priceOf(dto) {
  return taxOf(dto.amount)
}
function taxOf(n) {
  return roundCents(n * 1.1)
}
export function assertOpen(order) {
  if (order.closed) throw new Error('order closed')
}
`

const moneyTS = `export function roundCents(n) {
  if (n < 0) throw new Error('negative amount')
  return Math.round(n * 100) / 100
}
`

const createOrderDtoTS = `import { Min } from 'class-validator'
export class CreateOrderDto {
  @Min(1)
  quantity: number
}
`

const pageDtoTS = `import { Min } from 'class-validator'
export class PageDto {
  @Min(1)
  page: number
}
`

const shipmentCtlJava = `package shop.shipment;

@RestController
@RequestMapping("/shipments")
public class ShipmentController {
  @GetMapping
  public List<Shipment> list() {
    return List.of();
  }

  @PostMapping
  public ResponseEntity<Shipment> create(@RequestBody @Valid CreateShipmentRequest req) {
    return ResponseEntity.ok(null);
  }
}
`

const shipmentReqJava = `package shop.shipment;

public class CreateShipmentRequest {
  @Min(1)
  private int parcels;
}
`

func lineOf(text, needle string) int {
	i := strings.Index(text, needle)
	if i < 0 {
		panic("no " + needle)
	}
	return 1 + strings.Count(text[:i], "\n")
}

// springPack names the Spring router a server framework, as a workspace's
// own rule pack would (routes.framework "spring").
const springPack = `{"schema": 1, "name": "spring-test", "version": "1.0.0", "language": "javascript",
  "decoratorRoutes": {"framework": "spring", "classDecorators": ["RestController"], "methods": {"PostMapping": "POST", "GetMapping": "GET"}}}`

func ruleFixture(t *testing.T) *sql.DB {
	t.Helper()
	packs := t.TempDir()
	if err := os.WriteFile(filepath.Join(packs, "spring-test.json"), []byte(springPack), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := rulepack.Load(packs); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	for _, s := range []struct{ id, name string }{{rcTS, "shop-api"}, {rcJava, "shipping-api"}} {
		run(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, 'WS', 'git', ?, '{}')`, s.id, s.name)
		run(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, 'abc', '2026-01-02T00:00:00Z', '1', 'done')`, "SNAP_"+s.id, s.id)
		run(t, db, `INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES (?, ?, '2026-01-02T00:00:00Z', '{}')`, "SNAP_"+s.id, extract.Version)
	}
	type fileRow struct {
		id        int64
		src, path string
		text      string
	}
	files := []fileRow{
		{1, rcTS, "src/orders/orders.controller.ts", ctlTS("orders", "OrdersController", true)},
		{2, rcTS, "src/orders/orders.service.ts", ordersServiceTS},
		{3, rcTS, "src/orders/dto/create-order.dto.ts", createOrderDtoTS},
		{4, rcTS, "src/common/page.dto.ts", pageDtoTS},
		{5, rcTS, "src/payments/payments.controller.ts", ctlTS("payments", "PaymentsController", false)},
		{6, rcTS, "src/refunds/refunds.controller.ts", ctlTS("refunds", "RefundsController", false)},
		{7, rcTS, "src/invoices/invoices.controller.ts", ctlTS("invoices", "InvoicesController", false)},
		{8, rcJava, "src/main/java/shop/shipment/ShipmentController.java", shipmentCtlJava},
		{9, rcJava, "src/main/java/shop/shipment/CreateShipmentRequest.java", shipmentReqJava},
		{10, rcTS, "src/orders/money.ts", moneyTS},
	}
	text := map[int64]string{}
	fpath := map[int64]string{}
	for _, f := range files {
		text[f.id], fpath[f.id] = f.text, f.path
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, ?, 'ts', 10, ?)`, f.id, "SNAP_"+f.src, f.path, fmt.Sprint("rc", f.id))
		run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("rc", f.id), f.text)
	}
	type symRow struct {
		id, file   int64
		kind, path string
		at         string // text the symbol starts at
	}
	syms := []symRow{
		{10, 1, "class", "OrdersController", "@Controller"},
		{11, 1, "method", "OrdersController.list", "@Get()"},
		{12, 1, "method", "OrdersController.info", "@Get(':id')"},
		{13, 1, "method", "OrdersController.create", "@Post()"}, // starts at its decorator
		{20, 2, "class", "OrdersService", "export class OrdersService"},
		{21, 2, "method", "OrdersService.create", "async create"},
		{22, 2, "function", "priceOf", "function priceOf"},
		{23, 2, "function", "taxOf", "function taxOf"},
		{24, 10, "function", "roundCents", "export function roundCents"},
		{25, 2, "function", "assertOpen", "export function assertOpen"},
		{30, 3, "class", "CreateOrderDto", "export class"},
		{40, 4, "class", "PageDto", "export class"},
		{80, 8, "class", "ShipmentController", "public class"},
		{81, 8, "method", "ShipmentController.list", "@GetMapping"},
		{82, 8, "method", "ShipmentController.create", "@PostMapping"},
		{90, 9, "class", "CreateShipmentRequest", "public class"},
	}
	for i, c := range []struct{ file int64 }{{5}, {6}, {7}} {
		base := int64(50 + 10*i)
		syms = append(syms,
			symRow{base, c.file, "class", "Ctl", "@Controller"},
			symRow{base + 1, c.file, "method", "Ctl.list", "@Get()"},
			symRow{base + 2, c.file, "method", "Ctl.info", "@Get(':id')"})
	}
	for _, s := range syms {
		name := s.path[strings.LastIndexByte(s.path, '.')+1:]
		run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, ?, ?, ?, ?, ?, 1, 'x')`,
			s.id, s.file, s.kind, name, fpath[s.file]+"#"+s.path, lineOf(text[s.file], s.at), lineOf(text[s.file], s.at)+3)
	}
	routes := []struct {
		id, file, handler int64
		method, path      string
	}{
		{1, 1, 11, "GET", "/orders"}, {2, 1, 12, "GET", "/orders/:id"}, {3, 1, 13, "POST", "/orders"},
		{4, 5, 51, "GET", "/payments"}, {5, 5, 52, "GET", "/payments/:id"},
		{6, 6, 61, "GET", "/refunds"}, {7, 6, 62, "GET", "/refunds/:id"},
		{8, 7, 71, "GET", "/invoices"}, {9, 7, 72, "GET", "/invoices/:id"},
		{10, 8, 81, "GET", "/shipments"}, {11, 8, 82, "POST", "/shipments"},
	}
	for _, r := range routes {
		fw := "nest"
		if r.file == 8 {
			fw = "spring"
		}
		run(t, db, `INSERT INTO routes (id, file_id, method, path_pattern, handler_symbol, framework) VALUES (?, ?, ?, ?, ?, ?)`, r.id, r.file, r.method, r.path, r.handler, fw)
	}
	type edge struct {
		fromFile, fromSym, toFile, toSym any
		kind                             string
	}
	edges := []edge{
		{1, nil, 2, nil, "import"}, {1, nil, 3, nil, "import"}, {1, nil, 4, nil, "import"},
		{5, nil, 4, nil, "import"}, {6, nil, 4, nil, "import"}, {7, nil, 4, nil, "import"},
		{1, 13, 2, 21, "call_resolved"}, {2, 21, 2, 22, "call_resolved"},
		{2, 22, 2, 23, "call_resolved"}, {2, 23, 10, 24, "call_resolved"},
	}
	for _, e := range edges {
		run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, ?, 'static', 1, '{}')`,
			e.fromSym, e.fromFile, e.toSym, e.toFile, e.kind)
	}
	cards := []struct{ id, to string }{
		{"QTY", "src/orders/dto/create-order.dto.ts#CreateOrderDto"},
		{"PAGE", "src/common/page.dto.ts#PageDto"},
		{"ROUND", "src/orders/money.ts#roundCents"},
		{"OPEN", "src/orders/orders.service.ts#assertOpen"},
		{"PARCELS", "src/main/java/shop/shipment/CreateShipmentRequest.java#CreateShipmentRequest"},
	}
	for _, c := range cards {
		run(t, db, `INSERT INTO cards (id, workspace_id, kind, title, body_json, grade, status, origin, snapshot_group, created_at, updated_at)
			VALUES (?, 'WS', 'policy', ?, '{}', 'code', 'unreviewed', 'extracted', 'g', 'x', 'x')`, c.id, c.id)
		run(t, db, `INSERT INTO links (workspace_id, from_kind, from_id, to_kind, to_id, rel, method) VALUES ('WS', 'card', ?, 'symbol', ?, 'implements', 'static')`, c.id, c.to)
	}
	return db
}

func TestFeatureRuleReach(t *testing.T) {
	db := ruleFixture(t)
	list, err := Features(ctx, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	cards := map[string][]string{}
	for _, f := range list {
		cards[f.ID] = f.Cards
	}
	want := map[string][]string{
		"order":    {"OPEN", "QTY", "ROUND"},
		"payment":  {},
		"refund":   {},
		"invoice":  {},
		"shipment": {"PARCELS"},
	}
	for id, w := range want {
		got := slices.Clone(cards[id])
		slices.Sort(got)
		if !slices.Equal(got, w) {
			t.Errorf("%s cards = %v, want %v (all: %v)", id, got, w, cards)
		}
	}
	v, err := FindFeature(ctx, db, list, "order")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range v.Checks {
		got = append(got, c.Card)
		if c.Card == "QTY" && (len(c.Where) == 0 || c.Where[0].Code != "CreateOrderDto") {
			t.Errorf("QTY where = %+v, want the request type", c.Where)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want["order"]) {
		t.Errorf("order checks = %v, want %v", got, want["order"])
	}
}

func TestParamText(t *testing.T) {
	for _, c := range []struct{ src, name, want string }{
		{"@Post()\nasync create(@Body() dto: CreateOrderDto): Promise<Order> {", "create", "@Body() dto: CreateOrderDto"},
		{"public ResponseEntity<Order> create(@RequestBody @Valid CreateOrderRequest req) {", "create", "@RequestBody @Valid CreateOrderRequest req"},
		{"def create(order: CreateOrder, db: Session = Depends(get_db)):", "create", "order: CreateOrder, db: Session = Depends(get_db)"},
		{"const x = 1", "create", ""},
	} {
		if got := paramText(c.src, 1, c.name); got != c.want {
			t.Errorf("paramText(%q) = %q, want %q", c.src, got, c.want)
		}
	}
}

// The chain of a route shows the request type its handler takes.
func TestStepRequestTypes(t *testing.T) {
	db := ruleFixture(t)
	tr, err := TraceFeature(ctx, db, "", "shop-api:POST /orders", 0)
	if err != nil {
		t.Fatal(err)
	}
	got, err := StepRequestTypes(ctx, db, tr.Steps, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0].Symbol != "src/orders/dto/create-order.dto.ts#CreateOrderDto" || got[0].Source != "shop-api" {
		t.Fatalf("types %+v (steps %+v)", got, tr.Steps)
	}
}

// A type re-exported through a package's index files is the one the importer names.
func TestReExported(t *testing.T) {
	ix := &index{files: map[int64]*file{
		1: {id: 1, path: "cli/ctl.ts"}, 2: {id: 2, path: "api-types/src/index.ts"},
		3: {id: 3, path: "api-types/src/dto/index.ts"}, 4: {id: 4, path: "api-types/src/dto/create.dto.ts"},
		5: {id: 5, path: "cli/helpers.ts"}, 6: {id: 6, path: "other/thing.ts"},
	}, fileImports: map[int64][]int64{1: {2, 5}, 2: {3}, 3: {4}, 5: {6}}}
	if !ix.reExported(1, 4) {
		t.Error("through two index files")
	}
	if ix.reExported(1, 6) {
		t.Error("an ordinary file's import is not re-exported")
	}
}
