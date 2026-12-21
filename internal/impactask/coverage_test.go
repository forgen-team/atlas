package impactask

import "testing"

// TestTurnCoverage: a done turn shows the snapshots its run walked; when the
// run is gone (a Witems full copy replaced the workspace database) the
// turn's time finds the same snapshots.
func TestTurnCoverage(t *testing.T) {
	e := newEnv(t)
	s := e.service(t, true, nil)
	turn, err := s.Ask(ctx, e.ws, Input{Question: "인증 토큰 만료 시간을 바꾸면 어디가 깨질까?"})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Coverage != nil {
		t.Errorf("working turn has coverage %+v", turn.Coverage)
	}
	got := last(done(t, s, e.ws, turn.ThreadID))
	if got.State != StateDone || got.RunID == "" {
		t.Fatalf("turn = %+v", got)
	}
	if c := got.Coverage; c == nil || len(c.Repos) != 1 || c.Repos[0].Name != "auth" || c.Repos[0].Commit != "a1b2c3d" {
		t.Fatalf("coverage %+v", got.Coverage)
	}
	if _, err := e.ws.DB().Exec(`DELETE FROM impact_runs WHERE id = ?`, got.RunID); err != nil {
		t.Fatal(err)
	}
	th, err := s.Thread(ctx, e.ws, turn.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	if c := last(th).Coverage; c == nil || len(c.Repos) != 1 || c.Repos[0].Commit != "a1b2c3d" {
		t.Fatalf("coverage without the run %+v", c)
	}
}
