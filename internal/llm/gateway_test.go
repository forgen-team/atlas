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
		{503, `{"error":{"code":"claude_not_logged_in","message":"login"}}`, true, 2}, // 5xx is retried once, then mapped
		{429, `{"error":{"code":"claude_rate_limited","message":"slow"}}`, false, 2},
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
		if err == nil || errors.Is(err, ErrUnavailable) != tc.unavailable || n.Load() != tc.attempts {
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
