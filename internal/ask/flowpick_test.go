package ask

import (
	"fmt"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/flow"
)

func pickCands() (*traced, []traced) {
	mk := func(key, path, caller, table string) traced {
		return traced{key: key, path: path, tr: flow.Trace{
			Callers: []flow.Step{{Label: caller}},
			Steps:   []flow.Step{{Label: "handler"}, {Kind: "table", Label: table, Op: "insert"}},
		}}
	}
	best := mk("api:POST /tablet/photo-requests", "POST /tablet/photo-requests", "TabletPhoto.vue", "photo_requests")
	return &best, []traced{
		mk("api:POST /consents", "POST /consents", "ConsentSign.vue", "consents"),
		mk("api:GET /tablet/status", "GET /tablet/status", "TabletHome.vue", "tablets"),
	}
}

// The model reads what the question is about: its pick becomes the start
// point and the scored first one stays among the others.
func TestRerankFlowTakesPick(t *testing.T) {
	d := openDB(t)
	var sent string
	f := asktest.NewFake(t, func(user string) string { sent = user; return `{"pick": 2}` })
	client := &egress.Client{DB: d, Base: f.Use(t, d, true)}
	features := []flow.Feature{{Name: "동의서", Line: "환자가 태블릿으로 동의서에 서명한다", Routes: []flow.FeatureRoute{{Key: "api:POST /consents"}}}}
	best, others := pickCands()
	got, rest := rerankFlow(ctx, client, "태블릿으로 동의서 받는 흐름", features, best, others, nil)
	if got.key != "api:POST /consents" {
		t.Fatalf("picked %s, want POST /consents", got.key)
	}
	if len(rest) != 2 || rest[0].key != "api:POST /tablet/photo-requests" {
		t.Fatalf("others %v", rest)
	}
	for _, w := range []string{"2. POST /consents", "feature: 동의서 — 환자가", "called from: ConsentSign.vue", "insert consents"} {
		if !strings.Contains(sent, w) {
			t.Errorf("prompt lacks %q:\n%s", w, sent)
		}
	}
}

// No client, no consent or a reply out of range keep the scored order.
func TestRerankFlowKeepsOrder(t *testing.T) {
	best, others := pickCands()
	if got, _ := rerankFlow(ctx, nil, "q", nil, best, others, nil); got != best {
		t.Fatal("nil client changed the pick")
	}
	d := openDB(t)
	f := asktest.NewFake(t, func(string) string { return `{"pick": 2}` })
	noConsent := &egress.Client{DB: d, Base: f.Use(t, d, false)}
	if got, _ := rerankFlow(ctx, noConsent, "q", nil, best, others, nil); got != best {
		t.Fatal("no consent changed the pick")
	}
	d2 := openDB(t)
	f2 := asktest.NewFake(t, func(string) string { return `{"pick": 9}` })
	bad := &egress.Client{DB: d2, Base: f2.Use(t, d2, true)}
	if got, _ := rerankFlow(ctx, bad, "q", nil, best, others, nil); got != best {
		t.Fatal("an out-of-range pick changed the pick")
	}
}

// A chain writing the question's subject table is not traded for one that
// only looks like the question: the model sees the first one's rank only.
func TestRerankFlowKeepsRank(t *testing.T) {
	d := openDB(t)
	f := asktest.NewFake(t, func(string) string { return `{"pick": 2}` })
	client := &egress.Client{DB: d, Base: f.Use(t, d, true)}
	best, others := pickCands()
	best.stores = true
	if got, _ := rerankFlow(ctx, client, "q", nil, best, others, nil); got != best {
		t.Fatalf("picked %s over the chain storing the subject", got.key)
	}
	if f.Hits.Load() != 0 {
		t.Fatalf("asked the model %d times with one candidate of the rank", f.Hits.Load())
	}
}

// A pick the model does not repeat is a guess: the scored order stays.
func TestRerankFlowNeedsSamePick(t *testing.T) {
	d := openDB(t)
	n := 0
	f := asktest.NewFake(t, func(string) string { n++; return fmt.Sprintf(`{"pick": %d}`, n+1) })
	client := &egress.Client{DB: d, Base: f.Use(t, d, true)}
	best, others := pickCands()
	if got, _ := rerankFlow(ctx, client, "q", nil, best, others, nil); got != best {
		t.Fatalf("took %s from picks that differ", got.key)
	}
}

