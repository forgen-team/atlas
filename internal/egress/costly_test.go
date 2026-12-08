package egress

import (
	"testing"

	"github.com/forgen-team/atlas/internal/llm"
)

func TestCostlyPoints(t *testing.T) {
	s := Defaults()
	if got := s.CostlyPoints(); len(got) != 0 {
		t.Fatalf("provider none sends nothing, got %+v", got)
	}
	s.Provider = llm.ProviderClaudeCLI
	got := s.CostlyPoints()
	if len(got) != 2 || got[0].Point != llm.L6 || got[1].Point != llm.L7 || got[0].Model != llm.ModelDeep {
		t.Fatalf("Opus points: %+v", got)
	}
	s.Points[llm.L7] = PointSetting{Enabled: false}
	if got := s.CostlyPoints(); len(got) != 1 || got[0].Point != llm.L6 {
		t.Fatalf("L7 off: %+v", got)
	}
	// a point moved to a cheaper model is not listed; one moved to Opus is
	s.Points[llm.L6] = PointSetting{Enabled: true, Model: llm.ModelStandard}
	s.Points[llm.L9] = PointSetting{Enabled: true, Model: llm.ModelDeep}
	if got := s.CostlyPoints(); len(got) != 1 || got[0].Point != llm.L9 {
		t.Fatalf("model overrides: %+v", got)
	}
}

func TestDisableCostlyExcept(t *testing.T) {
	s := Defaults()
	s.DisableCostlyExcept(map[llm.Point]bool{llm.L7: true})
	for _, p := range llm.Points {
		want := p != llm.L6 // L6 is Opus and the caller did not set it; L7 was set by the caller
		if s.Points[p].Enabled != want {
			t.Errorf("%s enabled = %v, want %v", p, s.Points[p].Enabled, want)
		}
	}
}
