//go:build witems

package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestGatewayRequestAndResponse(t *testing.T) {
	var hdr http.Header
	var body map[string]any
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr, path = r.Header.Clone(), r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		_, _ = w.Write([]byte(`{"text":"{\"a\":1}","model":"claude-opus-5-5","usage":{"inputTokens":10,"outputTokens":5,"cacheReadInputTokens":3,"cacheCreationInputTokens":2},"durationMs":12}`))
	}))
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderGateway, GatewayURL: srv.URL + "/", GatewayToken: "tok", GatewayApp: "atlas"})

	res, err := r.Complete(context.Background(), Request{Point: L6, System: "S", User: "Q", JSON: true})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/v1/complete" || hdr.Get("X-Internal-Token") != "tok" || hdr.Get("X-Priority") != "interactive" || hdr.Get("X-Witems-App") != "atlas" {
		t.Fatalf("path/headers: %s %v", path, hdr)
	}
	if body["prompt"] != "Q" || body["model"] != "opus" || body["maxTurns"].(float64) != 1 || body["timeoutSec"].(float64) != 180 {
		t.Fatalf("body: %v", body)
	}
	if s, _ := body["system"].(string); s != "S\n\n"+jsonInstruction {
		t.Fatalf("system: %q", s)
	}
	c := res.Call
	if !c.OK || c.Provider != ProviderGateway || c.Model != "claude-opus-5-5" || c.InputTokens != 12 || c.OutputTokens != 5 || c.CacheReadTokens != 3 || c.CostUSD <= 0 {
		t.Fatalf("call: %+v", c)
	}
	if v, err := DecodeJSON[struct{ A int }](res.Text); err != nil || v.A != 1 {
		t.Fatalf("decode: %v %v", v, err)
	}
}

func TestGatewayBackgroundPriorityForBulkPoints(t *testing.T) {
	var prio string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prio = r.Header.Get("X-Priority")
		_, _ = w.Write([]byte(`{"text":"x"}`))
	}))
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderGateway, GatewayURL: srv.URL})
	if _, err := r.Complete(context.Background(), Request{Point: L2, User: "x"}); err != nil || prio != "background" {
		t.Fatalf("err=%v prio=%q", err, prio)
	}
}

func TestGatewayErrorMapping(t *testing.T) {
	cases := []struct {
		status      int
		body        string
		unavailable bool
		attempts    int32
	}{
		{401, `{"error":{"code":"unauthorized","message":"bad token"}}`, true, 1},
		{503, `{"error":{"code":"claude_not_logged_in","message":"login"}}`, true, 2},                    // 5xx is retried once, then mapped
		{429, `{"error":{"code":"queue_full","message":"gateway interactive queue is full"}}`, false, 4}, // 429 backs off until RetryMaxWait
		{502, `{"error":{"code":"claude_error","message":"boom"}}`, false, 2},
		{400, `not json`, false, 1},
	}
	for _, tc := range cases {
		var n atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n.Add(1)
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		r := newTestRouter(t, Config{Provider: ProviderGateway, GatewayURL: srv.URL})
		_, err := r.Complete(context.Background(), Request{Point: L6, User: "x"})
		srv.Close()
		if err == nil || errors.Is(err, ErrUnavailable) != tc.unavailable || errors.Is(err, ErrBusy) != (tc.status == 429) || n.Load() != tc.attempts {
			t.Errorf("status %d: err=%v attempts=%d", tc.status, err, n.Load())
		}
	}
}

func TestGatewayUnreachableAndUnconfigured(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderGateway, GatewayURL: url})
	if _, err := r.Complete(context.Background(), Request{Point: L6, User: "x"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unreachable: %v", err)
	}
	r = newTestRouter(t, Config{Provider: ProviderGateway})
	if _, err := r.Complete(context.Background(), Request{Point: L6, User: "x"}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unconfigured: %v", err)
	}
}

func TestGatewayAppHeaderOmittedWhenUnset(t *testing.T) {
	var present bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, present = r.Header["X-Witems-App"]
		_, _ = w.Write([]byte(`{"text":"ok","model":"claude-haiku"}`))
	}))
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderGateway, GatewayURL: srv.URL, GatewayToken: "tok"})
	if _, err := r.Complete(context.Background(), Request{Point: L6, User: "Q"}); err != nil {
		t.Fatal(err)
	}
	if present {
		t.Fatal("X-Witems-App sent without WITEMS_APP_NAME")
	}
}

// The production failure: the gateway answered 429 queue_full. The call now
// waits and tries again until the queue has room.
func TestGatewayQueueFullRecovers(t *testing.T) {
	srv, calls := busyThen(3, "", `{"text":"ok","model":"claude-opus-5-5","usage":{"inputTokens":1,"outputTokens":1},"durationMs":1}`)
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderGateway, GatewayURL: srv.URL, RetryMaxWait: time.Second})
	res, err := r.Complete(context.Background(), Request{Point: L6, User: "x"})
	if err != nil || res.Text != "ok" || calls.Load() != 4 {
		t.Fatalf("err=%v text=%q calls=%d", err, res.Text, calls.Load())
	}
}

