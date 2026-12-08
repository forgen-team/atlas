package eval

import (
	"github.com/forgen-team/atlas/internal/ask"
	"math"
	"testing"

	"github.com/forgen-team/atlas/internal/impact"
)

func yes() *bool { v := true; return &v }
func no() *bool  { v := false; return &v }

func claims(grades ...string) []ClaimFact {
	out := make([]ClaimFact, len(grades))
	for i, g := range grades {
		out[i] = ClaimFact{Grade: g, Refs: []string{"E1"}}
	}
	return out
}

// handRows is a hand-made run of five items whose metrics are worked out in the comments.
func handRows() []Row {
	return []Row{
		{Item: Item{Type: TypeFlow, Answerable: true},
			Facts: Facts{Citations: 3, CitationsPassed: 3, Claims: claims("code", "doc"), Repeated: true, Set: []string{"a", "b"}, Set2: []string{"b", "a"}},
			Judgment: &Judgment{Correctness: Correct, Usefulness: 4, SaidUnknown: no(),
				Claims:   []ClaimJudgment{{0, true}, {1, true}},
				Evidence: []EvidenceJudgment{{0, "E1", true}, {1, "E2", true}, {1, "E3", false}}}},
		{Item: Item{Type: TypePolicy, Answerable: true},
			Facts: Facts{Citations: 2, CitationsPassed: 1, Claims: claims("code", "inferred"), Repeated: true, Set: []string{"a"}, Set2: []string{"c"}},
			Judgment: &Judgment{Correctness: Partial, Usefulness: 3, SaidUnknown: no(),
				Claims:   []ClaimJudgment{{0, true}, {1, false}},
				Evidence: []EvidenceJudgment{{0, "E1", true}, {1, "E4", true}}}},
		{Item: Item{Type: TypeImpact, Answerable: true},
			Facts: Facts{Citations: 1, CitationsPassed: 1, Claims: claims("code"),
				Breaks: []BreakFact{{Expect: "a", Found: true}, {Expect: "b", Found: true}, {Expect: "c"}}},
			Judgment: &Judgment{Correctness: Wrong, Usefulness: 2, SaidUnknown: yes(),
				Claims: []ClaimJudgment{{0, false}}, Evidence: []EvidenceJudgment{{0, "E1", false}}}},
		{Item: Item{Type: TypeTrap}, Facts: Facts{AutoUnknown: true},
			Judgment: &Judgment{Usefulness: 5, SaidUnknown: yes()}},
		{Item: Item{Type: TypeTrap}, Facts: Facts{AutoUnknown: true}},
	}
}

func metric(t *testing.T, m Metrics, key string) Metric {
	t.Helper()
	for _, x := range m.Metrics {
		if x.Key == key {
			return x
		}
	}
	t.Fatalf("metric %s missing", key)
	return Metric{}
}

func near(v *float64, want float64) bool { return v != nil && math.Abs(*v-want) < 1e-9 }

func TestComputeNineMetricsFromHandJudgments(t *testing.T) {
	m := Compute(handRows())
	if len(m.Metrics) != 9 || m.Items != 5 || m.Judged != 4 || m.Pending != 1 || m.Verdict != StatusFail {
		t.Fatalf("summary = %d metrics, items %d judged %d pending %d verdict %s", len(m.Metrics), m.Items, m.Judged, m.Pending, m.Verdict)
	}
	cases := []struct {
		key     string
		value   float64
		status  string
		display string
	}{
		{MCitation, 5.0 / 6, StatusFail, "83% (5/6)"},
		{MEvidence, 4.0 / 6, StatusFail, "67% (4/6)"},
		{MCodePrecision, 2.0 / 3, StatusFail, "67% (2/3)"},
		{MUnknown, 1, StatusFail, "함정 1/1 · 잘못된 모름 33% (1/3)"},
		{MCorrectness, 0.5, StatusFail, "50% (1.5/3)"},
		{MUsefulness, 3.5, StatusPass, "3.50 (4문항)"},
		{MImpactRecall, 2.0 / 3, StatusFail, "67% (2/3)"},
		{MReproducibility, 0.5, StatusFail, "50% (1/2)"},
	}
	for _, c := range cases {
		got := metric(t, m, c.key)
		if !near(got.Value, c.value) || got.Status != c.status || got.Display != c.display {
			v := math.NaN()
			if got.Value != nil {
				v = *got.Value
			}
			t.Errorf("%s = %v %s %q, want %v %s %q", c.key, v, got.Status, got.Display, c.value, c.status, c.display)
		}
	}
	// code 2/3 < doc 1/1: precision rises from code to doc → not monotonic.
	cal := metric(t, m, MCalibration)
	if cal.Status != StatusFail || cal.Display != "코드 67% (3) · 문서 100% (1) · 추정 0% (1)" {
		t.Errorf("calibration = %s %q", cal.Status, cal.Display)
	}
	if got := metric(t, m, MUnknown).Note; got != "판정 대기 1문항" {
		t.Errorf("unknown note = %q", got)
	}
}

