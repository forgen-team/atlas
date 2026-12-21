package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/i18n"
)

func TestParseReset(t *testing.T) {
	now := time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC) // 12:00 KST
	seoul, err := time.LoadLocation("Asia/Seoul")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	for _, c := range []struct {
		text string
		want time.Time
		ok   bool
	}{
		{"You've hit your weekly limit · resets 12pm (UTC)", time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), true},
		{"hit your limit · resets 2am (UTC)", time.Date(2026, 12, 15, 2, 0, 0, 0, time.UTC), true}, // already past today
		{"weekly limit · resets 3:30pm (Asia/Seoul)", time.Date(2026, 12, 14, 15, 30, 0, 0, seoul), true},
		{"weekly limit · resets Dec 16, 9am (UTC)", time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC), true},
		{"weekly limit · resets Jan 2, 9am (UTC)", time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC), true},
		{"weekly limit reached", time.Time{}, false},
		{"weekly limit · resets 12pm (Nowhere/City)", time.Time{}, false},
		{"weekly limit · resets Dec 14, 2am (UTC)", time.Time{}, false},                                    // dated, earlier today: gone, no time
		{"weekly limit · resets Dec 13, 11pm (UTC)", time.Time{}, false},                                   // dated, yesterday: gone, not next year
		{"weekly limit · resets Feb 30, 9am (UTC)", time.Time{}, false},                                    // no such day: not Mar 2
		{"weekly limit · resets Nov 31, 9am (UTC)", time.Time{}, false},                                    // no such day
		{"weekly limit · resets Feb 29, 9am (UTC)", time.Time{}, false},                                    // 2027 has no Feb 29
		{"weekly limit · resets Dec 14, 11pm (UTC)", time.Date(2026, 12, 14, 23, 0, 0, 0, time.UTC), true}, // dated, later today
	} {
		got, ok := parseReset(c.text, now)
		if ok != c.ok || !got.Equal(c.want) {
			t.Errorf("parseReset(%q) = %v %v, want %v %v", c.text, got, ok, c.want, c.ok)
		}
	}
}

func TestLimitError(t *testing.T) {
	now := time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC)
	for _, text := range []string{"claude_error: You've hit your weekly limit · resets 12pm (UTC)", "Claude AI usage limit reached|1765900800", "5-hour limit reached",
		"invalid_request_error: You have reached your specified API usage limits. You will regain access on 2027-01-01 at 00:00 UTC."} {
		if err := limitError(text, now); !errors.Is(err, ErrLimit) {
			t.Errorf("limitError(%q) = %v", text, err)
		}
	}
	for _, text := range []string{"queue_full: gateway interactive queue is full", "rate limited by upstream", "claude_error: boom"} {
		if err := limitError(text, now); err != nil {
			t.Errorf("limitError(%q) = %v, want nil", text, err)
		}
	}
	if err := classifyCLI("You've hit your weekly limit · resets 12pm (UTC)"); !errors.Is(err, ErrLimit) {
		t.Errorf("classifyCLI = %v", err)
	}
	// The limit line after a long preamble (past the 300 runes kept for the
	// error) is still a limit; the error text stays short.
	long := strings.Repeat("progress line ", 40) + "\nYou've hit your weekly limit · resets 12pm (UTC)"
	if err := classifyCLI(long); !errors.Is(err, ErrLimit) || len([]rune(err.Error())) > 400 {
		t.Errorf("classifyCLI(long) = %v", err)
	}
}

func TestLimitFailMessage(t *testing.T) {
	prev := i18n.Current()
	t.Cleanup(func() { i18n.SetLang(prev) })
	i18n.SetLang(i18n.Korean)
	at := func(h, m int) error {
		return fmt.Errorf("%w (gateway: HTTP 502)", &LimitError{Resets: time.Date(2026, 12, 14, h, m, 0, 0, time.UTC), Text: "weekly limit"})
	}
	if got, want := FailMessage(at(12, 0)), "AI 사용 한도에 걸려 답을 쓰지 못했어요. 한국 시각 12월 14일 오후 9시부터 다시 쓸 수 있어요."; got != want {
		t.Errorf("Ko = %q\nwant %q", got, want)
	}
	if got, want := FailMessage(at(15, 30)), "AI 사용 한도에 걸려 답을 쓰지 못했어요. 한국 시각 12월 15일 오전 12시 30분부터 다시 쓸 수 있어요."; got != want {
		t.Errorf("Ko midnight = %q\nwant %q", got, want)
	}
	if got := FailMessage(&LimitError{Text: "weekly limit"}); got != i18n.T("srv.llm.fail.limit_open") {
		t.Errorf("no reset = %q", got)
	}
	if got := StoredFailLine("gateway: HTTP 502: claude_error: claude_error: You've hit your weekly limit · resets 12pm (UTC)", false); got != i18n.T("srv.llm.fail.limit_open") {
		t.Errorf("stored raw limit = %q", got)
	}
	i18n.SetLang(i18n.English)
	if got, want := FailMessage(at(12, 0)), "The AI account hit its usage limit, so the answer could not be written. It can be used again from Dec 14, 9:00 PM KST."; got != want {
		t.Errorf("En = %q\nwant %q", got, want)
	}
}

// A usage limit in a 5xx or 429 body is sent once: not the 5xx retry, not
// the 429 backoff.
func TestHTTPPostLimitNotRetried(t *testing.T) {
	recordSleeps(t)
	for _, status := range []int{http.StatusBadGateway, http.StatusTooManyRequests} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"code":"claude_error","message":"You've hit your weekly limit · resets 12pm (UTC)"}}`))
		}))
		got, _, err := httpPost(context.Background(), srv.Client(), srv.URL, nil, []byte("{}"), retryPolicy{Delay: time.Second, MaxWait: time.Minute})
		srv.Close()
		if err != nil || got != status || calls.Load() != 1 {
			t.Errorf("status %d: got=%d err=%v calls=%d", status, got, err, calls.Load())
		}
	}
}
