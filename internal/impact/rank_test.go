package impact

import (
	"reflect"
	"testing"
)

func rn(src, p string, score float64, viaKind string) Node {
	return Node{SourceID: src, Source: "repo-" + src, Path: p, Score: score, Depth: 1, Via: &Via{Kind: viaKind, Certainty: "static"}}
}

func rankOrder(rs []Ranked) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.SourceID+":"+r.Path)
	}
	return out
}

func TestRankMergesReasonsAndPrefersNearFiles(t *testing.T) {
	g := Graph{
		Seeds: []Node{{SourceID: "BE", Source: "repo-BE", Path: "src/pay/service.ts"}},
		Nodes: []Node{
			rn("BE", "src/report/far.ts", 0.8, "import"),         // static, far folder
			rn("BE", "src/pay/near.ts", 0.8, "import"),           // static, same folder
			rn("BE", "src/pay/both.ts", 0.8, "call_resolved"),    // also co-changed
			rn("FE", "src/pay/page.vue", 0.8, "http"),            // other repository: no folder bonus
			rn("BE", "src/pay/service.ts", 0.8, "call_resolved"), // the seed's own file: left out
		},
		Related: []Node{rn("BE", "src/other/sibling.ts", 0, relSibling)},
		Coupled: []Coupled{{SourceID: "BE", Source: "repo-BE", Path: "src/pay/both.ts", Support: 10, Confidence: 0.9}},
	}
	got := Rank(g)
	want := []string{"BE:src/pay/both.ts", "BE:src/pay/near.ts", "BE:src/report/far.ts", "FE:src/pay/page.vue", "BE:src/other/sibling.ts"}
	if order := rankOrder(got); !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v", order)
	}
	if !reflect.DeepEqual(got[0].Reasons, []string{"node", "coupled"}) || !reflect.DeepEqual(got[4].Reasons, []string{"related:sibling"}) {
		t.Fatalf("reasons = %v / %v", got[0].Reasons, got[4].Reasons)
	}
	for _, r := range got {
		if r.Score <= 0 || r.Score >= 1 {
			t.Fatalf("score %v of %s is not a 0..1 likelihood", r.Score, r.Path)
		}
	}
}

// Evidence order: among files equally far from the change, a direct static
// link beats an HTTP string match, which beats a name-only call, which
// beats a caller of a caller (depth 2) — the fan-out of a busy file.
func TestRankFollowsEvidence(t *testing.T) {
	seed := Node{SourceID: "BE", Source: "repo-BE", Path: "src/pay/service.ts"}
	node := func(p string, depth int, kind, cert string) Node {
		return Node{SourceID: "BE", Source: "repo-BE", Path: p, Depth: depth, Via: &Via{Kind: kind, Certainty: cert}}
	}
	g := Graph{Seeds: []Node{seed}, Nodes: []Node{
		node("src/a/indirect.ts", 2, "import", "static"),
		node("src/a/byname.ts", 1, "call_name_only", "name_only"),
		node("src/a/byhttp.ts", 1, "http", "string_match"),
		node("src/a/static.ts", 1, "import", "static"),
	}}
	want := []string{"BE:src/a/static.ts", "BE:src/a/byhttp.ts", "BE:src/a/byname.ts", "BE:src/a/indirect.ts"}
	if order := rankOrder(Rank(g)); !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v", order)
	}
}

// Fan-out is held down: twenty callers of a caller (depth 2, far away) do
// not push the direct users and the co-changed file out of the top.
func TestRankSuppressesFanOut(t *testing.T) {
	g := Graph{Seeds: []Node{{SourceID: "BE", Source: "repo-BE", Path: "src/pay/service.ts"}}}
	for i := range 20 {
		g.Nodes = append(g.Nodes, Node{SourceID: "BE", Source: "repo-BE", Path: "src/report/r" + string(rune('a'+i)) + ".ts", Depth: 2, Via: &Via{Kind: "import", Certainty: "static"}})
	}
	g.Nodes = append(g.Nodes, rn("BE", "src/billing/user.ts", 0.8, "import"))
	g.Coupled = []Coupled{{SourceID: "BE", Source: "repo-BE", Path: "src/claims/rules.ts", Support: 6, Confidence: 0.8}}
	top := rankOrder(Rank(g))[:2]
	want := []string{"BE:src/billing/user.ts", "BE:src/claims/rules.ts"}
	if !reflect.DeepEqual(top, want) {
		t.Fatalf("top = %v", top)
	}
}

