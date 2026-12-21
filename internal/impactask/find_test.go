package impactask

import (
	"fmt"
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/flow"
)

// TestNamedFeatures: a feature is picked by the business name the question
// uses — a name beats a screen word, equal matches keep the list's order
// (most used first) — and its target is the main API's handler.
func TestNamedFeatures(t *testing.T) {
	list := []flow.Feature{
		{ID: "order", Name: "주문", Main: "be:POST /orders", Routes: []flow.FeatureRoute{
			{Key: "be:GET /orders", Target: "be:src/order/list.ts#listOrders"},
			{Key: "be:POST /orders", Target: "be:src/order/create.ts#createOrder"},
		}},
		{ID: "refund", Name: "환불", Words: []string{"주문 취소"}, Routes: []flow.FeatureRoute{{Key: "be:POST /refunds", Target: "be:src/refund.ts"}}},
		{ID: "user", Name: "회원", Routes: []flow.FeatureRoute{{Key: "be:GET /users", Target: "be:src/user.ts"}}},
	}
	got := namedFeatures(list, "주문 취소에 환불 사유를 넣으면 뭐가 깨질까")
	if len(got) != 2 || got[0].ID != "order" || got[1].ID != "refund" {
		t.Fatalf("features = %+v", got)
	}
	if got := namedFeatures(list, "회원 주문 취소 사유"); len(got) != 3 || got[2].ID != "refund" {
		t.Errorf("a screen word after names = %+v", got)
	}
	if k := mainTarget(got[0]); k != "be:src/order/create.ts#createOrder" {
		t.Errorf("main target = %q", k)
	}
	if got := namedFeatures(list, "Order 화면"); len(got) != 1 || got[0].ID != "order" {
		t.Errorf("by id = %+v", got)
	}
}

// A word several features are best matched by as strongly (two features
// named 환자) names none of them; a feature the word names while others
// only use it as a word stays, and a name of one feature stays.
func TestNamedFeaturesAmbiguous(t *testing.T) {
	list := []flow.Feature{
		{ID: "chart", Name: "환자", Routes: []flow.FeatureRoute{{Key: "be:GET /chart", Target: "be:src/chart.ts"}}},
		{ID: "schedule", Name: "환자", Routes: []flow.FeatureRoute{{Key: "be:GET /schedules", Target: "be:src/schedule.ts"}}},
		{ID: "message", Name: "문자", Routes: []flow.FeatureRoute{{Key: "be:POST /messages", Target: "be:src/message.ts"}}},
		{ID: "kakao", Name: "카카오 채널", Words: []string{"문자"}},
		{ID: "lookup", Name: "조회", Words: []string{"문자"}},
	}
	got := namedFeatures(list, "문자 보낼 때 환자는 빼면")
	if len(got) != 1 || got[0].ID != "message" {
		t.Fatalf("features = %+v", got)
	}
	// alone, the word names its feature
	if got := namedFeatures(list[:1], "환자에게"); len(got) != 1 || got[0].ID != "chart" {
		t.Fatalf("one feature = %+v", got)
	}
}

// A piece whose file is a target already counts as found but is not a new
// target; keys are taken once and MaxTargets at most.
func TestTargetList(t *testing.T) {
	l := &targetList{seen: map[string]bool{}, files: map[string]bool{}}
	for _, k := range []string{"be:src/send.ts#route", "be:src/send.ts", "be:src/send.ts#other"} {
		if !l.add(Target{Key: k}) {
			t.Fatalf("%s not counted", k)
		}
	}
	if l.add(Target{Key: "be:src/send.ts"}) {
		t.Fatal("a key twice")
	}
	if len(l.out) != 1 || l.out[0].Key != "be:src/send.ts#route" {
		t.Fatalf("targets %+v", l.out)
	}
	for i := range MaxTargets {
		l.add(Target{Key: fmt.Sprintf("be:src/f%d.ts", i)})
	}
	if len(l.out) != MaxTargets {
		t.Fatalf("%d targets", len(l.out))
	}
}

// A Korean word with digits or Latin letters right after it in the question
// is part of another name (특약24 is a product, not the 특약 a screen says):
// the feature is not named; the word alone, or with a particle, names it.
func TestNamedFeaturesWholeWord(t *testing.T) {
	list := []flow.Feature{
		{ID: "subscription", Name: "구독 관리", Words: []string{"특약", "결제"}, Routes: []flow.FeatureRoute{{Key: "be:POST /subscriptions", Target: "be:src/sub.ts"}}},
	}
	if got := namedFeatures(list, "특약24에 이관수리도 내려주게 바꾸면 어디가 영향받아?"); len(got) != 0 {
		t.Errorf("특약24 named %+v", got)
	}
	if got := namedFeatures(list, "특약에 이관수리도 내려주게 바꾸면?"); len(got) != 1 {
		t.Errorf("특약 named %+v", got)
	}
}

