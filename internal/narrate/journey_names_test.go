package narrate

import (
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/flow/flowtest"
	"github.com/forgen-team/atlas/internal/outlang"
)

// A journey with a name in people's words keeps it whatever the model
// says; the prompt fixes the name and lists the code's branch conditions,
// and a branch on a listed condition outside the excerpts is kept. An old
// id folded into the button journey answers with it.
func TestNarrateJourneyHumanNameAndBranches(t *testing.T) {
	db := flowtest.Open(t)
	flowtest.SeedJourneyMaterial(t, db)
	exec(t, db, `INSERT INTO branch_points (file_id, symbol, line, kind, cond) VALUES (12, 113, 70, 'if', 'body.coupon')`)
	f := newFake(t, func(int, string, string) string {
		return `{"name":"모델이 지은 이름","steps":[{"text":"[결제]를 눌러요.","nodes":["n0","n1"],"cards":[],
		 "branches":[{"when":"쿠폰이 있으면","then":"할인","location":"orbit-api/src/payment/service.ts:70"},
		  {"when":"지어낸 조건","then":"x","location":"orbit-api/src/payment/service.ts:71"}]}]}`
	})
	d := narrateJourney(t, db, client(t, db, f, nil), loadID)
	want := flowtest.ScreenTitle + " › " + flowtest.PayButton
	if d.Journey.ID != payID || d.Journey.Name != want || d.Journey.NameSource != NameCode || d.Journey.Kind != flow.KindAction || d.Narration.Name != want {
		t.Fatalf("journey %+v narration %q", d.Journey, d.Narration.Name)
	}
	if got := d.Narration.Steps[0].Branches; len(got) != 1 || got[0].Location != "orbit-api/src/payment/service.ts:70" {
		t.Errorf("branches %+v", got)
	}
	if len(d.Branches) != 2 || d.Branches[0].Cond != flowtest.CapCond {
		t.Errorf("detail branches %+v", d.Branches)
	}
	user := f.users[0]
	for _, s := range []string{"업무 일 이름(고정, 코드에 사람이 쓴 이름): " + want, "화면 이름(사람이 쓴 글자): " + flowtest.ScreenTitle,
		"이 여정을 시작하는 버튼: [결제]", "guard `" + flowtest.CapCond + "` — orbit-api/src/payment/service.ts:5"} {
		if !strings.Contains(user, s) {
			t.Errorf("prompt lacks %q:\n%s", s, user)
		}
	}
	list, err := ListJourneys(ctx, db, flow.JourneyFilter{})
	if err != nil || len(list) != 1 || list[0].Name != want || list[0].NameSource != NameCode {
		t.Fatalf("list %+v %v", list, err)
	}
}

// Without a narration the list already shows the name from people's
// words; a journey without one falls back to "Page.vue › fn".
func TestJourneyListNameSource(t *testing.T) {
	db := flowtest.Open(t)
	list, err := ListJourneys(ctx, db, flow.JourneyFilter{})
	if err != nil || len(list) != 2 || list[0].NameSource != NameFallback || list[0].Named {
		t.Fatalf("before %+v %v", list, err)
	}
	flowtest.SeedJourneyMaterial(t, db)
	exec(t, db, `INSERT OR REPLACE INTO graph_runs (workspace_id, snapshot_group, finished_at, result_json) VALUES ('WS', 'g', 'x', '{}')`)
	list, err = ListJourneys(ctx, db, flow.JourneyFilter{})
	if err != nil || len(list) != 1 || !list[0].Named || list[0].NameSource != NameCode {
		t.Fatalf("after %+v %v", list, err)
	}
}

// Where the walk stopped at the depth limit gets a dotted step (at most
// cutStepMax), like a call whose API was not found.
func TestCutSteps(t *testing.T) {
	tr := flow.Trace{Steps: []flow.Step{{ID: "n0", Label: "onPay"}, {ID: "n1", Label: "loadVisit", Cut: true},
		{ID: "n2", Label: "loadVisit", Cut: true, Repeat: true}, {ID: "n3", Label: "a", Cut: true}, {ID: "n4", Label: "b", Cut: true}, {ID: "n5", Label: "c", Cut: true}}}
	got := cutSteps(tr, outlang.KO)
	var nodes []string
	for _, s := range got {
		if !s.Cut || s.Unknown || !strings.Contains(s.Text, "까지만 따라갔어요") {
			t.Errorf("step %+v", s)
		}
		nodes = append(nodes, s.Nodes...)
	}
	if !reflect.DeepEqual(nodes, []string{"n1", "n3", "n4"}) || !strings.HasPrefix(got[0].Text, "`loadVisit` 까지만") {
		t.Fatalf("cut steps %+v", got)
	}
}
