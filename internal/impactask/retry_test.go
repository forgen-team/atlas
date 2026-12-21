package impactask

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/llm"
)

// TestRetryAfterBusy: the model's gateway answered 429 queue_full through
// all the retries, so the answer says so in the screen language (no raw
// error) and the turn can be asked again in place; once the queue has room
// the same turn gets its answer, on the same analysis.
func TestRetryAfterBusy(t *testing.T) {
	e := newEnv(t)
	s := e.service(t, false, nil)
	e.fake.Busy.Store(1000)
	turn, err := s.Ask(ctx, e.ws, Input{Question: "인증 토큰 만료 시간을 바꾸면 어디가 깨질까?"})
	if err != nil {
		t.Fatal(err)
	}
	th := done(t, s, e.ws, turn.ThreadID)
	got := last(th)
	a := got.Answer
	if got.State != StateDone || a == nil || a.Status != impact.SummaryFailed || got.RunID == "" {
		t.Fatalf("busy turn = %+v answer %+v", got, a)
	}
	if want := "AI 요청이 몰려 답을 쓰지 못했어요. 잠시 뒤 다시 시도해 주세요."; a.Message != want {
		t.Fatalf("message = %q want %q", a.Message, want)
	}
	for _, raw := range []string{"HTTP", "429", "queue_full", "anthropic"} {
		if strings.Contains(a.Message, raw) {
			t.Errorf("raw error %q on the screen: %q", raw, a.Message)
		}
	}
	if !Retryable(got) {
		t.Fatal("a busy answer is not retryable")
	}
	hits := e.fake.Hits.Load()

	e.fake.Busy.Store(0)
	again, err := s.Retry(ctx, e.ws, got.ID)
	if err != nil || again.ID != got.ID || again.State != StateAnswering || again.RunID != got.RunID {
		t.Fatalf("retry = %+v %v", again, err)
	}
	th = done(t, s, e.ws, turn.ThreadID)
	got = last(th)
	if len(th.Turns) != 1 || got.State != StateDone || got.Answer == nil || got.Answer.Status != impact.SummaryOK || got.Error != "" {
		t.Fatalf("after retry = %d turns, %+v answer %+v", len(th.Turns), got, got.Answer)
	}
	if e.fake.Hits.Load() <= hits {
		t.Error("the retry did not call the model again")
	}

	// An answered turn is not asked again; an unknown one is not found.
	if _, err := s.Retry(ctx, e.ws, got.ID); !errors.Is(err, ErrTurnBusy) {
		t.Errorf("retry of an answered turn: %v", err)
	}
	if _, err := s.Retry(ctx, e.ws, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("retry of an unknown turn: %v", err)
	}
}

// TestRetryFailedTurn: a turn that failed before its answer (here after its
// analysis) starts again from where it can — its analysis is kept.
func TestRetryFailedTurn(t *testing.T) {
	e := newEnv(t)
	s := e.service(t, false, nil)
	turn, err := s.Ask(ctx, e.ws, Input{Question: "인증 토큰 만료 시간을 바꾸면 어디가 깨질까?"})
	if err != nil {
		t.Fatal(err)
	}
	first := last(done(t, s, e.ws, turn.ThreadID))
	app, err := e.m.AppDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := fail(ctx, app, first.ID, llm.FailMessage(llm.ErrBusy)); err != nil {
		t.Fatal(err)
	}
	again, err := s.Retry(ctx, e.ws, first.ID)
	if err != nil || again.State != StateAnswering || again.RunID != first.RunID {
		t.Fatalf("retry = %+v %v", again, err)
	}
	if got := last(done(t, s, e.ws, turn.ThreadID)); got.State != StateDone || got.Error != "" || got.Answer == nil || got.Answer.Status != impact.SummaryOK {
		t.Fatalf("after retry = %+v", got)
	}
}

