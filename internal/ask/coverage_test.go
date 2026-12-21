package ask

import (
	"testing"
	"time"
)

// TestTurnCoverage: the pack event and a stored turn read back both carry
// what code the pack's snapshots read — worked out when served, so a turn
// stored before the field existed shows it too.
func TestTurnCoverage(t *testing.T) {
	d := openDB(t)
	e := &Engine{DB: d, WorkspaceID: ws}
	var events []Event
	turn, err := e.Ask(ctx, Input{Question: tokenQ, NoLLM: true}, collect(&events))
	if err != nil {
		t.Fatal(err)
	}
	if c := turn.Coverage; c == nil || len(c.Repos) != 1 || c.Repos[0].Name != "auth" || c.Repos[0].Commit != "a1b2c3d" {
		t.Fatalf("asked turn coverage %+v", turn.Coverage)
	}
	var packCoverage bool
	for _, ev := range events {
		if m, ok := ev.Data.(map[string]any); ok && ev.Type == EventPack && m["coverage"] == turn.Coverage {
			packCoverage = true
		}
	}
	if !packCoverage {
		t.Error("pack event lacks coverage")
	}
	if n := count(t, d, `SELECT COUNT(*) FROM ask_turns WHERE pack_json LIKE '%coverage%' OR answer_json LIKE '%coverage%'`); n != 0 {
		t.Errorf("coverage stored in %d turns", n)
	}
	th, err := GetThread(ctx, d, ws, turn.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	// Never checked against origin: stale.
	if c := th.Turns[0].Coverage; c == nil || len(c.Repos) != 1 || c.Repos[0].Commit != "a1b2c3d" || len(c.Unseen) != 0 || !c.Stale {
		t.Fatalf("stored turn coverage %+v", c)
	}
	// Synced just now: the newest snapshot carries that time and is not stale.
	if _, err := d.Exec(`UPDATE sources SET last_ok_at = ?`, time.Now().UTC().Format("2006-01-02T15:04:05.000Z")); err != nil {
		t.Fatal(err)
	}
	if th, err = GetThread(ctx, d, ws, turn.ThreadID); err != nil {
		t.Fatal(err)
	}
	if c := th.Turns[0].Coverage; c == nil || c.Repos[0].SyncedAt == "" || c.Stale {
		t.Fatalf("synced turn coverage %+v", c)
	}
	// A submodule of the snapshot with no linked source shows as unseen.
	if _, err := d.Exec(`UPDATE snapshots SET submodules_json = '[{"path":"utilities","commit":"x","url":"git@h:o/internal-erp-utilities.git"}]'`); err != nil {
		t.Fatal(err)
	}
	got, err := GetTurn(ctx, d, ws, turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c := got.Coverage; c == nil || len(c.Unseen) != 1 || c.Unseen[0].Name != "internal-erp-utilities" || c.Unseen[0].Repo != "auth" {
		t.Fatalf("unseen %+v", got.Coverage)
	}
}
