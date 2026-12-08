package narrate

import (
	"errors"
	"testing"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/egress/egresstest"
	"github.com/forgen-team/atlas/internal/flow/flowtest"
	"github.com/forgen-team/atlas/internal/fullcopy"
	"github.com/forgen-team/atlas/internal/llm"
)

// Workspace on claudecli with consent, ATLAS_LLM_PROVIDER=none: no narration
// point, journey (automatic or [설명 만들기]) or preview sends, no journey
// job is queued, and the list does not promise "설명 준비 중".
func TestEnvNoneSendsNoNarration(t *testing.T) {
	t.Setenv("ATLAS_LLM_PROVIDER", "")
	fake := egresstest.NewClaude(t)
	db := flowtest.Open(t)
	c := fake.UseClaudeCLI(t, db)
	cardsDB := openDB(t)
	seed(t, cardsDB)
	cc := fake.UseClaudeCLI(t, cardsDB)
	if on, err := AutoNarrate(ctx, db); !on || err != nil {
		t.Fatalf("baseline: autoNarrate %v %v", on, err)
	}

	t.Setenv("ATLAS_LLM_PROVIDER", "none")
	if r := autoRun(t, db, c); r.Skipped != AutoSkipOff || r.Tried != 0 {
		t.Fatalf("auto %+v", r)
	}
	if err := QueueJourneys(ctx, db, ws); err != nil || jobCount(t, db) != 0 {
		t.Fatalf("queued: %d %v", jobCount(t, db), err)
	}
	if on, err := AutoNarrate(ctx, db); on || err != nil {
		t.Fatalf("autoNarrate %v %v", on, err)
	}
	if _, err := NarrateJourney(ctx, db, c, payID); !errors.Is(err, llm.ErrDisabled) {
		t.Fatalf("[설명 만들기]: %v", err)
	}
	res, err := Run(ctx, cardsDB, cc, ws, Options{Points: Points})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range res.Points {
		if !p.Disabled {
			t.Errorf("%s ran: %+v", p.Point, p)
		}
	}
	pv, err := Preview(ctx, cardsDB, Options{Points: Points})
	if err != nil || pv.Provider != llm.ProviderNone || pv.ConsentValid {
		t.Fatalf("preview %+v %v", pv, err)
	}
	for _, p := range pv.Points {
		if p.Enabled {
			t.Errorf("preview %s enabled", p.Point)
		}
	}

	// A copy (Witems) with the Mac's consent: still off on this machine.
	exec(t, db, `INSERT INTO settings (key, value) VALUES (?, 'sha'), (?, '1')`, fullcopy.KeySHA256, fullcopy.KeyMacConsent)
	if on, err := AutoNarrate(ctx, db); on || err != nil {
		t.Fatalf("copy: autoNarrate %v %v", on, err)
	}
	if n := fake.Runs(); n != 0 {
		t.Fatalf("claude ran %d times under ATLAS_LLM_PROVIDER=none", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM llm_calls`) + count(t, cardsDB, `SELECT COUNT(*) FROM llm_calls`); n != 0 {
		t.Fatalf("llm_calls %d", n)
	}
	if s, err := egress.Load(ctx, db); err != nil || s.Provider != llm.ProviderClaudeCLI {
		t.Fatalf("stored provider %q %v", s.Provider, err)
	}
}
