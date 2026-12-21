package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const okBody = `{"model":"claude-haiku-5-5","content":[{"type":"text","text":"ok"},{"type":"text","text":"!"}],
"usage":{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":50,"cache_creation_input_tokens":10}}`

func newTestRouter(t *testing.T, cfg Config) *Router {
	t.Helper()
	if cfg.RetryDelay == 0 {
		cfg.RetryDelay = time.Millisecond
	}
	if cfg.RetryMaxWait == 0 {
		cfg.RetryMaxWait = 7 * time.Millisecond // 429: waits 1+2+4 ms, so 4 attempts
	}
	if cfg.GatewayQueueWait == 0 {
		cfg.GatewayQueueWait = cfg.RetryMaxWait
	}
	r, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAnthropicRequestAndResponse(t *testing.T) {
	var gotHeader http.Header
	var gotBody map[string]any
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader, gotPath = r.Header.Clone(), r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &gotBody); err != nil {
			t.Errorf("body: %v", err)
		}
		_, _ = w.Write([]byte(okBody))
	}))
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderAnthropic, AnthropicAPIKey: "sk-test", AnthropicBaseURL: srv.URL})

	res, err := r.Complete(context.Background(), Request{Point: L1, System: "SYS", User: "hello", MaxTokens: 77})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/messages" || gotHeader.Get("x-api-key") != "sk-test" ||
		gotHeader.Get("anthropic-version") != "2023-06-01" || gotHeader.Get("Content-Type") != "application/json" {
		t.Fatalf("path/headers: %s %v", gotPath, gotHeader)
	}
	if gotBody["model"] != "claude-haiku-5-5" || gotBody["max_tokens"].(float64) != 77 {
		t.Fatalf("body: %v", gotBody)
	}
	msgs := gotBody["messages"].([]any)
	if m := msgs[0].(map[string]any); m["role"] != "user" || m["content"] != "hello" {
		t.Fatalf("messages: %v", msgs)
	}
	sys := gotBody["system"].([]any)[0].(map[string]any)
	if sys["text"] != "SYS" || sys["cache_control"].(map[string]any)["type"] != "ephemeral" {
		t.Fatalf("system: %v", sys)
	}
	c := res.Call
	if res.Text != "ok!" || !c.OK || c.Provider != ProviderAnthropic || c.Point != L1 || c.ID == "" || c.At.IsZero() {
		t.Fatalf("result: %+v", res)
	}
	// cache creation (10) is folded into input; cache read stays separate.
	if c.InputTokens != 110 || c.OutputTokens != 20 || c.CacheReadTokens != 50 || c.Raw != okBody {
		t.Fatalf("call: %+v", c)
	}
	want := (110*0.10 + 20*0.50 + 50*0.01) / 1e6
	if c.CostUSD < want*0.999 || c.CostUSD > want*1.001 {
		t.Fatalf("cost %v want %v", c.CostUSD, want)
	}
}

func TestAnthropicErrorMapping(t *testing.T) {
	cases := []struct {
		status      int
		unavailable bool
		attempts    int32
	}{
		{401, true, 1}, {403, true, 1}, {400, false, 1}, {429, false, 4}, {500, false, 2}, {529, false, 2},
	}
	for _, tc := range cases {
		var n atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n.Add(1)
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"some_error","message":"nope"}}`))
		}))
		r := newTestRouter(t, Config{Provider: ProviderAnthropic, AnthropicAPIKey: "k", AnthropicBaseURL: srv.URL})
		res, err := r.Complete(context.Background(), Request{Point: L2, User: "x"})
		srv.Close()
		if err == nil || errors.Is(err, ErrUnavailable) != tc.unavailable || errors.Is(err, ErrBusy) != (tc.status == 429) {
			t.Errorf("status %d: err=%v unavailable=%v", tc.status, err, tc.unavailable)
		}
		if n.Load() != tc.attempts {
			t.Errorf("status %d: %d attempts, want %d", tc.status, n.Load(), tc.attempts)
		}
		if res.Call.OK || !strings.Contains(res.Call.Error, "nope") || res.Call.ID == "" {
			t.Errorf("status %d: call %+v", tc.status, res.Call)
		}
	}
}

func TestAnthropicRetryRecovers(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if n.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(okBody))
	}))
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderAnthropic, AnthropicAPIKey: "k", AnthropicBaseURL: srv.URL})
	res, err := r.Complete(context.Background(), Request{Point: L2, User: "x"})
	if err != nil || res.Text != "ok!" || n.Load() != 2 {
		t.Fatalf("err=%v text=%q attempts=%d", err, res.Text, n.Load())
	}
}

func TestAnthropicMissingKeyIsUnavailableWithoutRequest(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { n.Add(1) }))
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderAnthropic, AnthropicBaseURL: srv.URL})
	if _, err := r.Complete(context.Background(), Request{Point: L1, User: "x"}); !errors.Is(err, ErrUnavailable) || n.Load() != 0 {
		t.Fatalf("err=%v requests=%d", err, n.Load())
	}
}