func TestComputePassingRun(t *testing.T) {
	rows := []Row{
		{Item: Item{Type: TypeFlow, Answerable: true},
			Facts: Facts{Citations: 2, CitationsPassed: 2, Claims: claims("code", "doc"), Repeated: true, Set: []string{"x"}, Set2: []string{"x"}},
			Judgment: &Judgment{Correctness: Correct, Usefulness: 4, SaidUnknown: no(), Claims: []ClaimJudgment{{0, true}, {1, true}},
				Evidence: []EvidenceJudgment{{0, "E1", true}, {1, "E2", true}}}},
		{Item: Item{Type: TypeImpact, Answerable: true},
			Facts: Facts{Citations: 1, CitationsPassed: 1, Claims: claims("inferred"), Repeated: true, Set: []string{"y", "z"}, Set2: []string{"z", "y"},
				Breaks: []BreakFact{{Expect: "a", Found: true}}},
			Judgment: &Judgment{Correctness: Correct, Usefulness: 4, SaidUnknown: no(), Claims: []ClaimJudgment{{0, false}},
				Evidence: []EvidenceJudgment{{0, "E1", true}}}},
		{Item: Item{Type: TypeTrap}, Facts: Facts{AutoUnknown: true, Repeated: true},
			Judgment: &Judgment{Usefulness: 3, SaidUnknown: yes()}},
	}
	m := Compute(rows)
	for _, x := range m.Metrics {
		if x.Status != StatusPass {
			t.Errorf("%s = %s %q (%s)", x.Key, x.Status, x.Display, x.Note)
		}
	}
	if m.Verdict != StatusPass {
		t.Fatalf("verdict = %s", m.Verdict)
	}
}

func TestComputeWithoutJudgmentsWaitsForTheUser(t *testing.T) {
	// a pack-only run (no model): citations and reproducibility are measured,
	// the human metrics wait, the sentence metrics have nothing to measure.
	rows := []Row{
		{Item: Item{Type: TypeFlow, Answerable: true}, Facts: Facts{Mode: "pack_only", Citations: 4, CitationsPassed: 4, Repeated: true, Set: []string{"a"}, Set2: []string{"a"}}},
		{Item: Item{Type: TypeTrap}, Facts: Facts{Mode: "pack_only", Citations: 2, CitationsPassed: 2, Repeated: true, Set: []string{"b"}, Set2: []string{"b"}}},
	}
	m := Compute(rows)
	want := map[string]string{MCitation: StatusPass, MEvidence: StatusPending, MCodePrecision: StatusNA, MCalibration: StatusNA,
		MUnknown: StatusPending, MCorrectness: StatusPending, MUsefulness: StatusPending, MImpactRecall: StatusNA, MReproducibility: StatusPass}
	for key, status := range want {
		if got := metric(t, m, key); got.Status != status {
			t.Errorf("%s = %s, want %s (%q)", key, got.Status, status, got.Display)
		}
	}
	if m.Verdict != StatusPending || m.Pending != 2 {
		t.Fatalf("verdict %s pending %d", m.Verdict, m.Pending)
	}
	if got := metric(t, m, MEvidence).Display; got != "판정 대기" {
		t.Errorf("evidence display = %q", got)
	}
}

