package ask

import (
	"reflect"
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

// 같은 요청을 보내는 다른 입력 화면의 "#n" 도 E 번호로 바뀌고, 모델에게는 사슬 뒤에 함께 보인다.
func TestLinkFlowScreens(t *testing.T) {
	flowItems := []Item{{Evidence: itemEvidence("A.vue", 1)}, {Evidence: itemEvidence("B.vue", 5)}}
	items := []Item{{Ref: "E1", Evidence: itemEvidence("A.vue", 1)}, {Ref: "E2", Evidence: itemEvidence("B.vue", 5)}}
	pf := &PackFlow{
		Steps:   []FlowStep{{ID: "s0", Kind: "screen", Label: "A.vue", Ref: "#0", Caller: true}},
		Screens: []FlowScreen{{Label: "A.vue", Ref: "#0", Main: true}, {Label: "B.vue", Ref: "#1"}, {Label: "C.vue", Ref: "#7"}},
	}
	linkFlow(pf, flowItems, items)
	if pf.Screens[0].Ref != "E1" || pf.Screens[1].Ref != "E2" || pf.Screens[2].Ref != "" {
		t.Fatalf("screen refs %+v", pf.Screens)
	}
	p := flowPrompt(pf)
	for _, want := range []string{"Other screens sending the same request", "- screen B.vue [E2]", "- screen C.vue\n"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
	if _, others, _ := strings.Cut(p, "Other screens"); strings.Contains(others, "A.vue") {
		t.Errorf("the picked screen is the chain's first step, not another screen:\n%s", p)
	}
	// 대표 화면 하나뿐이면 다른 화면 목록은 없다
	if p := flowPrompt(&PackFlow{Screens: pf.Screens[:1]}); strings.Contains(p, "Other screens") {
		t.Errorf("one screen: %s", p)
	}
}

// 화면을 여는 곳: 페이지(views/ 등) 먼저, 나머지는 원래 순서, 최대 screenEntryMax 개.
func TestEntryOrder(t *testing.T) {
	got := entryOrder([]string{"src/components/A.vue", "src/components/B.vue", "src/views/P.vue", "src/features/C.vue", "src/components/D.vue", "src/pages/Q.vue"})
	want := []string{"src/views/P.vue", "src/pages/Q.vue", "src/components/A.vue", "src/components/B.vue"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("entryOrder = %v, want %v", got, want)
	}
	if len(entryOrder(nil)) != 0 {
		t.Fatal("no entries")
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
		// the verb said first is the question's: changing, then where it is stored
		{"주문 상태가 어떻게 바뀌고 어디에 저장돼?", "PATCH /shop/orders/:id"},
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
		{"DELETE /order-tags/orders/:id", intentRemove, 1},
		{"DELETE /orders/:id", intentRemove, 2},
		{"POST /new-orders", intentCreate, 2},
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
	seeds, hit, _ := featureSeeds(features, terms, q)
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

// 화면 낱말로만 맞은 기능(이름엔 질문 낱말이 없다)은 이름이 질문 낱말을 담은 기능보다 앞서지 않는다.
// 질문의 동사 명사("접수하면")가 기능 이름의 낱말이면 그 기능의 주 API 가 그 일을 하는 API 다.
func TestFeatureSeedsNameOverScreenWords(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "환자", Terms: []string{"환자", "patient"}}, {Key: "접수", Terms: []string{"접수", "reception"}}}
	q := "환자를 접수하면 무슨 일이 일어나?"
	features := []flow.Feature{
		{ID: "nhic", Name: "단보 자격조회", Named: true, Words: []string{"자격", "접수", "환자"}, Main: "erp:POST /m2/get-data",
			Routes: []flow.FeatureRoute{{Key: "erp:POST /m2/get-data", Label: "POST /m2/get-data", Target: "erp:src/nhic.ts#get"}}},
		{ID: "unassigned", Name: "접수", Named: true, Main: "erp:GET /appointments/unassigned",
			Routes: []flow.FeatureRoute{{Key: "erp:GET /appointments/unassigned", Label: "GET /appointments/unassigned", Target: "erp:src/appt.ts#list"}}},
		{ID: "waiting", Name: "접수 대기", Named: true, Main: "erp:POST /waiting",
			Routes: []flow.FeatureRoute{{Key: "erp:POST /waiting", Label: "POST /waiting", Target: "erp:src/waiting.ts#create"},
				{Key: "erp:POST /waiting/:id/call", Label: "POST /waiting/:id/call", Target: "erp:src/waiting.ts#call"}}},
	}
	_, hit, mains := featureSeeds(features, terms, q)
	if nhic, waiting := hit["erp:POST /m2/get-data"], hit["erp:POST /waiting"]; !(waiting > nhic && nhic > 0) {
		t.Errorf("named %d > screen words only %d > 0", waiting, nhic)
	}
	if !mains["erp:POST /waiting"] || mains["erp:POST /waiting/:id/call"] || mains["erp:POST /m2/get-data"] {
		t.Errorf("mains %v: the feature the question's verb names", mains)
	}
}

// Each name word the question does not hold narrows the feature: 「비공제 접수
// 등록」 (two of them) weighs less than 「접수 대기」 (one) for "접수하면".
func TestFeatureSeedsMoreUnaskedWordsWeighLess(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "환자", Terms: []string{"환자", "patient"}}, {Key: "접수", Terms: []string{"접수", "reception"}}}
	q := "환자를 접수하면 무슨 일이 일어나?"
	features := []flow.Feature{
		{ID: "nonbenefit-intake", Name: "비공제 접수 등록", Named: true, Main: "erp:POST /nonbenefit-intake/reception",
			Routes: []flow.FeatureRoute{{Key: "erp:POST /nonbenefit-intake/reception", Label: "POST /nonbenefit-intake/reception", Target: "erp:src/intake.ts#reception"}}},
		{ID: "waiting", Name: "접수 대기", Named: true, Main: "erp:POST /waiting",
			Routes: []flow.FeatureRoute{{Key: "erp:POST /waiting", Label: "POST /waiting", Target: "erp:src/waiting.ts#create"}}},
	}
	_, hit, _ := featureSeeds(features, terms, q)
	if waiting, intake := hit["erp:POST /waiting"], hit["erp:POST /nonbenefit-intake/reception"]; !(waiting > intake && intake > 0) {
		t.Errorf("one unasked word %d > two %d > 0", waiting, intake)
	}
}