// TestRetryCutTurnOnce: a cut turn (the server stopped while it answered)
// restarts in the same state it was in, so two retries at once must still
// start it once — the claim matches the start time it was read with. Its
// place in the thread (created_at) stays.
func TestRetryCutTurnOnce(t *testing.T) {
	e := newEnv(t)
	s := e.service(t, false, nil)
	turn, err := s.Ask(ctx, e.ws, Input{Question: "인증 토큰 만료 시간을 바꾸면 어디가 깨질까?"})
	if err != nil {
		t.Fatal(err)
	}
	first := last(done(t, s, e.ws, turn.ThreadID))
	app, err := e.m.AppDB()
	if err != nil {
		t.Fatal(err)
	}
	old := id.Time(time.Now().Add(-2 * stale))
	if _, err := app.ExecContext(ctx, `UPDATE impact_turns SET state = ?, answer_json = NULL, finished_at = NULL, created_at = ? WHERE id = ?`, StateAnswering, old, first.ID); err != nil {
		t.Fatal(err)
	}
	cut, err := turnOf(ctx, app, e.ws.ID, first.ID)
	if err != nil || !Retryable(cut) {
		t.Fatalf("cut turn = %+v %v", cut, err)
	}

	// The same stale read claimed twice: only the first wins.
	next := cut
	next.StartedAt = id.Now()
	if ok, err := restart(ctx, app, next, StateAnswering, old); !ok || err != nil {
		t.Fatalf("first claim = %v %v", ok, err)
	}
	if ok, err := restart(ctx, app, next, StateAnswering, old); ok || err != nil {
		t.Fatalf("second claim with the same read = %v %v", ok, err)
	}

	// Through Retry, at once: one starts it, the other is told no.
	if _, err := app.ExecContext(ctx, `UPDATE impact_turns SET started_at = NULL WHERE id = ?`, first.ID); err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Retry(ctx, e.ws, first.ID); err == nil {
				wins.Add(1)
			} else if !errors.Is(err, ErrTurnBusy) {
				t.Errorf("retry: %v", err)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d retries started the cut turn, want 1", wins.Load())
	}
	if got := last(done(t, s, e.ws, turn.ThreadID)); got.State != StateDone || got.Answer == nil || got.Answer.Status != impact.SummaryOK || got.CreatedAt != old {
		t.Fatalf("after retry = %+v (created %s, want %s)", got, got.CreatedAt, old)
	}
}

// TestRetryKeepsPlace: retrying a turn in the middle of a thread answers it
// where it was — the turns after it stay after it — and the follow-ups do
// not build on its failed answer.
func TestRetryKeepsPlace(t *testing.T) {
	e := newEnv(t)
	s := e.service(t, false, nil)
	first, err := s.Ask(ctx, e.ws, Input{Question: "인증 토큰 만료 시간을 바꾸면 어디가 깨질까?"})
	if err != nil {
		t.Fatal(err)
	}
	done(t, s, e.ws, first.ThreadID)
	e.fake.Busy.Store(1000)
	middle, err := s.Ask(ctx, e.ws, Input{ThreadID: first.ThreadID, Question: "로그인 화면은 어떻게 돼?"})
	if err != nil {
		t.Fatal(err)
	}
	done(t, s, e.ws, first.ThreadID)
	e.fake.Busy.Store(0)
	third, err := s.Ask(ctx, e.ws, Input{ThreadID: first.ThreadID, Question: "토큰 갱신은?"})
	if err != nil {
		t.Fatal(err)
	}
	th := done(t, s, e.ws, first.ThreadID)
	if len(th.Turns) != 3 || th.Turns[1].ID != middle.ID || !Retryable(th.Turns[1]) {
		t.Fatalf("before retry: %+v", th.Turns)
	}
	app, err := e.m.AppDB()
	if err != nil {
		t.Fatal(err)
	}
	h, err := history(ctx, app, th.Turns[2])
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range h {
		if x.Question == "로그인 화면은 어떻게 돼?" {
			t.Errorf("history builds on the failed turn: %+v", h)
		}
	}
	created := th.Turns[1].CreatedAt
	if _, err := s.Retry(ctx, e.ws, middle.ID); err != nil {
		t.Fatal(err)
	}
	th = done(t, s, e.ws, first.ThreadID)
	ids := []string{th.Turns[0].ID, th.Turns[1].ID, th.Turns[2].ID}
	if want := []string{first.ID, middle.ID, third.ID}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("order after retry %v, want %v", ids, want)
	}
	got := th.Turns[1]
	if got.CreatedAt != created || got.StartedAt == created || got.Answer == nil || got.Answer.Status != impact.SummaryOK {
		t.Fatalf("retried turn = %+v (created %s → %s)", got, created, got.CreatedAt)
	}
}
