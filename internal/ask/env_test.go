package ask

import (
	"testing"

	"github.com/forgen-team/atlas/internal/egress/egresstest"
)

// Workspace on claudecli with consent, ATLAS_LLM_PROVIDER=none: the answer
// is the pack only (AI off) and claude is never started.
func TestEnvNoneAsksNothing(t *testing.T) {
	t.Setenv("ATLAS_LLM_PROVIDER", "")
	d := openDB(t)
	fake := egresstest.NewClaude(t)
	e := &Engine{DB: d, WorkspaceID: ws, LLM: fake.UseClaudeCLI(t, d)}
	t.Setenv("ATLAS_LLM_PROVIDER", "none")
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil || turn.Answer.Mode != ModePackOnly || turn.Answer.Reason != ReasonDisabled || len(turn.Pack.Items) == 0 {
		t.Fatalf("%v %+v", err, turn.Answer)
	}
	if fake.Runs() != 0 || count(t, d, `SELECT COUNT(*) FROM egress_log`) != 0 {
		t.Fatalf("claude ran %d times", fake.Runs())
	}
}
