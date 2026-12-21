package impactask

import (
	"reflect"
	"testing"

	"github.com/forgen-team/atlas/internal/impact"
)

// 영향받는 곳 전체 목록(2026-12-11 오너: "문제가 생길 수 있으면 그건 전부 확인하는게 맞아"): 바뀌는 코드·분석이 닿은 파일·답만 근거로 든 파일을
// 파일 하나에 한 줄로 빠짐없이. 테스트 파일은 곳이 아니라 곳 옆의 「테스트 있음/없음」이고, 접어 둔 곳(More)은 답이 들지 않으면 수만 센다.
// 테스트 있음 = 테스트 파일에서 호출 사슬을 거슬러 닿는 파일(pay.ts 는 deposit.test.ts → refund → useDeposit → postPay).
// 다른 저장소 = 분석이 그 저장소에 하나도 닿지 않고 답만 드는 곳(HTTP 로 닿은 백엔드는 서버 묶음).
// 고칠 곳 = 바뀌는 코드 또는 답의 「고칠 곳」 문장이 든 코드. 순서는 고칠 곳 → 문제 많은 곳 → 근거 많은 곳 → 분석 순.
func TestPlacesOf(t *testing.T) {
	e := newEnv(t)
	db := e.ws.DB()
	for _, p := range [][2]string{{"ID_A", "Alice"}, {"ID_B", "Bob"}, {"ID_C", "Carol"}} {
		if _, err := db.Exec(`INSERT INTO identities (id, workspace_id, display_name) VALUES (?, ?, ?)`, p[0], e.ws.ID, p[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, o := range []struct {
		subject, who, window string
		share                float64
	}{
		{"BE:src/services/deposit.ts", "ID_A", "90d", 0.3}, {"BE:src/services/deposit.ts", "ID_B", "90d", 0.6}, {"BE:src/services/deposit.ts", "ID_C", "90d", 0.1},
		// no recent owner: the next window
		{"FE:src/pages/PayPage.vue", "ID_C", "365d", 1},
	} {
		if _, err := db.Exec(`INSERT INTO metrics (workspace_id, subject_kind, subject_id, name, value, window, params_json, computed_at, snapshot_group)
			VALUES (?, 'file', ?, 'ownership', ?, ?, ?, '2026-01-02', 'g')`, e.ws.ID, o.subject, o.share, o.window, `{"identity":"`+o.who+`"}`); err != nil {
			t.Fatal(err)
		}
	}
	g := impact.Graph{
		Seeds: []impact.Node{{ID: "s1", SourceID: "FE", Source: "shop-frontend", Path: "src/apis/pay.ts", Symbol: "src/apis/pay.ts#postPay"}},
		Nodes: []impact.Node{
			{ID: "s10", SourceID: "FE", Source: "shop-frontend", Path: "src/pages/PayPage.vue", Via: &impact.Via{From: "s1", Kind: "import"}},
			{ID: "s11", SourceID: "BE", Source: "shop-backend", Path: "src/services/deposit.ts", Symbol: "src/services/deposit.ts#useDeposit",
				Via: &impact.Via{From: "s1", Kind: "http", Detail: "POST /pay → /pay"}},
			{ID: "s12", SourceID: "BE", Source: "shop-backend", Path: "src/services/deposit.ts", Symbol: "src/services/deposit.ts#refund", Via: &impact.Via{From: "s11", Kind: "call_resolved"}},
			{ID: "s13", SourceID: "BE", Source: "shop-backend", Path: "src/schema/tables.ts", Via: &impact.Via{From: "s11", Kind: "db"}},
		},
		More: []impact.Node{
			{ID: "s20", SourceID: "BE", Source: "shop-backend", Path: "src/report/monthly.ts", Via: &impact.Via{From: "s13", Kind: "db"}},
			{ID: "s21", SourceID: "BE", Source: "shop-backend", Path: "src/report/weekly.ts", Via: &impact.Via{From: "s13", Kind: "db"}},
		},
		Tests: impact.Tests{Files: []impact.Node{
			{ID: "t1", SourceID: "BE", Source: "shop-backend", Path: "src/services/deposit.test.ts", Test: true, Via: &impact.Via{From: "s12", Kind: "import"}},
		}},
	}
	a := &Answer{Status: "ok", Items: []Sentence{
		{Section: "summary", Text: "요약", Refs: []int{1}},
		{Section: "impact", Area: "결제 화면", Text: "화면에 칸", Refs: []int{2}},
		{Section: "risk", Area: "선수금 잔액", Text: "위험", Refs: []int{3}},
		{Section: "decide", Area: "선수금 잔액", Text: "정할 것", Refs: []int{3, 4}},
		{Section: "risk", Area: "월 매출", Text: "접어 둔 곳의 위험", Refs: []int{5}},
		{Section: "risk", Area: "통계", Text: "다른 저장소", Refs: []int{6}},
		{Section: "people", Text: "사람", Refs: []int{7}},
	}, Evidence: []Ref{
		{N: 1, Node: "s1", Label: "shop-frontend/src/apis/pay.ts#postPay"},
		{N: 2, Node: "s10", Label: "shop-frontend/src/pages/PayPage.vue"},
		{N: 3, Node: "s11", Label: "shop-backend/src/services/deposit.ts#useDeposit"},
		{N: 4, Node: "s12", Label: "shop-backend/src/services/deposit.ts#refund"},
		{N: 5, Node: "s20", Label: "shop-backend/src/report/monthly.ts"},
		// a value place in a repository the walk never reached: only the answer names it
		{N: 6, Node: "V1", Label: "stats-web/app/Revenue.tsx"},
		{N: 7, Node: "V2", Label: "shop-backend/src/people.ts"},
	}}
	a.Said = []SaidFile{{Source: "stats-web", Path: "app/Revenue.tsx"}, {Source: "shop-backend", Path: "src/report/weekly.ts"}, {Source: "shop-backend", Path: "src/mask.ts"}}
	p, err := placesOf(ctx, db, g, a)
	if err != nil {
		t.Fatal(err)
	}
	// a file the answer cites is a place already; the folded one is named here
	if want := a.Said[1:]; !reflect.DeepEqual(p.Said, want) {
		t.Errorf("said = %v, want %v", p.Said, want)
	}
	type row struct {
		file, layer     string
		other, fix, hit bool
		refs            int
		problems        []int
		tested          string
		owners          []string
	}
	var got []row
	for _, x := range p.List {
		got = append(got, row{x.Source + "/" + x.Path, x.Layer, x.Other, x.Fix, x.Reached, x.Refs, x.Problems, x.Tested, ownersNames(x.Owners)})
	}
	want := []row{
		{"shop-frontend/src/apis/pay.ts", LayerUI, false, true, true, 1, nil, "yes", []string{}},
		{"shop-frontend/src/pages/PayPage.vue", LayerUI, false, true, true, 1, nil, "no", []string{"Carol"}},
		{"shop-backend/src/services/deposit.ts", LayerServer, false, false, true, 2, []int{2, 3}, "yes", []string{"Bob", "Alice"}},
		{"shop-backend/src/report/monthly.ts", LayerServer, false, false, true, 1, []int{4}, "no", []string{}},
		{"stats-web/app/Revenue.tsx", LayerUI, true, false, false, 1, []int{5}, "no", []string{}},
		{"shop-backend/src/schema/tables.ts", LayerData, false, false, true, 0, nil, "no", []string{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("places =\n%+v\nwant\n%+v", got, want)
	}
	if p.Folded != 1 {
		t.Errorf("folded = %d, want 1 (weekly.ts: in More, cited by nothing)", p.Folded)
	}
	dep := p.List[2]
	if dep.Symbol != "src/services/deposit.ts#useDeposit" || dep.API != "POST /pay → /pay" || !reflect.DeepEqual(dep.Areas, []string{"선수금 잔액"}) {
		t.Errorf("deposit naming hints = %q %q %v", dep.Symbol, dep.API, dep.Areas)
	}
	// AI 없이 끝난 차례(답 없음)도 닿은 곳은 전부
	bare, err := placesOf(ctx, db, g, nil)
	if err != nil || len(bare.List) != 4 || bare.Folded != 2 {
		t.Errorf("no answer: %d places, folded %d, err %v; want 4 and 2", len(bare.List), bare.Folded, err)
	}
	// 실행이 지워졌거나 코드가 안 바뀐 차례는 목록이 없다
	tr := &Turn{State: StateDone, RunID: "gone", Answer: a}
	if err := turnPlaces(ctx, db, tr, map[string]*impact.Graph{"gone": nil}); err != nil || tr.Places != nil {
		t.Errorf("run gone: places = %+v, err %v", tr.Places, err)
	}
	nc := g
	nc.NoCodeChange = &impact.NoCodeChange{Files: 1}
	tr = &Turn{State: StateDone, RunID: "doc", Answer: a}
	if err := turnPlaces(ctx, db, tr, map[string]*impact.Graph{"doc": &nc}); err != nil || tr.Places != nil {
		t.Errorf("no code change: places = %+v, err %v", tr.Places, err)
	}
}
