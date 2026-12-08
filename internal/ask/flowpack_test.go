package ask

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/flow"
)

// 흐름 시작점 고르기의 낱말 맞추기: 영어는 낱말 단위(복수 허용), 한국어는 부분 문자열.
func TestHasTerm(t *testing.T) {
	cases := []struct {
		text, term string
		strict     bool
		want       bool
	}{
		{"post /auth/signing-secret", "signin", true, false},
		{"post /kiosk/login", "login", true, true},
		{"post /shop/appointments", "appointment", true, true},
		{"post /shop/v2/order-items", "orderitem", true, true},
		{"post /shop/v2/orders", "order", true, true},
		{"예약내역 쓰기", "예약", true, true},
		{"post /signing", "signin", false, true},
	}
	for _, c := range cases {
		if got := hasTerm(c.text, c.term, c.strict); got != c.want {
			t.Errorf("hasTerm(%q, %q, %v) = %v, want %v", c.text, c.term, c.strict, got, c.want)
		}
	}
}

// 경로 끝 자원이 질문 낱말이면(복수 포함) 그 자원의 API — 넓은 낱말(user)과 동작 낱말은 세지 않는다.
func TestResourceIs(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "예약", Terms: []string{"예약", "appointment"}}, {Key: "user", Terms: []string{"user"}}}
	cases := map[string]bool{
		"POST /shop/appointments":              true,
		"PATCH /shop/appointments/:id":         true,
		"POST /shop/appointments/:id/messages": false,
		"POST /users":                          false,
	}
	for label, want := range cases {
		if got := resourceIs(label, terms); got != want {
			t.Errorf("resourceIs(%q) = %v, want %v", label, got, want)
		}
	}
}

// 질문 낱말에 별칭(sign in → login)과 영어 어간이 붙는다.
func TestFlowTermsAliases(t *testing.T) {
	got := flowTerms([]Concept{{Key: "signin", Terms: []string{"signin"}}, {Key: "booking", Terms: []string{"booking"}, Ident: true}})
	if len(got) != 2 || !strings.Contains(strings.Join(got[0].Terms, ","), "login") {
		t.Fatalf("alias: %+v", got)
	}
	if got[1].Weight != 2 || !strings.Contains(strings.Join(got[1].Terms, ","), "book") {
		t.Fatalf("stem/weight: %+v", got[1])
	}
}