// One odd answer among three neither makes nor breaks a pick: the answer
// most asks give is kept, and asking stops once it has the majority.
func TestRerankFlowMajority(t *testing.T) {
	d := openDB(t)
	answers := []int{2, 3, 2}
	n := 0
	f := asktest.NewFake(t, func(string) string { p := answers[n%len(answers)]; n++; return fmt.Sprintf(`{"pick": %d}`, p) })
	client := &egress.Client{DB: d, Base: f.Use(t, d, true)}
	best, others := pickCands()
	if got, _ := rerankFlow(ctx, client, "q", nil, best, others, nil); got.key != "api:POST /consents" {
		t.Fatalf("picked %s, want the majority POST /consents", got.key)
	}
	if f.Hits.Load() != 3 {
		t.Fatalf("asked %d times, want 3", f.Hits.Load())
	}
}

func TestMajorityPick(t *testing.T) {
	for _, c := range []struct {
		answers []int
		want    int
		asks    int
	}{
		{[]int{2, 2}, 2, 2},    // two the same: the third is not asked
		{[]int{2, 3, 2}, 2, 3}, // one odd answer
		{[]int{2, 3, 4}, 0, 3}, // no majority
		{[]int{0, 1, 0}, 0, 3}, // failures: the third ask decides, and failure wins
		{[]int{1, 1}, 1, 2},    // the scored first itself
		{[]int{3, 0, 3}, 3, 3}, // a failed ask among them
	} {
		i := 0
		got := majorityPick(3, func() int { p := c.answers[i]; i++; return p })
		if got != c.want || i != c.asks {
			t.Errorf("%v: got %d after %d asks, want %d after %d", c.answers, got, i, c.want, c.asks)
		}
	}
}

// A start point found by meaning is shown after the first: picked, it
// becomes the start and every ranked one stays among the others; not
// picked, the scored order stays.
func TestRerankFlowTakesExtra(t *testing.T) {
	d := openDB(t)
	var sent string
	f := asktest.NewFake(t, func(user string) string { sent = user; return `{"pick": 2}` })
	client := &egress.Client{DB: d, Base: f.Use(t, d, true)}
	best, others := pickCands()
	extra := []traced{{key: "api:POST /cti/ring", path: "POST /cti/ring", tr: flow.Trace{Steps: []flow.Step{{Label: "ring"}, {Label: "findPatient"}}}}}
	got, rest := rerankFlow(ctx, client, "전화 오면 누가 뜨나", nil, best, others, extra)
	if got.key != "api:POST /cti/ring" {
		t.Fatalf("picked %s, want the extra", got.key)
	}
	if len(rest) != 3 || rest[0].key != best.key {
		t.Fatalf("others %v", rest)
	}
	if !strings.Contains(sent, "2. POST /cti/ring") || !strings.Contains(sent, "3. POST /consents") {
		t.Errorf("prompt order:\n%s", sent)
	}
	f1 := asktest.NewFake(t, func(string) string { return `{"pick": 3}` })
	c1 := &egress.Client{DB: d, Base: f1.Use(t, d, true)}
	if got, rest := rerankFlow(ctx, c1, "q", nil, best, others, extra); got.key != "api:POST /consents" || len(rest) != 2 {
		t.Fatalf("ranked pick %s, others %d", got.key, len(rest))
	}
}

// A chain no file of which the other sources found leaves them more of
// the pack; one they touched, or one found by meaning, keeps flowBudget.
func TestFlowItemBudget(t *testing.T) {
	if got := flowItemBudget(traced{}); got != flowLoneBudget {
		t.Errorf("lone chain budget %d, want %d", got, flowLoneBudget)
	}
	if got := flowItemBudget(traced{overlap: 2}); got != flowBudget {
		t.Errorf("touched chain budget %d, want %d", got, flowBudget)
	}
	if flowLoneBudget >= flowBudget || flowLoneBudget <= flowCoreItems {
		t.Errorf("flowLoneBudget %d out of (%d, %d)", flowLoneBudget, flowCoreItems, flowBudget)
	}
}