// A name saying the question's own verb (「수리 저장」 for "어디에 저장돼?")
// counts that word, so it leads a name holding only its nouns (「수리 기록」,
// whose POST issues a record document); a verb of a part of the question
// ("지정하는 필드를 추가하면": the verb is 추가) names nothing.
func TestFeatureSeedsNameSaysTheQuestionsVerb(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "수리", Terms: []string{"수리", "overhaul"}}, {Key: "기록", Terms: []string{"기록", "record"}},
		{Key: "남기", Terms: []string{"남기"}}, {Key: "저장", Terms: []string{"저장", "save"}}}
	q := "수리 기록 남기는 건 어떻게 돼? 어떤 값들을 넣고 어디에 저장돼?"
	features := []flow.Feature{
		{ID: "record", Name: "수리 기록", Named: true, Main: "erp:POST /record",
			Routes: []flow.FeatureRoute{{Key: "erp:POST /record", Label: "POST /record", Target: "erp:src/documents.ts#record"}}},
		{ID: "save", Name: "수리 저장", Named: true, Main: "erp:POST /:rid/save",
			Routes: []flow.FeatureRoute{{Key: "erp:POST /:rid/save", Label: "POST /:rid/save", Target: "erp:src/record.ts#save"}}},
	}
	_, hit, mains := featureSeeds(features, terms, q)
	if save, record := hit["erp:POST /:rid/save"], hit["erp:POST /record"]; save <= record {
		t.Errorf("the name with the question's verb %d <= the nouns only %d", save, record)
	}
	if !mains["erp:POST /:rid/save"] {
		t.Errorf("mains %v", mains)
	}
	terms = []flow.SeedTerm{{Key: "예약", Terms: []string{"예약"}}, {Key: "지정", Terms: []string{"지정"}}, {Key: "추가", Terms: []string{"추가"}}}
	q = "예약에 담당 정비사를 지정하는 필드를 추가하면 어디가 영향을 받아?"
	features = []flow.Feature{{ID: "attending-physician", Name: "주치의 지정", Named: true, Main: "erp:PATCH /attending-physician",
		Routes: []flow.FeatureRoute{{Key: "erp:PATCH /attending-physician", Label: "PATCH /attending-physician", Target: "erp:src/ap.ts#set"}}}}
	if _, hit, _ := featureSeeds(features, terms, q); hit["erp:PATCH /attending-physician"] != 0 {
		t.Errorf("a verb of a part of the question named 주치의 지정: %d", hit["erp:PATCH /attending-physician"])
	}
}

