package flow_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/flow/flowtest"
)

var bg = context.Background()

func journeyIDs(t *testing.T, js []flow.JourneyStart) []string {
	t.Helper()
	out := []string{}
	for _, j := range js {
		out = append(out, j.Function)
	}
	return out
}

// Journeys are the screen functions that reach http (format and the
// whole-file component do not), with stable ids, area and client route.
func TestJourneys(t *testing.T) {
	db := flowtest.Open(t)
	all, err := flow.Journeys(bg, db, flow.JourneyFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if got := journeyIDs(t, all); !reflect.DeepEqual(got, []string{"onPay", "onLoad"}) {
		t.Fatalf("journeys %v", got)
	}
	pay := all[0]
	if pay.ID != flow.JourneyID(flowtest.ScreenKey, "onPay", 1) || pay.AreaID != "A_PAY" || pay.AreaName != "결제" || pay.Route != "/payment/:visitId" ||
		pay.FileKey != flowtest.ScreenKey || !slices.Contains(pay.Routes, flowtest.PostRoute) {
		t.Fatalf("onPay %+v", pay)
	}
	// The id does not depend on database ids: a fresh copy gives the same one.
	again, err := flow.Journeys(bg, flowtest.Open(t), flow.JourneyFilter{})
	if err != nil || again[0].ID != pay.ID {
		t.Fatalf("id not stable: %v %v", again, err)
	}
	for _, tc := range []struct {
		f    flow.JourneyFilter
		want []string
	}{
		{flow.JourneyFilter{File: flowtest.ScreenKey}, []string{"onPay", "onLoad"}},
		// QA-09: a file's journeys follow the impact view's rule — the client
		// file making the http call and the server file declaring the route
		// it reaches have the screen's journeys too; a file off the path none.
		{flow.JourneyFilter{File: "orbit-web:src/api/payment.ts"}, []string{"onPay", "onLoad"}},
		{flow.JourneyFilter{File: flowtest.API + ":src/payment/routes.ts"}, []string{"onPay", "onLoad"}},
		{flow.JourneyFilter{File: "S_" + flowtest.API + ":src/payment/routes.ts"}, []string{"onPay", "onLoad"}},
		{flow.JourneyFilter{File: flowtest.API + ":src/schema.ts"}, []string{}},
		{flow.JourneyFilter{File: flowtest.API + ":src/payment/routes.ts", Route: flowtest.PostRoute}, []string{"onPay"}},
		{flow.JourneyFilter{Route: flowtest.PostRoute}, []string{"onPay"}},
		{flow.JourneyFilter{Route: flowtest.GetRoute}, []string{"onPay", "onLoad"}},
		{flow.JourneyFilter{Area: "A_PAY"}, []string{"onPay", "onLoad"}},
		{flow.JourneyFilter{Area: "nope"}, []string{}},
	} {
		got, err := flow.Journeys(bg, db, tc.f)
		if err != nil || !reflect.DeepEqual(journeyIDs(t, got), tc.want) {
			t.Errorf("%+v: %v %v", tc.f, journeyIDs(t, got), err)
		}
	}
}

// A journey's trace starts at the screen with the function under it, and
// carries stages, anchors, code excerpts and the call whose API is unknown.
func TestJourney(t *testing.T) {
	db := flowtest.Open(t)
	id := flow.JourneyID(flowtest.ScreenKey, "onPay", 1)
	jf, err := flow.Journey(bg, db, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	steps := jf.Trace.Steps
	if jf.Trace.Kind != "journey" || jf.Trace.Key != id || steps[0].Kind != "screen" || steps[1].Kind != "function" || steps[1].Label != "onPay" ||
		steps[1].Parent != "n0" || jf.Trace.Depth != flow.DefaultDepth || jf.Commit != "c3d4e5f" {
		t.Fatalf("trace %+v commit %s", jf.Trace, jf.Commit)
	}
	stages := map[string]string{}
	for _, s := range steps {
		stages[s.Kind+":"+s.Label] = jf.Stages[s.ID]
	}
	want := map[string]string{"screen:PaymentPage.vue": "화면", "function:postPayment": "화면", "http:POST /v1/payments": "API",
		"route:POST /v1/payments": "API", "function:PaymentService.create": "서비스", "table:payments": "DB 표"}
	for k, v := range want {
		if stages[k] != v {
			t.Errorf("stage of %s = %q, want %q", k, stages[k], v)
		}
	}
	if len(jf.Unresolved) != 1 || jf.Unresolved[0].Label != flowtest.Unresolved || jf.Unresolved[0].Node != "n1" {
		t.Errorf("unresolved %+v", jf.Unresolved)
	}
	locs := []string{}
	for _, e := range jf.Excerpts {
		locs = append(locs, e.Location())
	}
	if !slices.Contains(locs, "orbit-api/src/payment/service.ts:2-9") || slices.Contains(locs, "orbit-web/src/pages/PaymentPage.vue:1-21") {
		t.Errorf("excerpts %v", locs)
	}
	create := steps[slices.IndexFunc(steps, func(s flow.Step) bool { return s.Label == "PaymentService.create" })]
	if a := jf.Anchors[create.ID]; a.Symbol != flowtest.ServiceFile+"#PaymentService.create" || a.Component != "C_API" {
		t.Errorf("anchor %+v", a)
	}
	if _, err := flow.Journey(bg, db, "bm9wZQ", 0); !errors.Is(err, flow.ErrNotFound) {
		t.Errorf("unknown journey: %v", err)
	}
}

// Relation search ids are the flow/erd ids: rows and table boxes whose code
// names match, plus extra ids that are in the view.
func TestSearchRelation(t *testing.T) {
	db := flowtest.Open(t)
	erd, err := flow.Relation(bg, db, "system")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, b := range erd.Boxes {
		ids[b.ID] = true
		for _, r := range b.Rows {
			ids[r.ID] = true
		}
	}
	got, err := flow.SearchRelation(bg, db, "system", "VISIT_ID", []string{"f1", "nope"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got, "tS_orbit-api:payments") || !slices.Contains(got, "f1") || slices.Contains(got, "nope") {
		t.Fatalf("hits %v", got)
	}
	for _, id := range got {
		if !ids[id] {
			t.Errorf("%s is not a flow/erd id", id)
		}
	}
	if got, _ := flow.SearchRelation(bg, db, "system", "POST /v1/payments", nil); !reflect.DeepEqual(got, []string{"r1"}) {
		t.Errorf("route hit %v", got)
	}
}
