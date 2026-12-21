package narrate

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/outlang"
)

func featureFixture() (flow.Feature, map[string]*journeyRow) {
	f := flow.Feature{ID: "f1", Name: "예약 취소", AreaName: "예약", Main: "api:DELETE /reservations/:id",
		Routes:     []flow.FeatureRoute{{Key: "api:DELETE /reservations/:id", Label: "DELETE /reservations/:id"}},
		MainTables: []flow.FeatureTable{{Name: "reservations", Write: true}},
		Journeys: []flow.FeatureJourney{
			{ID: "j-other", Name: "목록 보기", File: "web/List.vue"},
			{ID: "j-none", Name: "설명 없음", File: "web/None.vue", Routes: []string{"api:DELETE /reservations/:id"}},
			{ID: "j-main", Name: "취소", File: "web/Cancel.vue", Routes: []string{"api:DELETE /reservations/:id"}},
		}}
	rows := map[string]*journeyRow{
		"j-other": {Result: journeyResult{Steps: []JourneyStep{{Text: "목록을 불러와요."}}}},
		"j-main": {Result: journeyResult{Name: "예약 취소하기", Steps: []JourneyStep{
			{Text: "취소 버튼을 누르면 예약을 지워요.", Branches: []JourneyBranch{{When: "당일이면", Then: "막아요", Location: "api/src/r.ts:12"}}},
			{Text: "", Unknown: true},
		}}},
	}
	return f, rows
}

func TestBuildFeatureInput(t *testing.T) {
	f, rows := featureFixture()
	in := buildFeatureInput(outlang.KO, f, rows)
	if in == nil {
		t.Fatal("no input")
	}
	// the journey calling the main API comes first; the one without a narration is left out
	if in.journeys["J1"] != "j-main" || in.journeys["J2"] != "j-other" || len(in.journeys) != 2 {
		t.Fatalf("journeys %v", in.journeys)
	}
	for _, want := range []string{"기능: 예약 취소", "DELETE /reservations/:id", "reservations", "J1. 예약 취소하기 (화면 web/Cancel.vue)", "갈래: 당일이면 → 막아요 [api/src/r.ts:12]"} {
		if !strings.Contains(in.text, want) {
			t.Errorf("input lacks %q:\n%s", want, in.text)
		}
	}
	if !in.locations["api/src/r.ts:12"] {
		t.Error("location not recorded")
	}
	if buildFeatureInput(outlang.KO, flow.Feature{ID: "f2", Journeys: []flow.FeatureJourney{{ID: "j-none"}}}, rows) != nil {
		t.Error("a feature without a narrated journey has an input")
	}
	// the hash follows the input
	other, _ := featureFixture()
	other.Name = "예약 삭제"
	if in.hash("m") == buildFeatureInput(outlang.KO, other, rows).hash("m") || in.hash("m") != buildFeatureInput(outlang.KO, f, rows).hash("m") {
		t.Error("hash does not follow the input")
	}
}

// Screen-logic journeys (Logic) come after the feature's journeys: main API
// ones first, then the others.
func TestBuildFeatureInputLocalLast(t *testing.T) {
	f, rows := featureFixture()
	f.Journeys = append([]flow.FeatureJourney{{ID: "j-api", Name: "목록 다시", File: "web/List.vue", Routes: []string{"api:GET /reservations"}}}, f.Journeys...)
	f.Logic = []flow.FeatureJourney{{ID: "j-local", Name: "칸 검사", File: "web/Form.vue", Routes: []string{}, Actions: []string{"검사"}}}
	rows["j-local"] = &journeyRow{Result: journeyResult{Steps: []JourneyStep{{Text: "빈 칸이 있으면 막아요."}}}}
	rows["j-api"] = &journeyRow{Result: journeyResult{Steps: []JourneyStep{{Text: "목록을 다시 불러와요."}}}}
	in := buildFeatureInput(outlang.KO, f, rows)
	want := map[string]string{"J1": "j-main", "J2": "j-api", "J3": "j-other", "J4": "j-local"}
	if !reflect.DeepEqual(in.journeys, want) {
		t.Fatalf("journeys %v", in.journeys)
	}
}

// Screen logic never changes which API journeys are sent (12, as before it),
// and fills up to 16 in all.
func TestBuildFeatureInputCaps(t *testing.T) {
	f, rows := featureFixture()
	for i := range f.Journeys {
		if len(f.Journeys[i].Routes) == 0 { // an API journey always has its routes
			f.Journeys[i].Routes = []string{"api:GET /reservations"}
		}
	}
	step := &journeyRow{Result: journeyResult{Steps: []JourneyStep{{Text: "한 단계예요."}}}}
	for i := range 20 {
		api, local := fmt.Sprintf("j-api%d", i), fmt.Sprintf("j-local%d", i)
		rows[api], rows[local] = step, step
		f.Journeys = append(f.Journeys, flow.FeatureJourney{ID: api, Name: api, File: "web/List.vue", Routes: []string{"api:GET /reservations"}})
		f.Logic = append(f.Logic, flow.FeatureJourney{ID: local, Name: local, File: "web/Form.vue", Routes: []string{}})
	}
	logic := f.Logic
	f.Logic = nil
	without := buildFeatureInput(outlang.KO, f, rows)
	f.Logic = logic
	with := buildFeatureInput(outlang.KO, f, rows)
	if len(without.journeys) != 12 || len(with.journeys) != 16 || !strings.HasPrefix(with.text, without.text) {
		t.Fatalf("without logic %d, with %d", len(without.journeys), len(with.journeys))
	}
}

