package egress

import (
	"strings"

	"github.com/forgen-team/atlas/internal/llm"
)

// CostlyPoint is a point that is on and uses the most expensive model tier
// (Opus). The consent preview names them all, so agreeing to send out never
// hides a task that costs the most (R7 N17).
type CostlyPoint struct {
	Point llm.Point `json:"point"`
	Model string    `json:"model"`
}

// IsCostlyModel reports whether model is in the Opus tier.
func IsCostlyModel(model string) bool {
	return strings.Contains(strings.ToLower(model), "opus")
}

// CostlyPoints lists the points that would send with an Opus model now
// (the environment override and the point switches both applied).
func (s Settings) CostlyPoints() []CostlyPoint {
	out := []CostlyPoint{}
	for _, p := range llm.Points {
		if m := s.Model(p); s.Enabled(p) && IsCostlyModel(m) {
			out = append(out, CostlyPoint{Point: p, Model: m})
		}
	}
	return out
}

// StartsOn are the Opus points that stay on when a provider is chosen for the
// first time: L7 (영향 설명) answers the 변경 영향 question, the main input of
// that screen (2026-12-09 owner). Existing workspaces keep their switches.
var StartsOn = map[llm.Point]bool{llm.L7: true}

// DisableCostlyExcept switches off every point whose model is Opus unless the
// caller set it itself (set has the point) or it is in StartsOn. It is what
// the settings screen does when a provider is chosen for the first time, for
// clients that send a provider without a point list.
func (s *Settings) DisableCostlyExcept(set map[llm.Point]bool) {
	for _, p := range llm.Points {
		if set[p] || StartsOn[p] || !IsCostlyModel(s.Model(p)) {
			continue
		}
		ps := s.Points[p]
		ps.Enabled = false
		s.Points[p] = ps
	}
}
