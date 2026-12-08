package atlassian

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "tok-SECRET-abc123"

func newClient(t *testing.T, srv *httptest.Server) (*Client, *[]time.Duration) {
	t.Helper()
	c, err := New(srv.URL, "me@example.com", testToken)
	if err != nil {
		t.Fatal(err)
	}
	var slept []time.Duration
	c.Sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	return c, &slept
}

func TestBasicAuthAndRetryAfter(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "me@example.com" || p != testToken {
			t.Errorf("basic auth = %q %q %v", u, p, ok)
		}
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "7")
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"accountId":"a1"}`))
	}))
	defer srv.Close()
	c, slept := newClient(t, srv)
	me, err := c.Myself(context.Background())
	if err != nil || me.AccountID != "a1" {
		t.Fatalf("me = %+v, %v", me, err)
	}
	if len(*slept) != 1 || (*slept)[0] != 7*time.Second {
		t.Fatalf("slept = %v, want [7s]", *slept)
	}
}

func TestExponentialBackoffThenGiveUp(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	c, slept := newClient(t, srv)
	err := c.GetJSON(context.Background(), "/x", nil, &struct{}{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 503 {
		t.Fatalf("err = %v", err)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second}
	if len(*slept) != len(want) {
		t.Fatalf("slept = %v", *slept)
	}
	for i := range want {
		if (*slept)[i] != want[i] {
			t.Errorf("slept[%d] = %v, want %v", i, (*slept)[i], want[i])
		}
	}
}

func TestOtherErrorsAreNotRetriedAndHideToken(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	defer srv.Close()
	c, _ := newClient(t, srv)
	err := c.GetJSON(context.Background(), "/rest/api/3/myself", nil, &struct{}{})
	if calls.Load() != 1 {
		t.Fatalf("calls = %d", calls.Load())
	}
	if err == nil || strings.Contains(err.Error(), testToken) || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v", err)
	}
}

func TestTransportErrorHidesToken(t *testing.T) {
	c, err := New("http://127.0.0.1:1", "me@example.com", testToken)
	if err != nil {
		t.Fatal(err)
	}
	err = c.GetJSON(context.Background(), "/x", nil, &struct{}{})
	if err == nil || strings.Contains(err.Error(), testToken) {
		t.Fatalf("err = %v", err)
	}
}

func TestAtMostTwoInFlight(t *testing.T) {
	var cur, peak atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := cur.Add(1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(30 * time.Millisecond)
		cur.Add(-1)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c, _ := newClient(t, srv)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.GetJSON(context.Background(), "/x", nil, &struct{}{}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if peak.Load() != 2 {
		t.Fatalf("peak in flight = %d, want 2", peak.Load())
	}
}

func TestParseSite(t *testing.T) {
	for in, want := range map[string]string{
		"acme.atlassian.net":          "https://acme.atlassian.net",
		"https://acme.atlassian.net/": "https://acme.atlassian.net",
		"http://127.0.0.1:8080":       "http://127.0.0.1:8080",
	} {
		u, err := ParseSite(in)
		if err != nil || u.String() != want {
			t.Errorf("ParseSite(%q) = %v, %v; want %s", in, u, err, want)
		}
	}
	for _, bad := range []string{"", "http://acme.atlassian.net", "ftp://x"} {
		if _, err := ParseSite(bad); err == nil {
			t.Errorf("ParseSite(%q) should fail", bad)
		}
	}
}

func TestRetryDelayHTTPDate(t *testing.T) {
	now := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	got := retryDelay(now.Add(12*time.Second).Format(http.TimeFormat), 0, now)
	if got != 12*time.Second {
		t.Fatalf("got %v", got)
	}
	if got := retryDelay("", 10, now); got != time.Minute {
		t.Fatalf("cap = %v", got)
	}
}