// One word of a path stands for one of the question's words: "chart" in
// /chart/record-llm is 수리 or 차트, not both (it outscored /record/:rid/save).
func TestCoveredByOneWordOneTerm(t *testing.T) {
	terms := []flow.SeedTerm{
		{Key: "수리", Terms: []string{"chart", "medical", "overhaul", "수리"}},
		{Key: "차트", Terms: []string{"chart", "차트"}},
		{Key: "기록", Terms: []string{"record", "기록"}},
	}
	both := coveredBy(terms, "POST /chart/record-llm", true)
	one := coveredBy(terms[:1], "POST /chart", true) + coveredBy(terms[2:], "POST /record", true)
	if both > 10+3+10+1 {
		t.Fatalf("chart counted twice: %d (one each: %d)", both, one)
	}
	if got := coveredBy(terms, "POST /medical/chart/record", true); got != 13+12+11 {
		t.Fatalf("three words, three terms: got %d", got)
	}
	// 청구서 says 청구 again: both stand on the one "chunggu"
	nested := []flow.SeedTerm{
		{Key: "청구", Terms: []string{"chunggu", "청구"}},
		{Key: "청구서", Terms: []string{"chunggu", "invoice", "청구서"}},
	}
	if got := coveredBy(nested, "POST /chunggu/sam/:id", true); got != 12+11 {
		t.Fatalf("nested concepts share the word: got %d", got)
	}
}

// A group shares only within itself: 정비실 holds 정비 but not 베드, so
// "overhaul-room" (정비실) and "overhauls" (베드) are two words.
func TestCoveredByNestedGroupOnly(t *testing.T) {
	terms := []flow.SeedTerm{
		{Key: "정비실", Terms: []string{"overhaul-room", "정비실"}},
		{Key: "베드", Terms: []string{"overhaul", "overhauls", "베드"}},
		{Key: "정비", Terms: []string{"정비"}},
	}
	if got := coveredBy(terms, "PUT /overhaul-room-tv", true); got != 13 {
		t.Fatalf("overhaul-room is 정비실 only: got %d", got)
	}
	if got := coveredBy(terms, "PUT /overhauls/patients/:id", true); got != 12 {
		t.Fatalf("overhauls is 베드: got %d", got)
	}
}

