package impactask

import (
	"reflect"
	"testing"

	"github.com/forgen-team/atlas/internal/impact"
)

// flowFixture: a screen request (front end) calls a server route that calls
// a service writing one table. Areas: the payment screen holds the request
// itself, the deposit balance is called by the service, a report reads the
// same table, a receipt document is reached through the deposit code, and a
// settings column list is cited but not reached by the walk.
func flowFixture() (impact.Graph, *Answer) {
	via := func(from, kind string) *impact.Via { return &impact.Via{From: from, Kind: kind, Certainty: "static"} }
	g := impact.Graph{
		Seeds: []impact.Node{
			{ID: "s1", Source: "shop-frontend", Path: "src/apis/pay.ts", Symbol: "src/apis/pay.ts#postPay"},
			{ID: "s2", Source: "shop-backend", Path: "src/routes/pay.ts", Symbol: "src/routes/pay.ts#payRoute"},
			{ID: "f3", Source: "shop-backend", Path: "src/services/pay.ts"},
			{ID: "s4", Source: "shop-backend", Path: "src/lib/schema/tables.ts", Symbol: "src/lib/schema/tables.ts#payments"},
		},
		Nodes: []impact.Node{
			{ID: "s10", Source: "shop-frontend", Path: "src/pages/PayPage.vue", Symbol: "src/pages/PayPage.vue#PayPage", Via: via("s1", "call_resolved")},
			{ID: "s11", Source: "shop-backend", Path: "src/services/deposit.ts", Symbol: "src/services/deposit.ts#useDeposit", Via: via("f3", "call_resolved")},
			{ID: "s12", Source: "shop-backend", Path: "src/services/report.ts", Symbol: "src/services/report.ts#monthly", Via: via("s4", "db")},
			{ID: "s13", Source: "shop-backend", Path: "src/services/report.ts", Symbol: "src/services/report.ts#daily", Via: via("s4", "db")},
			{ID: "s14", Source: "shop-backend", Path: "src/services/receipt.ts", Symbol: "src/services/receipt.ts#print", Via: via("s11", "call_resolved")},
		},
		Tests: impact.Tests{Files: []impact.Node{
			{ID: "f20", Source: "shop-backend", Path: "test/report.spec.ts", Via: via("s12", "import")},
		}},
	}
	a := &Answer{Status: "ok", Items: []Sentence{
		{Section: "summary", Text: "요약", Refs: []int{1}},
		{Section: "impact", Area: "결제 화면", Text: "결제 화면", Refs: []int{1, 2}},
		{Section: "decide", Area: "선수금 잔액", Text: "선수금", Refs: []int{3}},
		{Section: "risk", Area: "월 매출 보고", Text: "보고", Refs: []int{4, 5}},
		{Section: "test", Area: "월 매출 보고", Text: "테스트", Refs: []int{8}},
		{Section: "impact", Area: "영수증", Text: "영수증", Refs: []int{6}},
		{Section: "impact", Area: "설정 열 목록", Text: "열 목록", Refs: []int{7}},
		{Section: "impact", Area: "매출 화면", Text: "매출", Refs: []int{9}},
		{Section: "people", Area: "결제 화면", Text: "사람", Refs: []int{1}},
	}, Evidence: []Ref{
		{N: 1, Node: "s1", Label: "shop-frontend/src/apis/pay.ts#postPay"},
		{N: 2, Node: "s10", Label: "shop-frontend/src/pages/PayPage.vue#PayPage [컴포넌트 pay]"},
		{N: 3, Node: "s11", Label: "shop-backend/src/services/deposit.ts#useDeposit"},
		{N: 4, Node: "s12", Label: "shop-backend/src/services/report.ts#monthly"},
		// a value place: not a graph node, found by its file
		{N: 5, Node: "V1", Label: "shop-backend/src/services/report.ts"},
		{N: 6, Node: "s14", Label: "shop-backend/src/services/receipt.ts#print"},
		{N: 7, Node: "V2", Label: "shop-frontend/src/settings/columns.ts"},
		{N: 8, Node: "f20", Label: "shop-backend/test/report.spec.ts"},
		// a repository with no node in the graph
		{N: 9, Node: "V3", Label: "shop-web/app/revenue/Summary.ts"},
	}}
	return g, a
}

func TestFlowOf(t *testing.T) {
	g, a := flowFixture()
	f := flowOf(g, a)
	if f == nil {
		t.Fatal("flowOf = nil")
	}
	wantStations := []Station{
		{Layer: LayerUI, Names: []string{"postPay"}, Code: []string{"shop-frontend:src/apis/pay.ts#postPay"}},
		{Layer: LayerServer, Names: []string{"payRoute", "pay.ts"}, Code: []string{"shop-backend:src/routes/pay.ts#payRoute", "shop-backend:src/services/pay.ts"}},
		{Layer: LayerData, Names: []string{"payments"}, Code: []string{"shop-backend:src/lib/schema/tables.ts#payments"}},
	}
	if !reflect.DeepEqual(f.Stations, wantStations) {
		t.Errorf("stations = %+v, want %+v", f.Stations, wantStations)
	}
	want := []FlowArea{
		// holds the changed request itself: starts at the screen station
		{Name: "결제 화면", Station: LayerUI, Kind: LinkCode, Start: true, Layer: LayerUI},
		// the service calls it
		{Name: "선수금 잔액", Station: LayerServer, Kind: LinkCode, Layer: LayerServer},
		// reads the table (its test through it): a dashed branch off the data station
		{Name: "월 매출 보고", Station: LayerData, Kind: LinkTable, Layer: LayerServer},
		// reached through the deposit area's code, not a station
		{Name: "영수증", Layer: LayerServer, Links: []AreaLink{{From: "선수금 잔액", Kind: LinkCode, N: 1}}},
		// cited, never reached by the walk
		{Name: "설정 열 목록", Layer: LayerUI},
		{Name: "매출 화면", Layer: LayerUI},
	}
	if !reflect.DeepEqual(f.Areas, want) {
		t.Errorf("areas =\n%+v\nwant\n%+v", f.Areas, want)
	}
}

func TestFlowOfNoAreas(t *testing.T) {
	g, a := flowFixture()
	for i := range a.Items {
		a.Items[i].Area = ""
	}
	if f := flowOf(g, a); f != nil {
		t.Errorf("flowOf without areas = %+v, want nil (an older answer)", f)
	}
	if f := flowOf(impact.Graph{}, a); f != nil {
		t.Errorf("flowOf without seeds = %+v, want nil", f)
	}
}

func TestFlowLayer(t *testing.T) {
	f := newFlowGraph(impact.Graph{Seeds: []impact.Node{
		{ID: "a", Source: "app", Path: "src/a.tsx"}, {ID: "b", Source: "app", Path: "src/b.tsx"}, {ID: "c", Source: "app", Path: "src/c.ts"},
		{ID: "d", Source: "api", Path: "src/d.go"},
	}})
	for _, c := range []struct{ src, path, want string }{
		{"app", "src/c.ts", LayerUI},                  // half its files here are screens
		{"api", "src/orders/handler.go", LayerServer}, // plain server code
		{"api", "migrations/0003_points.sql", LayerData},
		{"api", "internal/db/schema.go", LayerData},
		{"api", "src/views/list.vue", LayerUI},
		{"my-web", "src/schemas/form.ts", LayerUI}, // a front end's form schema is not a table
	} {
		if got := f.layerOf(c.src, c.path); got != c.want {
			t.Errorf("layerOf(%s, %s) = %s, want %s", c.src, c.path, got, c.want)
		}
	}
}
