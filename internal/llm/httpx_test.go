package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

// recordSleeps swaps sleepFor for one that only records the waits.
func recordSleeps(t *testing.T) *[]time.Duration {
	t.Helper()
	var got []time.Duration
	old := sleepFor
	sleepFor = func(ctx context.Context, d time.Duration) error {
		got = append(got, d)
		return ctx.Err()
	}
	t.Cleanup(func() { sleepFor = old })
	return &got
}

// busyThen answers 429 queue_full the first n times, then ok.
func busyThen(n int32, retryAfter string, ok string) (*httptest.Server, *atomic.Int32) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) <= n {
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"queue_full","message":"gateway interactive queue is full"}}`))
			return
		}
		_, _ = w.Write([]byte(ok))
	}))
	return srv, &calls
}

func TestHTTPPost429BacksOffUntilSuccess(t *testing.T) {
	sleeps := recordSleeps(t)
	srv, calls := busyThen(4, "", okBody)
	defer srv.Close()
	status, _, err := httpPost(context.Background(), srv.Client(), srv.URL, nil, []byte("{}"), retryPolicy{Delay: time.Second, MaxWait: time.Minute})
	if err != nil || status != http.StatusOK || calls.Load() != 5 {
		t.Fatalf("status=%d err=%v calls=%d", status, err, calls.Load())
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}
	if !reflect.DeepEqual(*sleeps, want) {
		t.Fatalf("waits %v want %v", *sleeps, want)
	}
}

func TestHTTPPost429FollowsRetryAfter(t *testing.T) {
	sleeps := recordSleeps(t)
	srv, calls := busyThen(2, "3", okBody)
	defer srv.Close()
	status, _, err := httpPost(context.Background(), srv.Client(), srv.URL, nil, []byte("{}"), retryPolicy{Delay: time.Second, MaxWait: time.Minute})
	if err != nil || status != http.StatusOK || calls.Load() != 3 {
		t.Fatalf("status=%d err=%v calls=%d", status, err, calls.Load())
	}
	if want := []time.Duration{3 * time.Second, 3 * time.Second}; !reflect.DeepEqual(*sleeps, want) {
		t.Fatalf("waits %v want %v", *sleeps, want)
	}
}

// A Retry-After of 0 (or a date gone by) still waits the base delay, so a
// queue that stays full ends at MaxWait instead of being asked without end.
func TestHTTPPost429RetryAfterZeroStillEnds(t *testing.T) {
	sleeps := recordSleeps(t)
	srv, calls := busyThen(1000, "0", okBody)
	defer srv.Close()
	status, _, err := httpPost(context.Background(), srv.Client(), srv.URL, nil, []byte("{}"), retryPolicy{Delay: time.Second, MaxWait: 5 * time.Second})
	if err != nil || status != http.StatusTooManyRequests || calls.Load() != 6 {
		t.Fatalf("status=%d err=%v calls=%d", status, err, calls.Load())
	}
	if want := []time.Duration{time.Second, time.Second, time.Second, time.Second, time.Second}; !reflect.DeepEqual(*sleeps, want) {
		t.Fatalf("waits %v want %v", *sleeps, want)
	}
}

// Every try sends the whole request body again.
func TestHTTPPostResendsBody(t *testing.T) {
	recordSleeps(t)
	var calls atomic.Int32
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(okBody))
	}))
	defer srv.Close()
	if status, _, err := httpPost(context.Background(), srv.Client(), srv.URL, nil, []byte(`{"q":1}`), retryPolicy{Delay: time.Second, MaxWait: time.Minute}); err != nil || status != http.StatusOK {
		t.Fatalf("status=%d err=%v", status, err)
	}
	if want := []string{`{"q":1}`, `{"q":1}`, `{"q":1}`}; !reflect.DeepEqual(bodies, want) {
		t.Fatalf("bodies %q want %q", bodies, want)
	}
}

func TestHTTPPost429StopsAtMaxWait(t *testing.T) {
	sleeps := recordSleeps(t)
	srv, calls := busyThen(100, "", okBody)
	defer srv.Close()
	// 1+2+4+8 then 8s each (maxBusyStep): 55s after nine waits; the next 8s would pass 60s.
	status, _, err := httpPost(context.Background(), srv.Client(), srv.URL, nil, []byte("{}"), retryPolicy{Delay: time.Second, MaxWait: time.Minute})
	if err != nil || status != http.StatusTooManyRequests || calls.Load() != 10 || len(*sleeps) != 9 {
		t.Fatalf("status=%d err=%v calls=%d waits=%v", status, err, calls.Load(), *sleeps)
	}
}

func TestHTTPPost429StopsBeforeDeadline(t *testing.T) {
	sleeps := recordSleeps(t)
	srv, calls := busyThen(100, "", okBody)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// 1+2 fit in 5s; waiting 4s more would pass the deadline, so it stops.
	status, _, err := httpPost(ctx, srv.Client(), srv.URL, nil, []byte("{}"), retryPolicy{Delay: time.Second, MaxWait: time.Minute})
	if err != nil || status != http.StatusTooManyRequests || calls.Load() != 3 {
		t.Fatalf("status=%d err=%v calls=%d waits=%v", status, err, calls.Load(), *sleeps)
	}
	if want := []time.Duration{time.Second, 2 * time.Second}; !reflect.DeepEqual(*sleeps, want) {
		t.Fatalf("waits %v want %v", *sleeps, want)
	}
}

func TestHTTPPostCancelledWhileWaiting(t *testing.T) {
	srv, calls := busyThen(100, "", okBody)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	_, _, err := httpPost(ctx, srv.Client(), srv.URL, nil, []byte("{}"), retryPolicy{Delay: 10 * time.Second, MaxWait: time.Minute})
	if !errors.Is(err, context.Canceled) || calls.Load() != 1 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}

func TestHTTPPost5xxRetriedOnce(t *testing.T) {
	sleeps := recordSleeps(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	status, _, err := httpPost(context.Background(), srv.Client(), srv.URL, nil, []byte("{}"), retryPolicy{Delay: time.Second, MaxWait: time.Minute})
	if err != nil || status != http.StatusBadGateway || calls.Load() != 2 || len(*sleeps) != 1 {
		t.Fatalf("status=%d err=%v calls=%d waits=%v", status, err, calls.Load(), *sleeps)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"", 0, false}, {"2", 2 * time.Second, true}, {"soon", 0, false},
		{now.Add(5 * time.Second).Format(http.TimeFormat), 5 * time.Second, true},
		{now.Add(-time.Minute).Format(http.TimeFormat), 0, true},
	}
	for _, c := range cases {
		if got, ok := parseRetryAfter(c.in, now); got != c.want || ok != c.ok {
			t.Errorf("%q: %v %v", c.in, got, ok)
		}
	}
}
