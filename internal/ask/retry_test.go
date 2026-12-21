package ask

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
)

// A busy model (429 queue_full through the retries) fails the turn with a
// screen line, not the raw error; asking it again with Retry replaces the
// failed turn in its thread.
func TestBusyTurnAskedAgain(t *testing.T) {
	d := openDB(t)
	e, f := engine(t, d, func(user string) string {
		return output(claim("`createAuthToken` 은 `ttl` 을 30 으로 둔다.", asktest.Ref(user, "token.ts")))
	}, true)
	f.Busy.Store(1000)
	failed, err := e.Ask(ctx, Input{Question: tokenQ, Prediction: "60"}, func(Event) {})
	if !errors.Is(err, llm.ErrBusy) || failed.Answer == nil || failed.Answer.Mode != ModeError {
		t.Fatalf("busy: %v %+v", err, failed.Answer)
	}
	if want := i18n.T("srv.llm.fail.busy"); failed.Answer.Reason != want || strings.Contains(failed.Answer.Reason, "HTTP") {
		t.Fatalf("reason = %q want %q", failed.Answer.Reason, want)
	}
	f.Busy.Store(0)
	turn, err := e.Ask(ctx, Input{ThreadID: failed.ThreadID, Question: tokenQ, Prediction: "60", Retry: failed.ID}, func(Event) {})
	if err != nil || turn.Answer.Mode != ModeLLM {
		t.Fatalf("retry: %v %+v", err, turn.Answer)
	}
	th, err := GetThread(ctx, d, ws, failed.ThreadID)
	if err != nil || len(th.Turns) != 1 || th.Turns[0].ID != turn.ID {
		t.Fatalf("thread after retry: %v %+v", err, th.Turns)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM learning_events WHERE ref_id = ?`, failed.ID); n != 0 {
		t.Errorf("the failed turn's prediction record stays: %d", n)
	}
	// Only a failed turn is replaced: asking again "over" an answered one adds a turn.
	if _, err := e.Ask(ctx, Input{ThreadID: failed.ThreadID, Question: tokenQ, Retry: turn.ID}, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if th, _ = GetThread(ctx, d, ws, failed.ThreadID); len(th.Turns) != 2 {
		t.Errorf("an answered turn was replaced: %d turns", len(th.Turns))
	}
}

// Two windows press [다시 시도] on the same failed turn at once: one asks
// again, the other is ErrRetrying before anything is sent — the thread
// still has one turn in the failed one's place. A claim that stopped
// without storing (cancelled request) is given back; a lapsed one (the
// server went down) can be taken over.
func TestRetryOnce(t *testing.T) {
	d := openDB(t)
	e, f := engine(t, d, func(user string) string {
		return output(claim("`createAuthToken` 은 `ttl` 을 30 으로 둔다.", asktest.Ref(user, "token.ts")))
	}, true)
	f.Busy.Store(1000)
	failed, _ := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if failed.Answer == nil || failed.Answer.Mode != ModeError {
		t.Fatalf("not failed: %+v", failed.Answer)
	}
	f.Busy.Store(0)

	// One holds the turn (as a running retry does); the second is refused.
	claim, err := claimFailedTurn(ctx, d, failed.ThreadID, failed.ID)
	if err != nil || claim == "" {
		t.Fatalf("claim = %q %v", claim, err)
	}
	var events int
	_, err = e.Ask(ctx, Input{ThreadID: failed.ThreadID, Question: tokenQ, Retry: failed.ID}, func(Event) { events++ })
	if !errors.Is(err, ErrRetrying) || events != 0 {
		t.Fatalf("second retry: %v (%d events)", err, events)
	}
	if want := i18n.T("srv.ask.retrying"); err.Error() != want {
		t.Errorf("message = %q want %q", err.Error(), want)
	}
	if err := releaseFailedTurn(ctx, d, failed.ID, claim); err != nil {
		t.Fatal(err)
	}

	// At once, for real: exactly one new turn.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.Ask(ctx, Input{ThreadID: failed.ThreadID, Question: tokenQ, Retry: failed.ID}, func(Event) {})
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrRetrying):
			t.Errorf("retry: %v", err)
		}
	}
	th, err := GetThread(ctx, d, ws, failed.ThreadID)
	if err != nil || ok != 1 || len(th.Turns) != 1 || th.Turns[0].Answer.Mode != ModeLLM {
		t.Fatalf("after two retries at once: ok=%d %v %d turns", ok, err, len(th.Turns))
	}

	// A cancelled retry gives its claim back; a lapsed claim is taken over.
	f.Busy.Store(1000)
	again, _ := e.Ask(ctx, Input{ThreadID: failed.ThreadID, Question: tokenQ}, func(Event) {})
	f.Busy.Store(0)
	cancelled, cancel := context.WithCancel(ctx)
	held := 0
	_, err = e.Ask(cancelled, Input{ThreadID: failed.ThreadID, Question: tokenQ, Retry: again.ID}, func(Event) {
		// the window closes once the retry started (it holds the turn)
		held = count(t, d, `SELECT COUNT(*) FROM ask_turns WHERE id = ? AND json_extract(answer_json, '$.retrying') IS NOT NULL`, again.ID)
		cancel()
	})
	if err == nil || held != 1 {
		t.Fatalf("cancelled retry: %v (held %d)", err, held)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM ask_turns WHERE id = ? AND json_extract(answer_json, '$.retrying') IS NOT NULL`, again.ID); n != 0 {
		t.Fatalf("the cancelled retry kept its claim")
	}
	if _, err := d.ExecContext(ctx, `UPDATE ask_turns SET answer_json = json_set(answer_json, '$.retrying', ?) WHERE id = ?`, id.Time(time.Now().Add(-2*retryHold)), again.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Ask(ctx, Input{ThreadID: failed.ThreadID, Question: tokenQ, Retry: again.ID}, func(Event) {}); err != nil {
		t.Fatalf("a lapsed claim blocks: %v", err)
	}
	if th, _ = GetThread(ctx, d, ws, failed.ThreadID); len(th.Turns) != 2 {
		t.Errorf("after the lapsed retry: %d turns", len(th.Turns))
	}
}

// Asking a failed turn in the middle of a conversation again puts the new
// answer in its place (it takes the failed turn's created_at), not at the end.
func TestRetryKeepsPlace(t *testing.T) {
	d := openDB(t)
	e, f := engine(t, d, func(user string) string {
		return output(claim("`createAuthToken` 은 `ttl` 을 30 으로 둔다.", asktest.Ref(user, "token.ts")))
	}, true)
	first, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	f.Busy.Store(1000)
	failed, _ := e.Ask(ctx, Input{ThreadID: first.ThreadID, Question: tokenQ + " 두 번째"}, func(Event) {})
	if failed.Answer == nil || failed.Answer.Mode != ModeError {
		t.Fatalf("not failed: %+v", failed.Answer)
	}
	f.Busy.Store(0)
	last, err := e.Ask(ctx, Input{ThreadID: first.ThreadID, Question: tokenQ + " 세 번째"}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	again, err := e.Ask(ctx, Input{ThreadID: first.ThreadID, Question: failed.Question, Retry: failed.ID}, func(Event) {})
	if err != nil || again.Answer.Mode != ModeLLM {
		t.Fatalf("retry: %v %+v", err, again.Answer)
	}
	th, err := GetThread(ctx, d, ws, first.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range th.Turns {
		got = append(got, x.ID)
	}
	if want := []string{first.ID, again.ID, last.ID}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order after retry = %v, want %v", got, want)
	}
	if th.Turns[1].CreatedAt != failed.CreatedAt {
		t.Errorf("created_at %q, want the failed turn's %q", th.Turns[1].CreatedAt, failed.CreatedAt)
	}
}