// TestCommonConceptWeighsHalfInAPath: a concept whose word sits in a large
// share of the API paths ("patients" in an ERP) says half as much of which API
// a question is about, so a path saying the question's own subject
// ("/waiting") is not outweighed by one only carrying the common word.
func TestCommonConceptWeighsHalfInAPath(t *testing.T) {
	terms := []flow.SeedTerm{
		{Key: "대기", Terms: []string{"waiting", "대기"}, Weight: 1},
		{Key: "환자", Terms: []string{"patient", "환자"}, Weight: 1},
		{Key: "수금", Terms: []string{"receipt", "수금"}, Weight: 1},
	}
	plain := coveredBy(terms, "POST /patients/:pid/receipt", true)
	terms[1].Common = true
	if got := coveredBy(terms, "POST /patients/:pid/receipt", true); got >= plain {
		t.Fatalf("common concept still weighs fully: %d (plain %d)", got, plain)
	}
	if coveredBy(terms, "POST /patients/:pid/receipt", true) > coveredBy(terms, "PATCH /waiting/:id", true)+coveredBy(terms, "x receipt", true) {
		t.Fatal("the common word outweighs a subject word")
	}
	if got := coveredBy(terms, "환자 접수", false); got != coveredBy([]flow.SeedTerm{terms[0], {Key: "환자", Terms: []string{"patient", "환자"}, Weight: 1}, terms[2]}, "환자 접수", false) {
		t.Fatalf("a common concept weighs fully outside a path, got %d", got)
	}
}

// 질문 낱말로 이름이 다 덮이는 버튼(「예약 취소」)이 부르는 쓰기 API 는, 동사를 말하는 기능 이름이 없어도
// 질문 낱말을 더 담은 다른 기능(「예약 변경 이력」)의 API 보다 앞선다. 한 낱말 버튼(「취소」)은 세지 않는다.
func TestFeatureSeedsButtonName(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "cancel", Terms: []string{"cancel", "취소"}, Weight: 2}, {Key: "예약", Terms: []string{"appointment", "예약"}, Weight: 1},
		{Key: "이력", Terms: []string{"history", "이력"}, Weight: 1}}
	q := "예약 cancel 하면 이력엔 뭐가 남아?"
	features := []flow.Feature{
		{ID: "appointment", Name: "예약", Named: true, Main: "erp:POST /appointments",
			Routes: []flow.FeatureRoute{{Key: "erp:POST /appointments", Label: "POST /appointments", Target: "erp:src/appt.ts#create"},
				{Key: "erp:PATCH /appointments/:id", Label: "PATCH /appointments/:id", Target: "erp:src/appt.ts#patch"},
				{Key: "erp:GET /appointments/:id", Label: "GET /appointments/:id", Target: "erp:src/appt.ts#get"},
				{Key: "erp:DELETE /appointments/:id/memo", Label: "DELETE /appointments/:id/memo", Target: "erp:src/appt.ts#memo"}},
			Journeys: []flow.FeatureJourney{
				{ID: "j1", Actions: []string{"예약 취소"}, Routes: []string{"erp:GET /appointments/:id", "erp:PATCH /appointments/:id"}},
				{ID: "j2", Actions: []string{"취소"}, Routes: []string{"erp:DELETE /appointments/:id/memo"}},
			}},
		{ID: "history", Name: "예약 변경 이력", Named: true, Main: "erp:GET /appointments/:id/history",
			Routes: []flow.FeatureRoute{{Key: "erp:GET /appointments/:id/history", Label: "GET /appointments/:id/history", Target: "erp:src/appt.ts#history"}}},
	}
	seeds, hit, _ := featureSeeds(features, terms, q)
	patch, history := hit["erp:PATCH /appointments/:id"], hit["erp:GET /appointments/:id/history"]
	if !(patch > history && history > 0) {
		t.Errorf("button 예약 취소 %d > 예약 변경 이력 %d > 0", patch, history)
	}
	if sd := seeds["erp:PATCH /appointments/:id"]; seedKey(sd) != "erp:PATCH /appointments/:id" {
		t.Errorf("seed %+v", sd)
	}
	if hit["erp:GET /appointments/:id"] >= patch {
		t.Errorf("the button's read %d is not what it does (%d)", hit["erp:GET /appointments/:id"], patch)
	}
	if hit["erp:DELETE /appointments/:id/memo"] > hit["erp:POST /appointments"] {
		t.Errorf("a one-word button 취소 is no name: %v", hit)
	}
}