// 사슬 단계의 "#n" 은 근거 묶음의 E 번호로 바뀌고, 없는 번호는 지운다. 모델에게는 호출 순서대로 들여 쓴다.
func TestLinkFlowAndPrompt(t *testing.T) {
	flowItems := []Item{{Evidence: itemEvidence("a.ts", 1)}, {Evidence: itemEvidence("b.ts", 5)}}
	items := []Item{{Ref: "E1", Evidence: itemEvidence("a.ts", 1)}, {Ref: "E2", Evidence: itemEvidence("b.ts", 5)}}
	pf := &PackFlow{Steps: []FlowStep{
		{ID: "1", Kind: "route", Label: "POST /x", Ref: "#0"},
		{ID: "2", Parent: "1", Kind: "function", Label: "XService.create", Ref: "#1"},
		{ID: "3", Parent: "2", Kind: "table", Label: "x", Op: "insert", Ref: "#9"},
	}}
	linkFlow(pf, flowItems, items)
	if pf.Steps[0].Ref != "E1" || pf.Steps[1].Ref != "E2" || pf.Steps[2].Ref != "" {
		t.Fatalf("refs %+v", pf.Steps)
	}
	p := flowPrompt(pf)
	for _, want := range []string{"- route POST /x [E1]", "  - function XService.create [E2]", "    - table x (insert)"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
}

func itemEvidence(path string, line int) evidence.Evidence {
	return evidence.Evidence{Kind: evidence.KindCodeSpan, Locator: evidence.Locator{SnapshotID: "s1", Path: path, StartLine: line, EndLine: line + 3}}
}

func TestIntentPicksTheAPIOfTheVerb(t *testing.T) {
	cases := []struct {
		q, want string
	}{
		{"주문을 취소하면 어디가 바뀌어?", "PATCH /shop/orders/:id/cancel"},
		{"주문은 어떻게 저장돼?", "POST /shop/orders"},
		{"주문을 지우면?", "DELETE /shop/orders/:id"},
		{"주문 목록은 어디서 읽어?", "GET /shop/orders"},
		{"how does an order work", "POST /shop/orders"},
	}
	labels := []string{"GET /shop/orders/cancelled", "GET /shop/orders/deleted", "POST /shop/orders", "GET /shop/orders", "PATCH /shop/orders/:id", "PATCH /shop/orders/:id/cancel", "DELETE /shop/orders/:id"}
	for _, c := range cases {
		want := intentOf(c.q)
		best, top := "", -1
		for _, l := range labels {
			if s := want.score(l); s > top {
				best, top = l, s
			}
		}
		if best != c.want {
			t.Errorf("%q (%s): got %s, want %s", c.q, want, best, c.want)
		}
	}
}

// 경로 집중도: 질문 낱말이 든 마디는 +2, 질문의 동사 마디(만들기 질문의 new)는 +1, 다른 마디는 -1, 판 번호는 세지 않는다.
func TestPathFocus(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "주문", Terms: []string{"주문", "order"}}}
	cases := []struct {
		label string
		want  intent
		focus int
	}{
		{"POST /orders/new", intentCreate, 3},
		{"POST /orders", intentCreate, 2},
		{"POST /v2/orders", "", 2},
		{"POST /messages/push/order", intentCreate, 0},
		{"POST /messages/push/channel/order", intentCreate, -1},
		{"POST /orders/new", "", 1},
	}
	for _, c := range cases {
		if got := pathFocus(c.label, terms, c.want); got != c.focus {
			t.Errorf("pathFocus(%q, %q) = %d, want %d", c.label, c.want, got, c.focus)
		}
	}
	if got := dropVerb("POST /orders/new", intentCreate); got != "POST /orders" {
		t.Errorf("dropVerb = %q", got)
	}
	if got := dropVerb("POST /orders/new", intentRead); got != "POST /orders/new" {
		t.Errorf("dropVerb without the verb = %q", got)
	}
}

// 기능 이름으로 고르기: 경로가 질문 낱말을 말하지 않아도 업무 이름이 말하면 그 기능의 API 가 후보가 된다.
// 이름 낱말 그대로가 더 긴 낱말 속보다, 질문의 동사 명사("출고하면")가 목적어보다, 질문에 없는 낱말이 없는 이름이 있는 이름보다 무겁다.
func TestFeatureSeeds(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "주문", Terms: []string{"주문", "order"}}, {Key: "출고", Terms: []string{"출고", "shipment"}}}
	q := "주문을 출고하면 어떻게 돼?"
	features := []flow.Feature{
		{ID: "dispatch", Name: "출고", Named: true, Routes: []flow.FeatureRoute{{Key: "shop:POST /shop/dispatch", Label: "POST /shop/dispatch", Target: "shop:src/dispatch.ts#create"}}},
		{ID: "order", Name: "주문 정보", Named: true, Words: []string{"출고"}, Routes: []flow.FeatureRoute{{Key: "shop:POST /shop/orders", Label: "POST /shop/orders", Target: "shop:src/orders.ts#create"}}},
		{ID: "ledger", Name: "일별주문대장", Named: true, Routes: []flow.FeatureRoute{{Key: "shop:GET /shop/ledger", Label: "GET /shop/ledger", Target: "shop:src/ledger.ts#list"}}},
		{ID: "code", Name: "order", Routes: []flow.FeatureRoute{{Key: "shop:GET /shop/code", Label: "GET /shop/code"}}},
	}
	seeds, hit := featureSeeds(features, terms, q)
	if _, ok := seeds["shop:GET /shop/code"]; ok {
		t.Errorf("a code-word name is not a business name: %v", hit)
	}
	if sd := seeds["shop:POST /shop/dispatch"]; sd.Kind != flow.SeedAPI || sd.Label != "POST /shop/dispatch" || seedKey(sd) != "shop:POST /shop/dispatch" {
		t.Errorf("seed %+v", sd)
	}
	dispatch, order, ledger := hit["shop:POST /shop/dispatch"], hit["shop:POST /shop/orders"], hit["shop:GET /shop/ledger"]
	if !(dispatch > order && order > ledger && ledger > 0) {
		t.Errorf("weights dispatch %d > order %d > ledger %d > 0", dispatch, order, ledger)
	}
}