// A word the question says only with (으)로 before a verb ("다른 프로젝트로
// 옮기면") is where the thing goes, not the thing changed: it names no
// feature. Said otherwise too ("프로젝트를 … 프로젝트로"), it does.
func TestNamedFeaturesMeans(t *testing.T) {
	list := []flow.Feature{
		{ID: "workflow", Name: "워크플로우", Routes: []flow.FeatureRoute{{Key: "be:POST /workflows", Target: "be:src/wf.ts#create"}}},
		{ID: "project", Name: "프로젝트", Routes: []flow.FeatureRoute{{Key: "be:POST /projects", Target: "be:src/project.ts#create"}}},
	}
	got := namedFeatures(list, "워크플로우를 다른 프로젝트로 옮기면 어디가 영향받아?")
	if len(got) != 1 || got[0].ID != "workflow" {
		t.Fatalf("features = %+v", got)
	}
	if got := namedFeatures(list, "프로젝트를 지우면 다른 프로젝트로 가나?"); len(got) != 1 || got[0].ID != "project" {
		t.Fatalf("said otherwise too = %+v", got)
	}
}

// The API the question's search starts its flow at, when it is one of the
// named feature's APIs, is the target: the question's verb picked it
// ("옮기면" → PUT /workflows/:id/transfer), not the feature's main create;
// a flow starting at an API no feature groups leaves the feature out.
func TestFeatureTarget(t *testing.T) {
	f := flow.Feature{ID: "workflow", Main: "be:POST /workflows", Routes: []flow.FeatureRoute{
		{Key: "be:POST /workflows", Target: "be:src/wf.ts#create"},
		{Key: "be:PUT /workflows/:id/transfer", Target: "be:src/wf.ts#transfer"},
	}}
	if k := featureTarget(f, "be:PUT /workflows/:id/transfer", true); k != "be:src/wf.ts#transfer" {
		t.Errorf("flow start = %q", k)
	}
	// the flow starts at an API no feature groups: the question's verb is
	// not the feature's main create, the flow's code are the targets
	if k := featureTarget(f, "be:PUT /workflows/:id/move", false); k != "" {
		t.Errorf("ungrouped API's flow = %q", k)
	}
	// the flow is another feature's: the question still names this one
	if k := featureTarget(f, "be:POST /tags", true); k != "be:src/wf.ts#create" {
		t.Errorf("another feature's flow = %q", k)
	}
	if k := featureTarget(f, "", false); k != "be:src/wf.ts#create" {
		t.Errorf("no flow = %q", k)
	}
}

// A feature the question names only after its condition is what the change
// touches, not a target ("…지우면 그걸 쓰던 주문은?").
func TestNamedFeaturesEffect(t *testing.T) {
	list := []flow.Feature{
		{ID: "coupon", Name: "쿠폰", Routes: []flow.FeatureRoute{{Key: "be:DELETE /coupons/:id", Target: "be:src/coupon.ts"}}},
		{ID: "order", Name: "주문", Routes: []flow.FeatureRoute{{Key: "be:POST /orders", Target: "be:src/order.ts"}}},
	}
	got := namedFeatures(list, "쿠폰을 지우면 그 쿠폰을 쓴 주문은 어떻게 돼?")
	if len(got) != 1 || got[0].ID != "coupon" {
		t.Fatalf("features = %+v", got)
	}
}

// The act's API joins as its handler, not its file: a file target would
// stand for the handler and leave out what the handler calls.
func TestStartTarget(t *testing.T) {
	steps := []ask.FlowStep{
		{Kind: "screen", Target: "web:src/Form.tsx#Form"},
		{Kind: "route", Target: "api:src/routes/teams.ts"},
		{Kind: "handler", Label: "DELETE", Target: "api:src/routes/teams.ts"},
	}
	if got := startTarget(steps); got != "api:src/routes/teams.ts#DELETE" {
		t.Fatalf("got %q", got)
	}
	if got := startTarget(steps[:2]); got != "api:src/routes/teams.ts" {
		t.Fatalf("no handler: got %q", got)
	}
}

// TestTargetListAddSymbol: a list or type the question changes is a target
// of its own beside another of its file (ROLES beside TEAM_ROLE_RANK in
// constants.ts); a piece found otherwise still counts as its file's.
func TestTargetListAddSymbol(t *testing.T) {
	l := &targetList{seen: map[string]bool{}, files: map[string]bool{}}
	l.addSymbol(Target{Key: "a:c.ts#TEAM_ROLE_RANK"})
	l.addSymbol(Target{Key: "a:c.ts#ROLES"})
	l.add(Target{Key: "a:c.ts#PERMISSIONS"})
	var keys []string
	for _, t := range l.out {
		keys = append(keys, t.Key)
	}
	if want := []string{"a:c.ts#TEAM_ROLE_RANK", "a:c.ts#ROLES"}; !slices.Equal(keys, want) {
		t.Errorf("got %v want %v", keys, want)
	}
}