// TestNameCoverCompoundHead: a question word written as one compound whose
// last part is a word of the name (세부계산내역서 is a kind of 내역서) is
// that word, at half weight like a name word holding the term; the name
// word counts as covered.
func TestNameCoverCompoundHead(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "세부계산내역서", Terms: []string{"세부계산내역서"}, Weight: 1}}
	if got := nameCover(terms, "수리비 내역서 출력", "세부계산내역서 뽑으면 어디에 남아?"); got == 0 {
		t.Errorf("nameCover = 0, want the compound's head 내역서 to count")
	}
	if got := uncoveredWords(terms, "수리비 내역서 출력"); got != 2 {
		t.Errorf("uncoveredWords = %d, want 2 (수리비, 출력)", got)
	}
	if got := nameCover(terms, "수리비 세부내역서 발급", "세부계산내역서 뽑으면?"); got == 0 {
		t.Errorf("a name word sharing the compound's last part (세부내역서 / 내역서) counts too")
	}
	if got := nameCover(terms, "세부 설정", "세부계산내역서 뽑으면?"); got != 0 {
		t.Errorf("nameCover of a leading part = %d, want 0", got)
	}
}

// TestBareNamed: a question word no code spelling says (세부계산내역서) can
// only be matched by business names: the APIs of the features whose names
// say it are marked, not those of a feature matching only words a path says
// too (수리 → chart).
func TestBareNamed(t *testing.T) {
	terms := []flow.SeedTerm{
		{Key: "수리", Terms: []string{"chart", "medical", "수리"}},
		{Key: "세부계산내역서", Terms: []string{"세부계산내역서"}},
		{Key: "뽑으면", Terms: []string{"뽑으면"}},
		{Key: "이미", Terms: []string{"이미"}},
		{Key: "연번호", Terms: []string{"연번호"}},
	}
	features := []flow.Feature{
		{ID: "images", Name: "이미지 업로드", Named: true, Routes: []flow.FeatureRoute{{Key: "erp:POST /images"}}},
		{ID: "chart-numbers", Name: "차트 번호 표시", Named: true, Routes: []flow.FeatureRoute{{Key: "erp:PATCH /display/chart-numbers"}}},
		{ID: "statement", Name: "수리비 내역서 출력", Named: true, Routes: []flow.FeatureRoute{{Key: "erp:POST /medical-statement"}}},
		{ID: "chart", Name: "미수금·수리영수증", Named: true, Routes: []flow.FeatureRoute{{Key: "erp:PUT /chart/:id/unpaid-amount"}}},
		{ID: "code", Name: "내역서", Routes: []flow.FeatureRoute{{Key: "erp:GET /x"}}},
	}
	features = append(features, flow.Feature{ID: "ai-named", Name: "수리비 세부내역서 발급", Named: true, Routes: []flow.FeatureRoute{{Key: "erp:POST /patients/:pid/medical-statement"}}})
	got := bareNamed(features, terms, "수리비 세부계산내역서 뽑으면 이미 연번호")
	if !got["erp:POST /medical-statement"] || !got["erp:POST /patients/:pid/medical-statement"] || got["erp:PUT /chart/:id/unpaid-amount"] || got["erp:GET /x"] || got["erp:POST /images"] || got["erp:PATCH /display/chart-numbers"] {
		t.Errorf("bareNamed = %v", got)
	}
	if got := bareNamed(features, terms[:1], "수리"); len(got) != 0 {
		t.Errorf("no code-less word: %v", got)
	}
	features = append(features, flow.Feature{ID: "refusal", Name: "수신거부", Named: true, Routes: []flow.FeatureRoute{{Key: "crm:POST /refusals"}}})
	pinned := []flow.SeedTerm{{Key: "수신거부", Terms: []string{"refusal", "수신거부"}, Loose: true, Pinned: map[string]bool{"crm:POST /refusals": true}}}
	if got := bareNamed(features, pinned, "수신거부 하면?"); !got["crm:POST /refusals"] || len(got) != 1 {
		t.Errorf("a pinned word's APIs: %v", got)
	}
	if got := bareNamed(features, pinned, "현황판엔 어떻게 수신거부돼?"); len(got) != 0 {
		t.Errorf("the question's verb names no feature: %v", got)
	}
	if got := bareNamed(features, pinned, "문자 발송하면 어떻게 돼? 수신거부는?"); len(got) != 0 {
		t.Errorf("a word of a later sentence: %v", got)
	}
	// a pinned or code-less word naming a feature of other things the
	// question does not say: 안내 of 「약관 안내 조회」, 현황판 of 「대기 현황판」
	others := []flow.Feature{
		{ID: "terms", Name: "약관 안내 조회", Named: true, Routes: []flow.FeatureRoute{{Key: "auth:GET /terms"}}},
		{ID: "tv", Name: "대기 현황판", Named: true, Routes: []flow.FeatureRoute{{Key: "erp:PUT /overhaul-room-tv"}}},
	}
	notice := []flow.SeedTerm{
		{Key: "안내", Terms: []string{"notice", "안내"}, Loose: true, Pinned: map[string]bool{"auth:GET /terms": true}},
		{Key: "현황판", Terms: []string{"현황판"}},
	}
	if got := bareNamed(others, notice, "문자(예약 안내) 보내고 정비실 현황판은 어떻게 돌아가?"); len(got) != 0 {
		t.Errorf("a name of other things: %v", got)
	}
	if got := bareNamed(others, notice, "약관 안내는 어떻게 돼?"); !got["auth:GET /terms"] {
		t.Errorf("a name the question says: %v", got)
	}
	// the question's compound names a kind of the name's thing: its first
	// part stands for the name's other words (현금영수증, 「수리비 납입 영수증」)
	receipt := []flow.Feature{{ID: "receipt", Name: "수리비 납입 영수증", Named: true, Routes: []flow.FeatureRoute{{Key: "erp:POST /medical-payment-receipt"}}}}
	cash := []flow.SeedTerm{{Key: "현금영수증", Terms: []string{"현금영수증"}}}
	if got := bareNamed(receipt, cash, "현금영수증 발급 기능을 살리려면?"); !got["erp:POST /medical-payment-receipt"] {
		t.Errorf("a kind of the name's thing: %v", got)
	}
}

