package eval

import (
	"errors"
	"testing"

	"github.com/forgen-team/atlas/internal/egress/egresstest"
)

// Workspace on claudecli with consent, ATLAS_LLM_PROVIDER=none: no question
// draft starts.
func TestEnvNoneStartsNoDraft(t *testing.T) {
	t.Setenv("ATLAS_LLM_PROVIDER", "")
	db := draftDB(t)
	fake := egresstest.NewClaude(t)
	fake.UseClaudeCLI(t, db)
	if err := DraftReady(ctx, db); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	t.Setenv("ATLAS_LLM_PROVIDER", "none")
	q := &fakeQueue{}
	if _, err := StartDraft(ctx, db, q, ws, DraftOptions{}); !errors.Is(err, ErrNeedsLLM) || len(q.inputs) != 0 || fake.Runs() != 0 {
		t.Fatalf("%v, %d queued, %d runs", err, len(q.inputs), fake.Runs())
	}
}