// TestGatewayWeeklyLimit: the gateway's account hit its weekly limit (a 502
// claude_error). It is sent once — asking again does not help until the
// reset — and the error tells when the limit resets.
func TestGatewayWeeklyLimit(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":{"code":"claude_error","message":"claude_error: You've hit your weekly limit · resets 12pm (UTC)"}}`))
	}))
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderGateway, GatewayURL: srv.URL, RetryMaxWait: time.Second})
	_, err := r.Complete(context.Background(), Request{Point: L6, User: "x"})
	var le *LimitError
	if !errors.Is(err, ErrLimit) || !errors.As(err, &le) || le.Resets.IsZero() || calls.Load() != 1 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
	if le.Resets.UTC().Hour() != 12 || !le.Resets.After(time.Now()) {
		t.Fatalf("resets %v, want the next 12:00 UTC", le.Resets)
	}
}

// A full gateway queue while other questions run (each holds a slot for a
// minute or two): an interactive call keeps asking for a slot for the queue
// wait, not only the 60s of RetryMaxWait, and asks at least every 8s so it
// takes a slot soon after one frees. The production failure (2026-12-14): six
// questions at once, one answer gave up after 31s of 429 queue_full.
func TestGatewayInteractiveWaitsForQueueSlot(t *testing.T) {
	sleeps := recordSleeps(t)
	srv, calls := busyThen(14, "", `{"text":"ok","model":"claude-opus-5-5","usage":{"inputTokens":1,"outputTokens":1},"durationMs":1}`)
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderGateway, GatewayURL: srv.URL, RetryDelay: time.Second, RetryMaxWait: time.Minute, GatewayQueueWait: gatewayInteractiveWait})
	res, err := r.Complete(context.Background(), Request{Point: L6, User: "x"})
	if err != nil || res.Text != "ok" || calls.Load() != 15 {
		t.Fatalf("err=%v text=%q calls=%d waits=%v", err, res.Text, calls.Load(), *sleeps)
	}
	var total time.Duration
	for _, w := range *sleeps {
		if w > maxBusyStep {
			t.Fatalf("a wait of %v passes %v: %v", w, maxBusyStep, *sleeps)
		}
		total += w
	}
	if total <= time.Minute {
		t.Fatalf("waited %v in all, want more than RetryMaxWait", total)
	}
}

// A queue that stays full ends: the interactive call stops at the queue wait
// with the busy error (the screen offers [다시 시도]).
func TestGatewayInteractiveQueueWaitEnds(t *testing.T) {
	sleeps := recordSleeps(t)
	srv, _ := busyThen(100000, "", "")
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderGateway, GatewayURL: srv.URL, RetryDelay: time.Second, RetryMaxWait: time.Minute, GatewayQueueWait: gatewayInteractiveWait})
	_, err := r.Complete(context.Background(), Request{Point: L6, User: "x"})
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("err=%v", err)
	}
	var total time.Duration
	for _, w := range *sleeps {
		total += w
	}
	if total > gatewayInteractiveWait || total < gatewayInteractiveWait-maxBusyStep {
		t.Fatalf("waited %v, want about %v", total, gatewayInteractiveWait)
	}
}

// The gateway's other "no slot" answer: a call that waited its whole queue
// time (45s) gets 504 "timed out waiting in interactive queue". It is waited
// out like a full queue, not tried once more and given up as a 5xx; a 504 for
// a model call that ran past its timeout is still tried only once.
func TestGatewayQueueTimeoutIsBusy(t *testing.T) {
	sleeps := recordSleeps(t)
	const queued = `{"error":{"code":"claude_timeout","message":"timed out waiting in interactive queue"}}`
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) <= 4 {
			w.WriteHeader(http.StatusGatewayTimeout)
			_, _ = w.Write([]byte(queued))
			return
		}
		_, _ = w.Write([]byte(`{"text":"ok","model":"claude-opus-5-5","usage":{"inputTokens":1,"outputTokens":1},"durationMs":1}`))
	}))
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderGateway, GatewayURL: srv.URL, RetryDelay: time.Second, RetryMaxWait: time.Minute, GatewayQueueWait: gatewayInteractiveWait})
	res, err := r.Complete(context.Background(), Request{Point: L6, User: "x"})
	if err != nil || res.Text != "ok" || calls.Load() != 5 || len(*sleeps) != 4 {
		t.Fatalf("err=%v text=%q calls=%d waits=%v", err, res.Text, calls.Load(), *sleeps)
	}

	calls.Store(0)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusGatewayTimeout)
		_, _ = w.Write([]byte(`{"error":{"code":"claude_timeout","message":"claude call exceeded timeout; process group killed"}}`))
	}))
	defer slow.Close()
	r = newTestRouter(t, Config{Provider: ProviderGateway, GatewayURL: slow.URL, RetryDelay: time.Second, RetryMaxWait: time.Minute, GatewayQueueWait: gatewayInteractiveWait})
	_, err = r.Complete(context.Background(), Request{Point: L6, User: "x"})
	if err == nil || errors.Is(err, ErrBusy) || calls.Load() != 2 {
		t.Fatalf("model timeout: err=%v calls=%d", err, calls.Load())
	}

	calls.Store(0)
	stuck := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusGatewayTimeout)
		_, _ = w.Write([]byte(queued))
	}))
	defer stuck.Close()
	r = newTestRouter(t, Config{Provider: ProviderGateway, GatewayURL: stuck.URL, RetryDelay: time.Second, RetryMaxWait: time.Minute, GatewayQueueWait: gatewayInteractiveWait})
	if _, err = r.Complete(context.Background(), Request{Point: L6, User: "x"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("queue that stays full: err=%v (want busy, the screen offers [다시 시도])", err)
	}
}
