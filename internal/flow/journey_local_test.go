package flow_test

import (
	"database/sql"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/flow/flowtest"
)

// seedLocal adds components the payment screen draws: PayForm (a child)
// with a 10-line [검사] handler and a one-line [닫기] handler, PayPick (a
// grandchild) whose [고르기] handler calls a function, and PayFar (three
// template levels down) with a long handler.
func seedLocal(t *testing.T, db *sql.DB) {
	t.Helper()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []struct {
		id   int64
		path string
	}{{20, "src/components/PayForm.vue"}, {30, "src/components/PayPick.vue"}, {31, "src/components/PayFar.vue"}} {
		exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, ?, 'ts', 20, ?)`, f.id, "SN_"+flowtest.Web, f.path, f.path)
		exec(`INSERT INTO file_blobs (content_hash, content) VALUES (?, '')`, f.path)
	}
	for _, s := range []struct {
		id, file   int64
		name, path string
		start, end int
	}{
		{201, 20, "onCheck", "src/components/PayForm.vue", 3, 12}, {202, 20, "onClose", "src/components/PayForm.vue", 13, 13},
		{203, 20, "format", "src/components/PayForm.vue", 14, 20},
		{301, 30, "onPick", "src/components/PayPick.vue", 3, 4}, {302, 30, "tail", "src/components/PayPick.vue", 5, 6},
		{311, 31, "onFar", "src/components/PayFar.vue", 3, 12}, {312, 31, "tail", "src/components/PayFar.vue", 14, 15},
	} {
		exec(`INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, 'function', ?, ?, ?, ?, 1, 'x')`,
			s.id, s.file, s.name, s.path+"#"+s.name, s.start, s.end)
	}
	for _, a := range []struct {
		file, sym      int64
		line           int
		handler, label string
	}{{20, 201, 5, "onCheck", "검사"}, {20, 202, 6, "onClose", "닫기"}, {30, 301, 4, "onPick", "고르기"}, {31, 311, 4, "onFar", "멀리"}} {
		exec(`INSERT INTO ui_actions (file_id, line, event, handler, symbol, bound, label) VALUES (?, ?, 'click', ?, ?, 'name', ?)`, a.file, a.line, a.handler, a.sym, a.label)
	}
	for _, e := range [][2]int64{{1, 20}, {20, 30}, {30, 31}} {
		exec(`INSERT INTO edges (snapshot_group, from_file, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, 'import', 'static', 1, '{"form":"template"}')`, e[0], e[1])
	}
	exec(`INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', 301, 30, 203, 20, 'call_resolved', 'static', 4, '{}')`)
}