func TestFeatureCheck(t *testing.T) {
	f, rows := featureFixture()
	in := buildFeatureInput(outlang.KO, f, rows)
	ex := in.check(featureOutput{Summary: " 예약을 취소해요. ", Sections: []FeatureSection{
		{Q: "언제 막혀요?", Text: "당일 예약은 취소할 수 없어요.", Journeys: []string{"J1", "J9", "J1"}, Locations: []string{"api/src/r.ts:12", "api/src/made.ts:1"}},
		{Q: "누가 써요?", Text: "직원이 써요.", Journeys: []string{"J7"}},
		{Q: "", Text: "빈 질문", Journeys: []string{"J2"}},
	}})
	if ex.Summary != "예약을 취소해요." || ex.Kept != 1 || ex.Dropped != 2 {
		t.Fatalf("got %+v", ex)
	}
	s := ex.Sections[0]
	if len(s.Journeys) != 1 || s.Journeys[0] != "j-main" || len(s.Locations) != 1 || s.Locations[0] != "api/src/r.ts:12" {
		t.Fatalf("section %+v", s)
	}
}

func TestFeatureExplanationStore(t *testing.T) {
	db := openDB(t)
	ctx := t.Context()
	if ex, err := FeatureExplanationOf(ctx, db, "f1"); err != nil || ex != nil {
		t.Fatalf("before: %v %v", ex, err)
	}
	good := FeatureExplanation{Feature: "f1", Name: "예약 취소", Summary: "s", Sections: []FeatureSection{{Q: "q", Text: "t", Journeys: []string{"j"}, Locations: []string{}}}, Kept: 1}
	if err := saveFeatureRow(ctx, db, "f1", "h1", "m", []string{"c1"}, good, false, ""); err != nil {
		t.Fatal(err)
	}
	// a failed try at a new input keeps the last good explanation
	if err := saveFeatureRow(ctx, db, "f1", "h2", "m", nil, good, true, "schema"); err != nil {
		t.Fatal(err)
	}
	ex, err := FeatureExplanationOf(ctx, db, "f1")
	if err != nil || ex == nil || ex.Sections[0].Text != "t" {
		t.Fatalf("after: %+v %v", ex, err)
	}
	rows, err := loadFeatureRows(ctx, db)
	if err != nil || rows["f1"].Hash != "h2" || !rows["f1"].Failed {
		t.Fatalf("rows %+v %v", rows["f1"], err)
	}
	all, err := FeatureExplanations(ctx, db)
	if err != nil || len(all) != 1 {
		t.Fatalf("all %v %v", all, err)
	}
}

func TestExplanationStatus(t *testing.T) {
	db := openDB(t)
	ctx := t.Context()
	f, rows := featureFixture()
	// a screen-logic journey is part of the input the status hashes too
	f.Logic = []flow.FeatureJourney{{ID: "j-logic", Name: "칸 검사", File: "web/Form.vue", Routes: []string{}}}
	rows["j-logic"] = &journeyRow{Result: journeyResult{Steps: []JourneyStep{{Text: "빈 칸이 있으면 막아요."}}}}
	// no journey narrated yet: nothing to make from
	if st, err := ExplanationStatus(ctx, db, f); err != nil || st.Makeable || st.Stale {
		t.Fatalf("no journeys: %+v %v", st, err)
	}
	for id, r := range rows {
		if err := saveJourneyRow(ctx, db, id, *r); err != nil {
			t.Fatal(err)
		}
	}
	st, err := ExplanationStatus(ctx, db, f)
	if err != nil || !st.Makeable || st.Stale {
		t.Fatalf("missing: %+v %v", st, err)
	}
	// stored at the current input: nothing to make
	lang, _ := outlang.Load(ctx, db)
	s, _ := egress.Load(ctx, db)
	in := buildFeatureInput(lang, f, rows)
	good := FeatureExplanation{Feature: f.ID, Sections: []FeatureSection{{Q: "q", Text: "t", Journeys: []string{"j-main"}, Locations: []string{}}}, Kept: 1}
	if err := saveFeatureRow(ctx, db, f.ID, in.hash(s.Model(FeaturePoint)), "m", nil, good, false, ""); err != nil {
		t.Fatal(err)
	}
	if st, _ = ExplanationStatus(ctx, db, f); st.Makeable || st.Stale {
		t.Fatalf("current: %+v", st)
	}
	// the feature changed: stale, and can be made again
	f.Name = "예약 삭제"
	if st, _ = ExplanationStatus(ctx, db, f); !st.Makeable || !st.Stale {
		t.Fatalf("stale: %+v", st)
	}
}
