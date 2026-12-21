package impact

import (
	"slices"
	"testing"
)

// A hint and everything first reached from it go under "더 보기" marked
// Hint; the main result and Truncated are what they are without hints.
func TestHintsFoldUnderMore(t *testing.T) {
	in := Input{Kind: KindSymbols, Targets: []string{"src/util/legacy.ts#legacyCalc"}}
	base := analyze(t, in)
	in.HintSymbolIDs = []int64{symCalc, 999999} // an id outside the latest snapshots is skipped
	g := analyze(t, in)

	ids := func(ns []Node) []string {
		var out []string
		for _, n := range ns {
			out = append(out, n.ID)
		}
		return out
	}
	if !slices.Equal(ids(g.Nodes), ids(base.Nodes)) || !slices.Equal(ids(g.Seeds), ids(base.Seeds)) {
		t.Fatalf("main result changed: nodes %v → %v, seeds %v → %v", ids(base.Nodes), ids(g.Nodes), ids(base.Seeds), ids(g.Seeds))
	}
	if g.Truncated != base.Truncated {
		t.Fatalf("truncated %v → %v", base.Truncated, g.Truncated)
	}
	more := map[string]Node{}
	for _, n := range g.More {
		more[n.ID] = n
	}
	for _, id := range []string{sid(symCalc), sid(symRoute)} {
		n, ok := more[id]
		if !ok {
			t.Fatalf("%s not under more; more = %v", id, ids(g.More))
		}
		if !n.Hint {
			t.Errorf("%s not marked hint", id)
		}
	}
	for _, n := range g.Nodes {
		if n.Hint {
			t.Errorf("main node %s marked hint", n.ID)
		}
	}
}

// A hint the main walk already reached stays as it is.
func TestHintAlreadyReached(t *testing.T) {
	in := Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}}
	base := byID(analyze(t, in))
	in.HintSymbolIDs = []int64{symRoute}
	got := byID(analyze(t, in))
	if b, g := base[sid(symRoute)], got[sid(symRoute)]; g.Hint || g.Depth != b.Depth {
		t.Fatalf("payRoute = %+v, want as without hints %+v", g, b)
	}
}

// stemKin does not lift a hint node into the main result.
func TestStemKinKeepsHints(t *testing.T) {
	seeds := []Node{{ID: "s1", Path: "src/declines/services/declines.ts"}}
	more := []Node{{ID: "s4", Path: "src/desk/triggers/declines.ts", Depth: 1, Hint: true}}
	nodes, more := stemKin(seeds, nil, more)
	if len(nodes) != 0 || len(more) != 1 {
		t.Fatalf("nodes %v more %v", nodes, more)
	}
}
