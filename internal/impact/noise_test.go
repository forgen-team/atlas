package impact

import "testing"

// A reached test leaves the "호출·의존" list but stays in Tests and in the
// ranking; with IncludeNoise nothing moves (DESIGN §12.1 "노이즈 빼기").
func TestNoiseHiddenButTestsKept(t *testing.T) {
	in := Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}, Depth: 3}
	g := analyze(t, in)
	spec := "src/pay/service.spec.ts"
	has := func(list []Node) bool {
		for _, n := range list {
			if n.Path == spec {
				return true
			}
		}
		return false
	}
	if has(g.Nodes) || !has(g.Hidden) || !has(g.Tests.Files) {
		t.Errorf("spec: in nodes %v, hidden %v, tests %v", has(g.Nodes), has(g.Hidden), has(g.Tests.Files))
	}
	ranked := false
	for _, r := range g.Ranked {
		ranked = ranked || r.Path == spec
	}
	if !ranked {
		t.Error("the reached test stays in the ranking")
	}
	in.IncludeNoise = true
	all := analyze(t, in)
	if !has(all.Nodes) || len(all.Hidden) != 0 || !all.NoiseIncluded {
		t.Errorf("with noise: in nodes %v, hidden %d", has(all.Nodes), len(all.Hidden))
	}
}
