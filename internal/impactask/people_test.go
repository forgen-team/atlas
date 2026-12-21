package impactask

import (
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/impact"
)

func ownersNames(os []Owner) []string {
	out := []string{}
	for _, o := range os {
		out = append(out, o.DisplayName)
	}
	return out
}

// 문제 줄(정할 것·위험)마다 그 줄이 가리키는 코드의 담당자를 붙이고, 사람 목록은 맡은 줄이 많은 순에 영역을 단다.
// 그래프에 없는 근거(값 자리 파일)는 라벨의 파일로 찾고, 문제가 아닌 줄(영향·테스트)에는 붙이지 않는다.
func TestOwnersPerProblem(t *testing.T) {
	e := newEnv(t)
	db := e.ws.DB()
	for _, p := range [][2]string{{"ID_A", "Alice"}, {"ID_B", "Bob"}, {"ID_C", "Carol"}} {
		if _, err := db.Exec(`INSERT INTO identities (id, workspace_id, display_name) VALUES (?, ?, ?)`, p[0], e.ws.ID, p[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, o := range []struct {
		subject, who string
		share        float64
	}{{"BE:src/services/deposit.ts", "ID_A", 0.8}, {"BE:src/services/deposit.ts", "ID_B", 0.2},
		{"BE:src/services/report.ts", "ID_B", 1}, {"FE:src/pages/PayPage.vue", "ID_C", 1}} {
		if _, err := db.Exec(`INSERT INTO metrics (workspace_id, subject_kind, subject_id, name, value, window, params_json, computed_at, snapshot_group)
			VALUES (?, 'file', ?, 'ownership', ?, '90d', ?, '2026-01-02', 'g')`, e.ws.ID, o.subject, o.share, `{"identity":"`+o.who+`"}`); err != nil {
			t.Fatal(err)
		}
	}
	g := impact.Graph{
		Seeds: []impact.Node{{ID: "s1", SourceID: "FE", Source: "shop-frontend", Path: "src/apis/pay.ts"}},
		Nodes: []impact.Node{
			{ID: "s10", SourceID: "FE", Source: "shop-frontend", Path: "src/pages/PayPage.vue"},
			{ID: "s11", SourceID: "BE", Source: "shop-backend", Path: "src/services/deposit.ts"},
		},
		AskPeople: []impact.AskPerson{{IdentityID: "ID_Z", DisplayName: "Zed"}},
	}
	a := &Answer{Status: "ok", Items: []Sentence{
		{Section: "summary", Text: "요약", Refs: []int{1}},
		{Section: "impact", Area: "결제 화면", Text: "화면", Refs: []int{1}},
		{Section: "decide", Area: "선수금 잔액", Text: "정할 것", Refs: []int{2}},
		{Section: "risk", Area: "월 매출 보고", Text: "위험", Refs: []int{3}},
		{Section: "risk", Area: "선수금 잔액", Text: "위험 둘", Refs: []int{2, 9}},
		{Section: "risk", Area: "설정", Text: "주인 없는 코드", Refs: []int{4}},
	}, Evidence: []Ref{
		{N: 1, Node: "s10", Label: "shop-frontend/src/pages/PayPage.vue"},
		{N: 2, Node: "s11", Label: "shop-backend/src/services/deposit.ts#useDeposit"},
		// a value place: not a graph node, found by its file
		{N: 3, Node: "V1", Label: "shop-backend/src/services/report.ts"},
		{N: 4, Node: "V2", Label: "shop-backend/src/settings.ts"},
	}}
	o, err := ownersOf(ctx, db, g, a)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{}, {}, {"Alice", "Bob"}, {"Bob"}, {"Alice", "Bob"}, {}}
	for i, w := range want {
		if got := ownersNames(o.ByItem[i]); !reflect.DeepEqual(got, w) {
			t.Errorf("item %d owners = %v, want %v", i, got, w)
		}
	}
	var people []string
	for _, p := range o.People {
		people = append(people, p.DisplayName+":"+strings.Join(p.Areas, ","))
	}
	if w := []string{"Bob:선수금 잔액,월 매출 보고", "Alice:선수금 잔액"}; !reflect.DeepEqual(people, w) {
		t.Errorf("people = %v, want %v", people, w)
	}
}

// 문제 줄의 코드에 담당자 기록이 없으면 줄은 비우고, 사람 목록은 실행 전체의 담당자(영역 없이)로 채운다. 실행이 없으면 Owners 도 없다.
func TestOwnersNone(t *testing.T) {
	e := newEnv(t)
	g := impact.Graph{
		Nodes:     []impact.Node{{ID: "s11", SourceID: "BE", Source: "shop-backend", Path: "src/services/deposit.ts"}},
		AskPeople: []impact.AskPerson{{IdentityID: "ID_Z", DisplayName: "Zed"}},
	}
	a := &Answer{Status: "ok", Items: []Sentence{{Section: "risk", Area: "선수금", Text: "위험", Refs: []int{1}}},
		Evidence: []Ref{{N: 1, Node: "s11", Label: "shop-backend/src/services/deposit.ts"}}}
	o, err := ownersOf(ctx, e.ws.DB(), g, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.ByItem) != 1 || len(o.ByItem[0]) != 0 {
		t.Errorf("byItem = %+v, want one empty line", o.ByItem)
	}
	if len(o.People) != 1 || o.People[0].DisplayName != "Zed" || len(o.People[0].Areas) != 0 {
		t.Errorf("people = %+v, want the run's owners without areas", o.People)
	}
	tr := &Turn{State: StateDone, RunID: "gone", Answer: a}
	if err := turnOwners(ctx, e.ws.DB(), tr, map[string]*impact.Graph{"gone": nil}); err != nil || tr.Owners != nil {
		t.Errorf("run gone: owners = %+v, err %v, want none", tr.Owners, err)
	}
}