// TestPinTerms: a word whose code names are only a guess (Loose) and that is
// a whole word of at most pinMax named features' names (부도 in 「예약 부도
// 처리」) speaks only for those features' APIs; a word of many names (예약),
// an action word (처리), a word with sure code names, or a code-word name do
// not pin.
func TestPinTerms(t *testing.T) {
	route := func(k string) []flow.FeatureRoute { return []flow.FeatureRoute{{Key: k}} }
	features := []flow.Feature{
		{ID: "no-show", Name: "예약 부도 처리", Named: true, Routes: route("erp:POST /appointments/:id/no-show")},
		{ID: "a", Name: "예약 등록", Named: true, Routes: route("erp:POST /appointments")},
		{ID: "b", Name: "예약 변경", Named: true, Routes: route("erp:PATCH /appointments/:id")},
		{ID: "c", Name: "예약 취소", Named: true, Routes: route("erp:DELETE /appointments/:id")},
		{ID: "code", Name: "부도", Routes: route("erp:GET /x")},
		{ID: "decoction", Name: "도장 주문", Named: true, Routes: route("erp:POST /decoctions")},
	}
	terms := []flow.SeedTerm{
		{Key: "부도", Terms: []string{"appointments", "부도"}, Loose: true},
		{Key: "예약", Terms: []string{"appointment", "예약"}, Loose: true},
		{Key: "처리", Terms: []string{"process", "처리"}, Loose: true},
		{Key: "등록", Terms: []string{"register", "등록"}},
		{Key: "도장", Terms: []string{"decoction", "도장"}},
	}
	got := pinTerms(features, terms)
	if !reflect.DeepEqual(got[0].Pinned, map[string]bool{"erp:POST /appointments/:id/no-show": true}) {
		t.Errorf("부도 pinned %v", got[0].Pinned)
	}
	for _, i := range []int{1, 2, 3, 4} {
		if got[i].Pinned != nil {
			t.Errorf("%s pinned %v", got[i].Key, got[i].Pinned)
		}
	}
	if terms[0].Pinned != nil {
		t.Errorf("pinTerms changed its input")
	}
	// termsFor: the pinned word says nothing of another API
	other := termsFor(got, "erp:PATCH /appointments/:id")
	if other[0].Terms != nil || got[0].Terms == nil || len(termsFor(got, "erp:POST /appointments/:id/no-show")[0].Terms) == 0 {
		t.Errorf("termsFor: %v / %v", other[0].Terms, got[0].Terms)
	}
}

