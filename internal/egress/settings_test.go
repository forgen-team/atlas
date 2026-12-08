package egress

import (
	"testing"

	"github.com/forgen-team/atlas/internal/llm"
)

// A workspace saved before L9 existed keeps its L4 choice for journeys: the
// stored JSON is not rewritten, L9 follows L4 when it has no entry.
func TestL9FollowsL4WhenNotStored(t *testing.T) {
	db := newDB(t)
	raw := `{"provider":"anthropic","points":{"L4":{"enabled":false,"model":"claude-opus-5-5"}},"maxCallsPerDay":10}`
	if err := setSetting(ctx, db, KeyLLM, raw); err != nil {
		t.Fatal(err)
	}
	s, err := Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if s.Points[llm.L9] != s.Points[llm.L4] || s.Enabled(llm.L9) || s.Model(llm.L9) != "claude-opus-5-5" {
		t.Fatalf("L9 = %+v, want L4 %+v", s.Points[llm.L9], s.Points[llm.L4])
	}
	if !s.Points[llm.L1].Enabled || s.Model(llm.L1) != llm.ModelFast {
		t.Fatalf("other points keep the defaults: %+v", s.Points[llm.L1])
	}
	if got, _ := getSetting(ctx, db, KeyLLM); got != raw {
		t.Fatalf("stored settings rewritten: %s", got)
	}

	// Once L9 is saved, it is its own.
	s.Points[llm.L9] = PointSetting{Enabled: true}
	if err := Save(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	if s, _ = Load(ctx, db); !s.Points[llm.L9].Enabled || s.Points[llm.L4].Enabled || s.Model(llm.L9) != llm.ModelStandard {
		t.Fatalf("saved L9 = %+v, L4 = %+v", s.Points[llm.L9], s.Points[llm.L4])
	}
}

func TestL9LabelAndDefaults(t *testing.T) {
	if PointLabel(llm.L9) != "User journeys" {
		t.Fatalf("label %q", PointLabel(llm.L9))
	}
	d := Defaults()
	if !d.Points[llm.L9].Enabled || d.JourneyAuto() != DefaultJourneyAutoLimit || d.JourneyRetry() != DefaultJourneyRetryLimit {
		t.Fatalf("defaults %+v", d)
	}
	d.JourneyRetryLimit = -1
	if d.Validate() == nil {
		t.Fatal("negative retry limit accepted")
	}
}