// Buttons whose handler calls no http are screen-logic journeys of the
// screen with API journeys that draws them within two template levels; a
// short handler calling nothing (닫기) and a component three levels down
// are not. They come after the API journeys (onLoad folds into the [결제]
// button), carry the parent screen's name, and no route filter keeps them.
func TestLocalJourneys(t *testing.T) {
	db := flowtest.Open(t)
	flowtest.SeedJourneyMaterial(t, db)
	seedLocal(t, db)
	all, err := flow.Journeys(bg, db, flow.JourneyFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if got := journeyIDs(t, all); !reflect.DeepEqual(got, []string{"onPay", "onCheck", "onPick"}) {
		t.Fatalf("journeys %v", got)
	}
	check := all[1]
	if check.Host != flowtest.ScreenKey || len(check.Routes) != 0 || check.Kind != flow.KindAction || check.HumanName != flowtest.ScreenTitle+" › 검사" ||
		check.ID != flow.JourneyID(flowtest.Web+":src/components/PayForm.vue", "onCheck", 1) {
		t.Fatalf("onCheck %+v", check)
	}
	if all[0].Host != "" {
		t.Fatalf("an API journey has a host: %+v", all[0])
	}
	got, err := flow.Journeys(bg, db, flow.JourneyFilter{Route: flowtest.GetRoute})
	if err != nil || !reflect.DeepEqual(journeyIDs(t, got), []string{"onPay"}) {
		t.Fatalf("route filter %v %v", journeyIDs(t, got), err)
	}
	// its trace starts at its own file
	jf, err := flow.Journey(bg, db, check.ID, 0)
	if err != nil || jf.Trace.Steps[1].Label != "onCheck" {
		t.Fatalf("trace %+v %v", jf.Trace.Steps, err)
	}
}

// A screen-logic journey goes with the feature having the most API
// journeys on its host screen, in Logic (its journeys stay the API ones),
// without routes, and adds its file.
func TestLocalJourneysOfFeature(t *testing.T) {
	db := flowtest.Open(t)
	flowtest.SeedJourneyMaterial(t, db)
	seedLocal(t, db)
	list, err := flow.Features(bg, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	pick := flow.JourneyID(flowtest.Web+":src/components/PayPick.vue", "onPick", 1)
	hosts := 0
	for _, f := range list {
		if slices.ContainsFunc(f.Journeys, func(j flow.FeatureJourney) bool { return len(j.Routes) == 0 }) {
			t.Errorf("%s: a journey without API in Journeys", f.ID)
		}
		i := slices.IndexFunc(f.Logic, func(j flow.FeatureJourney) bool { return j.ID == pick })
		if i < 0 {
			continue
		}
		hosts++
		if j := f.Logic[i]; len(j.Routes) != 0 || j.Name != flowtest.ScreenTitle+" › 고르기" || !slices.Contains(f.Files, flowtest.Web+":src/components/PayPick.vue") {
			t.Errorf("%s: %+v files %v", f.ID, j, f.Files)
		}
		if !slices.ContainsFunc(f.Journeys, func(j flow.FeatureJourney) bool { return len(j.Routes) > 0 && j.File == flowtest.ScreenKey }) {
			t.Errorf("%s has no API journey on the host screen", f.ID)
		}
	}
	if hosts == 0 {
		t.Fatal("no feature has the screen-logic journey")
	}
}

// The screen-logic journeys only add to a feature's files (and the people
// of them): its name, words, area and journeys stay as without them, even
// when its logic files belong to another area.
func TestLocalJourneysKeepFeature(t *testing.T) {
	build := func(local bool) []flow.Feature {
		db := flowtest.Open(t)
		flowtest.SeedJourneyMaterial(t, db)
		// the parts the screen draws in an area sorting first, the server
		// files in none: the screen alone gives the feature its area
		for _, q := range []struct {
			q    string
			args []any
		}{
			{`INSERT INTO components (id, workspace_id, area_id, name, rule, paths_json, source_id, files, detail_json) VALUES ('C_UI', 'WS', 'A_AA', 'C_UI', 'dir', '[]', ?, 3, '{"role":"fe","people":[]}')`, []any{"S_" + flowtest.Web}},
			{`INSERT INTO component_files (component_id, source_id, path_prefix) VALUES ('C_UI', ?, 'src/components')`, []any{"S_" + flowtest.Web}},
			{`INSERT INTO components (id, workspace_id, area_id, name, rule, paths_json, source_id, files, detail_json) VALUES ('C_SRV', 'WS', NULL, 'C_SRV', 'dir', '[]', ?, 3, '{"role":"be","people":[]}')`, []any{"S_" + flowtest.API}},
			{`INSERT INTO component_files (component_id, source_id, path_prefix) VALUES ('C_SRV', ?, 'src/payment')`, []any{"S_" + flowtest.API}},
			{`INSERT INTO areas (id, workspace_id, name, confirmed) VALUES ('A_AA', 'WS', '부품', 1)`, nil},
		} {
			if _, err := db.Exec(q.q, q.args...); err != nil {
				t.Fatal(err)
			}
		}
		if local {
			seedLocal(t, db)
			// an area of nothing, only so the two databases (same
			// snapshots) do not share the cached features
			if _, err := db.Exec(`INSERT INTO areas (id, workspace_id, name, confirmed) VALUES ('A_ZZ', 'WS', '빈 영역', 1)`); err != nil {
				t.Fatal(err)
			}
		}
		list, err := flow.Features(bg, db, nil)
		if err != nil {
			t.Fatal(err)
		}
		list = slices.Clone(list) // the features are cached: not cleared in place
		for i := range list {
			list[i].Files, list[i].Logic, list[i].Owners, list[i].Changes, list[i].People, list[i].Sources = nil, nil, nil, 0, nil, nil
		}
		return list
	}
	without, with := build(false), build(true)
	if len(without) == 0 || without[0].AreaID != "A_PAY" {
		t.Fatalf("fixture: want the screen's area, got %+v", without)
	}
	a, _ := json.Marshal(without)
	b, _ := json.Marshal(with)
	if string(a) != string(b) {
		t.Errorf("features changed by the screen-logic journeys:\n%s\n%s", a, b)
	}
}