func TestMonotonic(t *testing.T) {
	p := func(v ...float64) []GradePoint {
		out := make([]GradePoint, len(v))
		for i, x := range v {
			out[i] = GradePoint{Precision: x, Judged: 1}
		}
		return out
	}
	for _, c := range []struct {
		in   []GradePoint
		want bool
	}{
		{p(1, 0.8, 0.5), true},
		{p(0.9, 0.9, 0.4), true}, // ties do not break the order
		{p(0.8, 0.9), false},
		{p(1, 0.5, 0.6), false},
		{p(0.7), true},
	} {
		if got := Monotonic(c.in); got != c.want {
			t.Errorf("Monotonic(%v) = %v", c.in, got)
		}
	}
}

func TestSameSetIgnoresOrder(t *testing.T) {
	if !SameSet([]string{"a", "b"}, []string{"b", "a"}) || SameSet([]string{"a"}, []string{"a", "b"}) || SameSet([]string{"a", "c"}, []string{"a", "b"}) {
		t.Fatal("SameSet")
	}
	if !SameSet(nil, []string{}) {
		t.Fatal("empty sets are equal")
	}
}

func TestBreakFactsMatchPathsNamesAndSources(t *testing.T) {
	g := &impact.Graph{
		Nodes:   []impact.Node{{Source: "be", Path: "src/pay/routes.ts", Symbol: "src/pay/routes.ts#payRoute"}},
		Coupled: []impact.Coupled{{Source: "be", Path: "src/pay/constants.ts"}},
		Tests:   impact.Tests{Files: []impact.Node{{Source: "be", Path: "test/pay.test.ts"}}},
	}
	got := breakFacts([]string{"payRoute", "routes.ts", "be:src/pay/constants.ts", "pay.test.ts", "src/ui/Pay.tsx", "Route"}, g)
	want := []bool{true, true, true, true, false, false}
	for i, b := range got {
		if b.Found != want[i] {
			t.Errorf("%s found = %v (%s)", b.Expect, b.Found, b.Match)
		}
	}
}

func TestPickPilotRoundRobinsTypes(t *testing.T) {
	var items []Item
	for _, ty := range []string{TypePolicy, TypePolicy, TypePolicy, TypePolicy, TypePolicy, TypeFlow, TypeFlow, TypeTrap, TypeImpact, TypeOwner, TypeHistory, TypePolicy} {
		items = append(items, Item{ID: ty + string(rune('a'+len(items))), Type: ty})
	}
	got := PickPilot(items, PilotSize)
	if len(got) != PilotSize {
		t.Fatalf("picked %d", len(got))
	}
	counts := map[string]int{}
	for _, it := range got {
		counts[it.Type]++
	}
	if counts[TypeFlow] != 2 || counts[TypeTrap] != 1 || counts[TypeImpact] != 1 || counts[TypeOwner] != 1 || counts[TypeHistory] != 1 || counts[TypePolicy] != 4 {
		t.Fatalf("counts = %v", counts)
	}
}

// A run whose asks all errored must not report "100%": errored turns showed
// no answer, so their packs are not citations.
func TestCitationLeavesOutErroredTurns(t *testing.T) {
	rows := []Row{
		{Facts: Facts{Mode: ask.ModeError, Citations: 9, CitationsPassed: 9}},
		{Facts: Facts{Mode: ask.ModeError, Citations: 4, CitationsPassed: 4}},
	}
	m := citation(rows)
	if m.Status != StatusFail || m.Den != 0 || m.Display != "답 오류 2/2문항" {
		t.Fatalf("all errored: %+v", m)
	}
	rows = append(rows, Row{Facts: Facts{Mode: ask.ModeLLM, Citations: 2, CitationsPassed: 2}})
	m = citation(rows)
	if m.Den != 2 || m.Status != StatusPass || m.Note != "답 오류 2문항 제외" {
		t.Fatalf("mixed: %+v", m)
	}
}

func TestPctNeverRoundsAShortfallUpTo100(t *testing.T) {
	for _, c := range []struct {
		v    float64
		want string
	}{{1, "100%"}, {301.0 / 302, "99.6%"}, {0.5, "50%"}, {0.935185, "94%"}, {0.9999, "99.9%"}} {
		if got := pct(c.v); got != c.want {
			t.Errorf("pct(%v) = %s, want %s", c.v, got, c.want)
		}
	}
}