// Co-change adds to static evidence, grows with support and confidence, and
// alone lifts a file above a look-together guess.
func TestRankAddsCoChange(t *testing.T) {
	seed := Node{SourceID: "BE", Source: "repo-BE", Path: "src/pay/service.ts"}
	g := Graph{Seeds: []Node{seed},
		Nodes:   []Node{rn("BE", "src/x/static.ts", 0.8, "import"), rn("BE", "src/x/staticcoupled.ts", 0.8, "import")},
		Related: []Node{rn("BE", "src/x/guess.ts", 0, relCoDep)},
		Coupled: []Coupled{
			{SourceID: "BE", Source: "repo-BE", Path: "src/x/staticcoupled.ts", Support: 4, Confidence: 0.5},
			{SourceID: "BE", Source: "repo-BE", Path: "src/x/often.ts", Support: 12, Confidence: 0.9},
			{SourceID: "BE", Source: "repo-BE", Path: "src/x/seldom.ts", Support: 3, Confidence: 0.3},
		},
	}
	got := Rank(g)
	score := map[string]float64{}
	for _, r := range got {
		score[r.Path] = r.Score
	}
	switch {
	case score["src/x/staticcoupled.ts"] <= score["src/x/static.ts"]:
		t.Error("co-change does not add to a static link")
	case score["src/x/often.ts"] <= score["src/x/seldom.ts"]:
		t.Error("more support and confidence do not rank higher")
	case score["src/x/seldom.ts"] <= score["src/x/guess.ts"]:
		t.Error("co-change ranks below a look-together guess")
	}
}

// Path and history context: a file named like the change, a test, and a
// file changed often rank higher; docs and config rank lower.
func TestRankContext(t *testing.T) {
	seed := Node{SourceID: "BE", Source: "repo-BE", Path: "src/pay/discountService.ts"}
	use := func(p string) Node {
		return Node{SourceID: "BE", Source: "repo-BE", Path: p, Depth: 1, Via: &Via{Kind: "import", Certainty: "static"}}
	}
	g := Graph{Seeds: []Node{seed}, Uses: []Node{use("src/lib/discountRules.ts"), use("src/lib/money.ts"), use("src/lib/busy.ts"), use("src/lib/README.md")},
		churn: map[string]int{"BE:src/lib/busy.ts": 5}}
	want := []string{"BE:src/lib/discountRules.ts", "BE:src/lib/busy.ts", "BE:src/lib/money.ts", "BE:src/lib/README.md"}
	if order := rankOrder(Rank(g)); !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v", order)
	}
	if s := nameShare("src/pay/discountService.ts", "src/pay/__tests__/discountService.spec.ts"); s != 1 {
		t.Fatalf("name share of a test pair = %v", s)
	}
}

func TestAnalyzeKeepsRanked(t *testing.T) {
	db := fixture(t, "")
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Ranked) == 0 || len(g.Ranked) > RankedKept {
		t.Fatalf("ranked = %d", len(g.Ranked))
	}
	for i := 1; i < len(g.Ranked); i++ {
		if g.Ranked[i].Score > g.Ranked[i-1].Score {
			t.Fatalf("not sorted at %d: %+v", i, g.Ranked)
		}
	}
	for _, r := range g.Ranked {
		if r.Path == "src/pay/service.ts" {
			t.Fatal("the changed file is ranked")
		}
	}
	// The audit harness ranks the returned graph again: same order.
	if again := Rank(g); !reflect.DeepEqual(rankOrder(again[:len(g.Ranked)]), rankOrder(g.Ranked)) {
		t.Fatalf("Rank(g) differs from g.Ranked")
	}
}
