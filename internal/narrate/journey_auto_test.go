package narrate

import (
	"database/sql"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/flow/flowtest"
	"github.com/forgen-team/atlas/internal/fullcopy"
	"github.com/forgen-team/atlas/internal/llm"
)

// badJourney keeps no step (n77 is on no chain): a failed try.
const badJourney = `{"name":"x","steps":[{"text":"지어낸 단계","nodes":["n77"]}]}`

func autoRun(t *testing.T, db *sql.DB, c *egress.Client) JourneyAutoResult {
	t.Helper()
	r, err := AutoNarrateJourneys(ctx, db, c, 0)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func reachOf(t *testing.T, db *sql.DB, id string) int {
	t.Helper()
	jf, err := flow.Journey(ctx, db, id, flow.DefaultDepth)
	if err != nil {
		t.Fatal(err)
	}
	return reach(jf.Trace)
}

// lastJourney is the journey function of the last prompt sent.
func lastJourney(f *fakeLLM) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	u := f.users[len(f.users)-1]
	for _, fn := range []string{"onPay", "onLoad"} {
		if strings.Contains(u, "함수 "+fn) {
			return fn
		}
	}
	return u
}

// One run narrates at most the limit, more APIs and tables first; the same
// input is not sent again; a failed try is stored and tried again after the
// journeys that are new or changed; a failed re-narration keeps the last
// narration (shown as stale).
func TestAutoNarrateJourneys(t *testing.T) {
	db := flowtest.Open(t)
	var badPay, badLoad atomic.Bool
	badLoad.Store(true)
	f := newFake(t, func(_ int, _, user string) string {
		if (strings.Contains(user, "함수 onLoad") && badLoad.Load()) || (strings.Contains(user, "함수 onPay") && badPay.Load()) {
			return badJourney
		}
		return journeyFake
	})
	c := client(t, db, f, func(s *egress.Settings) { s.JourneyAutoLimit = 1 })
	if p, l := reachOf(t, db, payID), reachOf(t, db, loadID); p <= l {
		t.Fatalf("fixture: onPay must reach more APIs and tables (%d) than onLoad (%d)", p, l)
	}

	r := autoRun(t, db, c)
	if r.Journeys != 2 || r.Pending != 2 || r.Limit != 1 || r.Tried != 1 || r.Done != 1 || f.count() != 1 || lastJourney(f) != "onPay" {
		t.Fatalf("first run %+v, %d calls, last %s", r, f.count(), lastJourney(f))
	}
	list, err := ListJourneys(ctx, db, flow.JourneyFilter{})
	if err != nil || list[1].ID != payID || !list[1].Named || list[0].Named {
		t.Fatalf("list after the first run %+v %v", list, err)
	}

	r = autoRun(t, db, c)
	if r.Pending != 1 || r.Failed != 1 || r.Done != 0 || lastJourney(f) != "onLoad" || len(r.Errors) != 1 {
		t.Fatalf("second run %+v", r)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM narrate_outputs WHERE point = 'L9' AND target_id = ? AND state = 'failed'`, loadID); n != 1 {
		t.Fatalf("failed try not stored: %d", n)
	}
	if d, err := GetJourney(ctx, db, loadID); err != nil || d.Narration != nil || d.Journey.Named {
		t.Fatalf("a failed first try shows nothing: %+v %v", d, err)
	}

	// onPay's input changes: it goes before onLoad's retry, and its failed
	// re-narration keeps the last one, stale.
	exec(t, db, `UPDATE cards SET status = 'needs_recheck' WHERE id = ?`, flowtest.CardCap)
	badPay.Store(true)
	calls := f.count()
	r = autoRun(t, db, c)
	if r.Pending != 2 || r.Tried != 1 || r.Failed != 1 || lastJourney(f) != "onPay" || f.count() != calls+1 {
		t.Fatalf("third run %+v, %d calls", r, f.count()-calls)
	}
	d, err := GetJourney(ctx, db, payID)
	if err != nil || d.Narration == nil || !d.Narration.Stale || d.Narration.Name != "결제하기" || !d.Journey.Named {
		t.Fatalf("failed re-narration must keep the last one, stale: %+v %v", d.Narration, err)
	}

	badPay.Store(false)
	badLoad.Store(false)
	r = autoRun(t, db, c)
	if r.Tried != 1 || r.Done != 1 || lastJourney(f) != "onPay" {
		t.Fatalf("fourth run %+v last %s", r, lastJourney(f))
	}
	r = autoRun(t, db, c)
	if r.Tried != 1 || r.Done != 1 || lastJourney(f) != "onLoad" {
		t.Fatalf("fifth run (retry) %+v last %s", r, lastJourney(f))
	}
	calls = f.count()
	if r = autoRun(t, db, c); r.Pending != 0 || r.Tried != 0 || f.count() != calls {
		t.Fatalf("nothing changed: %+v, %d calls", r, f.count()-calls)
	}
	if d, err := GetJourney(ctx, db, payID); err != nil || d.Narration.Stale {
		t.Fatalf("narrated again: %+v %v", d.Narration, err)
	}
}

func jobCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	return count(t, db, `SELECT COUNT(*) FROM jobs WHERE kind = ?`, JourneyJobKind)
}

// With AI off (provider none, the L9 point off, or — settings saved before
// L9 existed — the L4 point off), without consent, or on
// a copy received from the Mac (Witems, even with the server's consent)
// nothing is sent and no job is queued.
func TestAutoNarrateJourneysSkips(t *testing.T) {
	f := newFake(t, func(int, string, string) string { return journeyFake })
	for _, tc := range []struct {
		name string
		set  func(t *testing.T, db *sql.DB)
		want string
	}{
		{"provider none", func(t *testing.T, db *sql.DB) {
			client(t, db, f, nil)
			s := egress.Defaults()
			if err := egress.Save(ctx, db, s); err != nil {
				t.Fatal(err)
			}
		}, AutoSkipOff},
		{"L9 off", func(t *testing.T, db *sql.DB) {
			client(t, db, f, func(s *egress.Settings) { s.Points[llm.L9] = egress.PointSetting{Enabled: false} })
		}, AutoSkipOff},
		{"L4 off in settings without L9", func(t *testing.T, db *sql.DB) {
			client(t, db, f, nil)
			exec(t, db, `UPDATE settings SET value = json_set(json_remove(value, '$.points.L9'), '$.points.L4.enabled', json('false')) WHERE key = ?`, egress.KeyLLM)
		}, AutoSkipOff},
		{"no consent", func(t *testing.T, db *sql.DB) {
			client(t, db, f, nil)
			if err := egress.Revoke(ctx, db); err != nil {
				t.Fatal(err)
			}
		}, AutoSkipConsent},
		{"copy", func(t *testing.T, db *sql.DB) {
			client(t, db, f, nil)
			exec(t, db, `INSERT INTO settings (key, value) VALUES (?, 'sha')`, fullcopy.KeySHA256)
		}, AutoSkipCopy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := flowtest.Open(t)
			tc.set(t, db)
			c := &egress.Client{DB: db, Base: llm.Config{AnthropicAPIKey: "sk-test-0000", AnthropicBaseURL: f.srv.URL}}
			calls := f.count()
			if r := autoRun(t, db, c); r.Skipped != tc.want || r.Tried != 0 || f.count() != calls {
				t.Fatalf("%+v, %d calls", r, f.count()-calls)
			}
			if err := QueueJourneys(ctx, db, ws); err != nil || jobCount(t, db) != 0 {
				t.Fatalf("queued while off: %d %v", jobCount(t, db), err)
			}
			if on, err := AutoNarrate(ctx, db); on || err != nil {
				t.Fatalf("autoNarrate %v %v", on, err)
			}
		})
	}
}

// The job is queued once per workspace while one waits; the list flag is on.
func TestQueueJourneys(t *testing.T) {
	db := flowtest.Open(t)
	client(t, db, newFake(t, func(int, string, string) string { return journeyFake }), nil)
	for range 2 {
		if err := QueueJourneys(ctx, db, ws); err != nil {
			t.Fatal(err)
		}
	}
	if n := jobCount(t, db); n != 1 {
		t.Fatalf("jobs %d", n)
	}
	if on, err := AutoNarrate(ctx, db); !on || err != nil {
		t.Fatalf("autoNarrate %v %v", on, err)
	}
}

// On a copy the flag follows the Mac: its consent (marked by fullsync) and
// its L9 switch, not the server's own consent.
func TestAutoNarrateOnCopy(t *testing.T) {
	db := flowtest.Open(t)
	client(t, db, newFake(t, func(int, string, string) string { return journeyFake }), nil)
	exec(t, db, `INSERT INTO settings (key, value) VALUES (?, 'sha')`, fullcopy.KeySHA256)
	if on, err := AutoNarrate(ctx, db); on || err != nil {
		t.Fatalf("no Mac consent: %v %v", on, err)
	}
	exec(t, db, `INSERT INTO settings (key, value) VALUES (?, '1')`, fullcopy.KeyMacConsent)
	if on, err := AutoNarrate(ctx, db); !on || err != nil {
		t.Fatalf("Mac consent: %v %v", on, err)
	}
	s, err := egress.Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	s.Points[llm.L9] = egress.PointSetting{Enabled: false}
	if err := egress.Save(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	if on, err := AutoNarrate(ctx, db); on || err != nil {
		t.Fatalf("Mac's L9 off: %v %v", on, err)
	}
}

// Journeys follow the L9 setting, not L4: L4 off with L9 on still narrates,
// with L9's model, and the calls are recorded under L9.
func TestAutoNarrateFollowsL9(t *testing.T) {
	db := flowtest.Open(t)
	f := newFake(t, func(int, string, string) string { return journeyFake })
	c := client(t, db, f, func(s *egress.Settings) {
		s.Points[llm.L4] = egress.PointSetting{Enabled: false}
		s.Points[llm.L9] = egress.PointSetting{Enabled: true, Model: "claude-opus-5-5"}
	})
	if r := autoRun(t, db, c); r.Skipped != "" || r.Done != 2 {
		t.Fatalf("%+v", r)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM llm_calls WHERE point = 'L9' AND model = 'claude-opus-5-5'`); n != 2 {
		t.Fatalf("L9 calls %d", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM llm_calls WHERE point = 'L4'`); n != 0 {
		t.Fatalf("L4 calls %d", n)
	}
}

// A journey that keeps failing at the same input is tried JourneyRetry()
// times, then left out until its input changes; [설명 만들기] still sends it.
func TestAutoNarrateRetryLimit(t *testing.T) {
	db := flowtest.Open(t)
	var bad atomic.Bool
	bad.Store(true)
	f := newFake(t, func(_ int, _, user string) string {
		if strings.Contains(user, "함수 onLoad") && bad.Load() {
			return badJourney
		}
		return journeyFake
	})
	c := client(t, db, f, func(s *egress.Settings) { s.JourneyRetryLimit = 2 })
	autoRun(t, db, c) // onPay done, onLoad fails once
	if r := autoRun(t, db, c); r.Failed != 1 || r.Blocked != 0 {
		t.Fatalf("second try %+v", r)
	}
	if n := count(t, db, `SELECT fail_count FROM narrate_outputs WHERE point = 'L9' AND target_id = ?`, loadID); n != 2 {
		t.Fatalf("fail_count %d", n)
	}
	calls := f.count()
	if r := autoRun(t, db, c); r.Tried != 0 || r.Blocked != 1 || r.Pending != 0 || f.count() != calls {
		t.Fatalf("blocked run %+v, %d calls", r, f.count()-calls)
	}

	// [설명 만들기] still sends it; a third failure counts on.
	if _, err := NarrateJourney(ctx, db, c, loadID); err == nil {
		t.Fatal("manual narration of the bad journey should fail")
	}
	if f.count() == calls {
		t.Fatal("manual narration sent nothing")
	}
	if n := count(t, db, `SELECT fail_count FROM narrate_outputs WHERE point = 'L9' AND target_id = ?`, loadID); n != 3 {
		t.Fatalf("fail_count after manual %d", n)
	}

	// The input changes (here the model, part of the input hash): tried
	// again, and a success resets the count.
	s, err := egress.Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	s.Points[llm.L9] = egress.PointSetting{Enabled: true, Model: "claude-opus-5-5"}
	if err := egress.Save(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	bad.Store(false)
	if r := autoRun(t, db, c); r.Blocked != 0 || r.Done != 2 {
		t.Fatalf("changed input %+v", r)
	}
	if n := count(t, db, `SELECT fail_count FROM narrate_outputs WHERE point = 'L9' AND target_id = ?`, loadID); n != 0 {
		t.Fatalf("fail_count after success %d", n)
	}
}

// LimitAll narrates every pending journey whatever the per-collection cap.
func TestAutoNarrateJourneysAll(t *testing.T) {
	db := flowtest.Open(t)
	f := newFake(t, func(_ int, _, _ string) string { return journeyFake })
	c := client(t, db, f, func(s *egress.Settings) { s.JourneyAutoLimit = 1 })
	r, err := AutoNarrateJourneys(ctx, db, c, LimitAll)
	if err != nil {
		t.Fatal(err)
	}
	if r.Pending != 2 || r.Limit != 2 || r.Done != 2 || f.count() != 2 {
		t.Fatalf("all = %+v, %d calls", r, f.count())
	}
}

// A screen-logic journey (no API) is not narrated automatically, not even
// by a run over every pending journey; one narrated by hand is kept up to date.
func TestAutoNarrateSkipsScreenLogic(t *testing.T) {
	db := flowtest.Open(t)
	exec(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (20, ?, 'src/components/PayForm.vue', 'ts', 20, 'payform')`, "SN_"+flowtest.Web)
	exec(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES ('payform', '')`)
	exec(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (201, 20, 'function', 'onCheck', 'src/components/PayForm.vue#onCheck', 3, 12, 1, 'x')`)
	exec(t, db, `INSERT INTO ui_actions (file_id, line, event, handler, symbol, bound, label) VALUES (20, 5, 'click', 'onCheck', 201, 'name', '검사')`)
	exec(t, db, `INSERT INTO edges (snapshot_group, from_file, to_file, kind, certainty, site_line, detail_json) VALUES ('g', 1, 20, 'import', 'static', 1, '{"form":"template"}')`)
	starts, err := flow.Journeys(ctx, db, flow.JourneyFilter{})
	if err != nil {
		t.Fatal(err)
	}
	local := ""
	for _, j := range starts {
		if j.Host != "" {
			local = j.ID
		}
	}
	if local == "" {
		t.Fatalf("fixture: no screen-logic journey in %+v", starts)
	}
	f := newFake(t, func(int, string, string) string { return journeyFake })
	c := client(t, db, f, nil)
	r, err := AutoNarrateJourneys(ctx, db, c, LimitAll)
	if err != nil || r.Pending != len(starts)-1 || r.Done != len(starts)-1 {
		t.Fatalf("every pending journey but the screen logic: %+v %v", r, err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM narrate_outputs WHERE point = 'L9' AND target_id = ?`, local); n != 0 {
		t.Fatalf("the screen logic was narrated")
	}

	exec(t, db, `INSERT INTO narrate_outputs (point, target_id, input_hash, model, state, card_id, claim_ids_json, question_ids_json, result_json, call_ids_json, kept, dropped, unknowns, error, updated_at, fail_count)
		SELECT point, ?, 'old', model, state, card_id, claim_ids_json, question_ids_json, result_json, call_ids_json, kept, dropped, unknowns, error, updated_at, fail_count FROM narrate_outputs WHERE point = 'L9' AND target_id = ?`, local, payID)
	if r = autoRun(t, db, c); r.Pending != 1 || r.Tried != 1 {
		t.Fatalf("a narrated screen logic whose input changed: %+v", r)
	}
}
