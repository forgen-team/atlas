package mcpserver

import (
	"database/sql"
	"testing"

	"github.com/forgen-team/atlas/internal/egress/egresstest"
	"github.com/forgen-team/atlas/internal/llm"
)

// Workspace on claudecli with consent, ATLAS_LLM_PROVIDER=none: the ask
// tool answers with the evidence pack only and claude is never started.
func TestEnvNoneAskSendsNothing(t *testing.T) {
	t.Setenv("ATLAS_LLM_PROVIDER", "")
	f := newFixture(t)
	fake := egresstest.NewClaude(t)
	var base llm.Config
	f.write(t, func(db *sql.DB) { base = fake.UseClaudeCLI(t, db).Base })
	t.Setenv("ATLAS_LLM_PROVIDER", "none")
	cs := connect(t, Options{DataDir: f.dir, LLMBase: &base})
	if sum, body := call(t, cs, "ask", map[string]any{"question": tokenQ}); body["mode"] != "pack_only" {
		t.Fatalf("%s %v", sum, body)
	}
	if fake.Runs() != 0 || f.count(t, `SELECT COUNT(*) FROM egress_log`) != 0 {
		t.Fatalf("claude ran %d times", fake.Runs())
	}
}
