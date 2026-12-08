package flow_test

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/flow/flowtest"
)

var (
	payID  = flow.JourneyID(flowtest.ScreenKey, "onPay", 1)
	loadID = flow.JourneyID(flowtest.ScreenKey, "onLoad", 1)
)

// A button bound to onPay makes it a button journey named from people's
// words (route title › button text); onLoad, reached only from that
// button, folds into it and its old id answers with the button journey.
// The button journey keeps its old id.
func TestJourneyButtons(t *testing.T) {
	db := flowtest.Open(t)
	flowtest.SeedJourneyMaterial(t, db)
	all, err := flow.Journeys(bg, db, flow.JourneyFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if got := journeyIDs(t, all); !reflect.DeepEqual(got, []string{"onPay"}) {
		t.Fatalf("journeys %v", got)
	}
	pay := all[0]
	if pay.ID != payID || pay.Kind != flow.KindAction || !reflect.DeepEqual(pay.Aliases, []string{loadID}) ||
		pay.ScreenName != flowtest.ScreenTitle || pay.HumanName != flowtest.ScreenTitle+" › "+flowtest.PayButton ||
		!reflect.DeepEqual(pay.Actions, []flow.Action{{Label: flowtest.PayButton, Line: 2, Event: "click"}}) {
		t.Fatalf("onPay %+v", pay)
	}
	jf, err := flow.Journey(bg, db, loadID, 0)
	if err != nil || jf.Start.ID != payID {
		t.Fatalf("old id → new: %v %v", jf.Start.ID, err)
	}
	if got, err := flow.Journeys(bg, db, flow.JourneyFilter{Route: flowtest.GetRoute}); err != nil || len(got) != 1 || got[0].ID != payID {
		t.Fatalf("the folded function's API filters to the button journey: %v %v", got, err)
	}
}

// With two titled client routes on one screen, the route with the lower id
// names it (the per-file lookup built once must keep the route order).
func TestJourneyScreenNameFirstRoute(t *testing.T) {
	db := flowtest.Open(t)
	flowtest.SeedJourneyMaterial(t, db)
	for _, id := range []int{4, 5, 6, 7} {
		if _, err := db.Exec(`INSERT INTO routes (id, file_id, path_pattern, handler_symbol, framework, title) VALUES (?, 3, ?, 101, 'vue-router', ?)`,
			id, fmt.Sprintf("/later/%d", id), fmt.Sprintf("나중 %d", id)); err != nil {
			t.Fatal(err)
		}
	}
	all, err := flow.Journeys(bg, db, flow.JourneyFilter{})
	if err != nil || len(all) != 1 || all[0].ScreenName != flowtest.ScreenTitle {
		t.Fatalf("screen name %+v %v", all, err)
	}
}

// A function also called at the file's top level (on open) stays its own
// journey; with two journeys on the screen, only the button one has a name
// from people's words.
func TestJourneyButtonsKeepOpenLoad(t *testing.T) {
	db := flowtest.Open(t)
	flowtest.SeedJourneyMaterial(t, db)
	if _, err := db.Exec(`INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json)
		VALUES ('g', NULL, 1, 103, 1, 'call_resolved', 'static', 19, '{}')`); err != nil {
		t.Fatal(err)
	}
	all, err := flow.Journeys(bg, db, flow.JourneyFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if got := journeyIDs(t, all); !reflect.DeepEqual(got, []string{"onPay", "onLoad"}) {
		t.Fatalf("journeys %v", got)
	}
	load := all[1]
	if load.ID != loadID || load.Kind != flow.KindFunction || load.HumanName != "" || load.ScreenName != flowtest.ScreenTitle || len(load.Aliases) != 0 {
		t.Fatalf("onLoad %+v", load)
	}
}

// Without a route title the menu entry of the screen's path names it, then
// its heading; a screen with one journey and no button is named by the screen.
func TestJourneyScreenNames(t *testing.T) {
	db := flowtest.Open(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DELETE FROM edges WHERE from_symbol = 102 AND to_symbol = 103`) // onPay no longer calls onLoad
	exec(`INSERT INTO ui_labels (file_id, kind, label, line) VALUES (1, 'heading', '결제 머리', 2)`)
	runs := 0
	names := func() []string {
		t.Helper()
		runs++ // a new graph run drops the cached index
		exec(`INSERT OR REPLACE INTO graph_runs (workspace_id, snapshot_group, finished_at, result_json) VALUES ('WS', 'g', ?, '{}')`, fmt.Sprint(runs))
		all, err := flow.Journeys(bg, db, flow.JourneyFilter{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, j := range all {
			out = append(out, j.Function+"="+j.ScreenName+"/"+j.HumanName)
		}
		return out
	}
	if got := names(); !reflect.DeepEqual(got, []string{"onPay=결제 머리/", "onLoad=결제 머리/"}) {
		t.Fatalf("heading %v", got)
	}
	exec(`INSERT INTO ui_labels (file_id, kind, path, label, grp, line) VALUES (2, 'menu', '/payment/:visitId/', '결제하기', '원무', 4)`)
	exec(`INSERT INTO ui_actions (file_id, line, event, handler, symbol, bound, label) VALUES (1, 2, 'click', 'onPay', 102, 'name', '')`)
	got := names()
	if !reflect.DeepEqual(got, []string{"onPay=결제하기/", "onLoad=결제하기/"}) {
		t.Fatalf("menu %v", got)
	}
	exec(`DELETE FROM symbols WHERE id = 103`)
	if got := names(); !reflect.DeepEqual(got, []string{"onPay=결제하기/결제하기"}) {
		t.Fatalf("only journey %v", got)
	}
}

// The journey carries the branch conditions of its chain's functions, and a
// step where the walk stopped at the depth limit is marked cut.
func TestJourneyBranchesAndCut(t *testing.T) {
	db := flowtest.Open(t)
	flowtest.SeedJourneyMaterial(t, db)
	jf, err := flow.Journey(bg, db, payID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(jf.Branches) != 1 {
		t.Fatalf("branches %+v", jf.Branches)
	}
	b := jf.Branches[0]
	node := slices.IndexFunc(jf.Trace.Steps, func(s flow.Step) bool { return s.ID == b.Node })
	if b.Kind != "guard" || b.Cond != flowtest.CapCond || b.Location != flowtest.API+"/"+flowtest.ServiceFile+":5" || node < 0 ||
		jf.Trace.Steps[node].Label != "PaymentService.create" {
		t.Fatalf("branch %+v", b)
	}
	if slices.ContainsFunc(jf.Trace.Steps, func(s flow.Step) bool { return s.Cut }) {
		t.Fatalf("nothing is cut at the default depth: %+v", jf.Trace.Steps)
	}
	shallow, err := flow.Journey(bg, db, payID, 1)
	if err != nil {
		t.Fatal(err)
	}
	var cut []string
	for _, s := range shallow.Trace.Steps {
		if s.Cut {
			cut = append(cut, s.Kind+":"+s.Label)
		}
	}
	if !reflect.DeepEqual(cut, []string{"function:onLoad"}) {
		t.Fatalf("cut %v in %+v", cut, shallow.Trace.Steps)
	}
}