// TestNameCoverVerbBesideNoun: the question's verb (저장돼?) said by a word
// of the name counts double only beside a word of what it acts on: 「수리
// 저장」 for "수리 기록 저장돼?" outweighs the same name for "약속견적은
// 어떻게 저장돼?", where only the verb is shared.
// TestNameCoverOtherOperation: the question's verb counts double in a name
// doing it (「접수 대기」 for "환자를 접수하면"), not in one ending in another
// action word whose things it only says (「접수 환자 선택」).
func TestNameCoverOtherOperation(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "환자", Terms: []string{"patient", "환자"}}, {Key: "접수", Terms: []string{"reception", "접수"}}}
	q := "환자를 접수하면 무슨 일이 일어나?"
	want := intentOf(q)
	_, doing := preScore("POST /waiting", terms, want, nameCover(terms, "접수 대기", q), true)
	_, other := preScore("GET /appointments/unassigned-candidates", terms, want, nameCover(terms, "접수 환자 선택", q), true)
	if other >= doing {
		t.Errorf("「접수 환자 선택」 %d over 「접수 대기」 %d", other, doing)
	}
}

func TestNameCoverVerbBesideNoun(t *testing.T) {
	save := flow.SeedTerm{Key: "저장", Terms: []string{"save", "저장"}}
	with := nameCover([]flow.SeedTerm{{Key: "수리", Terms: []string{"수리"}}, {Key: "기록", Terms: []string{"기록"}}, save}, "수리 저장", "수리 기록 저장돼?")
	alone := nameCover([]flow.SeedTerm{{Key: "약속견적", Terms: []string{"약속견적"}}, save}, "수리 저장", "약속견적은 어떻게 저장돼?")
	if alone >= with/2 {
		t.Errorf("verb alone %d, beside its noun %d", alone, with)
	}
	if nounNamed([]flow.SeedTerm{{Key: "약속견적", Terms: []string{"약속견적"}}, save}, []string{"수리", "저장"}, "약속견적은 어떻게 저장돼?") {
		t.Errorf("nounNamed: only the verb is shared")
	}
}

// TestLegacyAPI: an API under a compat, legacy or deprecated path part
// (bare or a route group) is kept for old clients; a word merely holding
// one is not.
func TestLegacyAPI(t *testing.T) {
	for key, want := range map[string]bool{
		"umami:POST /compat/api/reports/funnel":     true,
		"app:GET /api/legacy/users":                 true,
		"app:GET /(deprecated)/v1/items":            true,
		"app:POST /api/websites/:websiteId/funnels": false,
		"app:GET /api/compatibility":                false,
		"app":                                       false,
	} {
		if got := legacyAPI(key); got != want {
			t.Errorf("%s: got %v want %v", key, got, want)
		}
	}
}
