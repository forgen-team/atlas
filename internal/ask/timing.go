package ask

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

// stepTimer notes how long each step of one answer took (pack, answer call,
// verify, each resolving round's reading and call), logged as one line when
// the answer is done: where the minutes of a question go.
type stepTimer struct {
	mu    sync.Mutex
	start time.Time
	last  time.Time
	parts []string
}

type timerKey struct{}

func withTimer(ctx context.Context, t *stepTimer) context.Context {
	return context.WithValue(ctx, timerKey{}, t)
}

func timerFrom(ctx context.Context) *stepTimer {
	t, _ := ctx.Value(timerKey{}).(*stepTimer)
	return t
}

func newStepTimer() *stepTimer {
	now := time.Now()
	return &stepTimer{start: now, last: now}
}

// mark records the time since the previous mark as step name.
func (t *stepTimer) mark(name string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	t.parts = append(t.parts, fmt.Sprintf("%s=%.1fs", name, now.Sub(t.last).Seconds()))
	t.last = now
}

// askSince is how long the question has run (tests move it).
var askSince = time.Since

// overTime: the question has run resolveTimeCap, or a round taking next
// (resolveFirstRound when no round ran yet) would end past resolveTimeCeiling.
// A question without a timer has no time cap.
func (t *stepTimer) overTime(next time.Duration) bool {
	if t == nil {
		return false
	}
	if next <= 0 {
		next = resolveFirstRound
	}
	ran := t.ran()
	return ran >= resolveTimeCap || ran+next > resolveTimeCeiling
}

// ran is how long the question has run (0 without a timer).
func (t *stepTimer) ran() time.Duration {
	if t == nil {
		return 0
	}
	return askSince(t.start)
}

// note records a value (a count, a cost) without taking time.
func (t *stepTimer) note(name string, v any) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.parts = append(t.parts, fmt.Sprintf("%s=%v", name, v))
}

func (t *stepTimer) line() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return fmt.Sprintf("total=%.1fs %s", time.Since(t.start).Seconds(), strings.Join(t.parts, " "))
}

func (t *stepTimer) log(turnID string) {
	if t == nil {
		return
	}
	log.Printf("ask: timing turn=%s %s", turnID, t.line())
}
