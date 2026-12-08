package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestDefaultModelsPerPoint(t *testing.T) {
	var c Config
	want := map[Point]string{L1: ModelFast, L2: ModelStandard, L3: ModelStandard, L4: ModelStandard,
		L5: ModelStandard, L6: ModelDeep, L7: ModelDeep, L8: ModelFast, L9: ModelStandard}
	for p, m := range want {
		if got := c.ModelFor(p); got != m {
			t.Errorf("%s: %s want %s", p, got, m)
		}
	}
	if ModelStandard != "claude-sonnet-5-5" || ModelFast != "claude-haiku-5-5" || ModelDeep != "claude-opus-5-5" {
		t.Fatal("default model ids changed")
	}
}

func TestFromEnv(t *testing.T) {
	env := map[string]string{
		"ATLAS_LLM_PROVIDER": " Gateway ", "ATLAS_LLM_PROVIDER_L1": "none", "ATLAS_LLM_MODEL_L6": "my-model",
		"ANTHROPIC_API_KEY": "k", "CLAUDE_GATEWAY_URL": "http://gw", "WITEMS_INTERNAL_TOKEN": "t", "WITEMS_APP_NAME": " atlas ",
		"ATLAS_LLM_MAX_USD_PER_DAY": "2.5", "ATLAS_LLM_MAX_CALLS_PER_DAY": "40",
	}
	c := FromEnv(func(k string) string { return env[k] })
	if c.Provider != ProviderGateway || c.providerFor(L1) != ProviderNone || c.providerFor(L2) != ProviderGateway ||
		c.ModelFor(L6) != "my-model" || c.ModelFor(L7) != ModelDeep || c.AnthropicAPIKey != "k" ||
		c.GatewayURL != "http://gw" || c.GatewayToken != "t" || c.GatewayApp != "atlas" || c.MaxCostUSDPerDay != 2.5 || c.MaxCallsPerDay != 40 {
		t.Fatalf("%+v", c)
	}
	if d := FromEnv(func(string) string { return "" }); d.Provider != ProviderClaudeCLI {
		t.Fatalf("default provider = %q", d.Provider)
	}
}

func TestUnknownProviderAndPoint(t *testing.T) {
	if _, err := New(Config{Provider: "openai"}); err == nil {
		t.Fatal("unknown provider accepted")
	}
	if _, err := New(Config{PointProvider: map[Point]string{L1: "x"}}); err == nil {
		t.Fatal("unknown point provider accepted")
	}
	r := newTestRouter(t, Config{Provider: ProviderNone})
	if _, err := r.Complete(context.Background(), Request{Point: "L99", User: "x"}); err == nil || errors.Is(err, ErrDisabled) {
		t.Fatalf("err=%v", err)
	}
}

type failTransport struct{ calls atomic.Int32 }

func (f *failTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.calls.Add(1)
	return nil, errors.New("network must not be touched")
}

// provider none: no HTTP client, no process, ErrDisabled for every point.
func TestNoneProviderTouchesNothing(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	bin := fakeClaude(t, dir, "touch '"+marker+"'")
	tr := &failTransport{}
	temp := filepath.Join(dir, "tmpbase")
	// Even with credentials and URLs configured, none must stay inert.
	r, err := New(Config{Provider: ProviderNone, HTTPClient: &http.Client{Transport: tr}, AnthropicAPIKey: "k",
		GatewayURL: "http://127.0.0.1:1", ClaudeBin: bin, TempBase: temp})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.providers) != 0 {
		t.Fatalf("providers built for none: %v", r.providers)
	}
	for _, p := range Points {
		if r.Enabled(p) {
			t.Errorf("%s enabled", p)
		}
		res, err := r.Complete(context.Background(), Request{Point: p, User: "x"})
		if !errors.Is(err, ErrDisabled) || res.Call.ID != "" {
			t.Errorf("%s: err=%v call=%+v", p, err, res.Call)
		}
	}
	if tr.calls.Load() != 0 {
		t.Error("HTTP transport was used")
	}
	for _, path := range []string{marker, temp, filepath.Join(dir, "args.txt")} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s exists: a process ran or a dir was made", path)
		}
	}
	if calls, _ := r.Spent(); calls != 0 {
		t.Errorf("none counted %d calls", calls)
	}
}

func TestEmptyConfigIsNone(t *testing.T) {
	r := newTestRouter(t, Config{})
	if _, err := r.Complete(context.Background(), Request{Point: L1, User: "x"}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("err=%v", err)
	}
}

func TestOnlyUsedProvidersAreBuilt(t *testing.T) {
	r := newTestRouter(t, Config{Provider: ProviderAnthropic, PointProvider: map[Point]string{
		L6: ProviderNone, L7: ProviderNone, L1: ProviderClaudeCLI}})
	if len(r.providers) != 2 || r.providers[ProviderAnthropic] == nil || r.providers[ProviderClaudeCLI] == nil {
		t.Fatalf("providers: %v", r.providers)
	}
	if r.Enabled(L6) || !r.Enabled(L2) {
		t.Fatal("per-point none not honoured")
	}
}

func okServer(t *testing.T, n *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		_, _ = w.Write([]byte(okBody))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCallCapStopsFurtherCalls(t *testing.T) {
	var n atomic.Int32
	srv := okServer(t, &n)
	r := newTestRouter(t, Config{Provider: ProviderAnthropic, AnthropicAPIKey: "k", AnthropicBaseURL: srv.URL, MaxCallsPerDay: 2})
	for i := 0; i < 2; i++ {
		if _, err := r.Complete(context.Background(), Request{Point: L1, User: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	res, err := r.Complete(context.Background(), Request{Point: L1, User: "x"})
	if !errors.Is(err, ErrBudget) || n.Load() != 2 || res.Call.ID != "" {
		t.Fatalf("err=%v requests=%d", err, n.Load())
	}
}

func TestCostCapStopsFurtherCalls(t *testing.T) {
	var n atomic.Int32
	srv := okServer(t, &n)
	// Each okBody call on Haiku costs ~$0.0000255; override the price so one call exceeds the cap.
	r := newTestRouter(t, Config{Provider: ProviderAnthropic, AnthropicAPIKey: "k", AnthropicBaseURL: srv.URL,
		MaxCostUSDPerDay: 0.5, Prices: map[string]Price{"haiku": {Input: 5000, Output: 0, CacheRead: 0}}})
	if _, err := r.Complete(context.Background(), Request{Point: L1, User: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, cost := r.Spent(); cost < 0.5 {
		t.Fatalf("cost %v", cost)
	}
	if _, err := r.Complete(context.Background(), Request{Point: L1, User: "x"}); !errors.Is(err, ErrBudget) || n.Load() != 1 {
		t.Fatalf("err=%v requests=%d", err, n.Load())
	}
}

func TestBudgetResetsOnNewDay(t *testing.T) {
	var n atomic.Int32
	srv := okServer(t, &n)
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.Local)
	r := newTestRouter(t, Config{Provider: ProviderAnthropic, AnthropicAPIKey: "k", AnthropicBaseURL: srv.URL,
		MaxCallsPerDay: 1, Now: func() time.Time { return now }})
	if _, err := r.Complete(context.Background(), Request{Point: L1, User: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Complete(context.Background(), Request{Point: L1, User: "x"}); !errors.Is(err, ErrBudget) {
		t.Fatalf("err=%v", err)
	}
	now = now.Add(24 * time.Hour)
	if _, err := r.Complete(context.Background(), Request{Point: L1, User: "x"}); err != nil {
		t.Fatalf("next day: %v", err)
	}
}

func TestFailedCallsCountAgainstCallCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(400) }))
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderAnthropic, AnthropicAPIKey: "k", AnthropicBaseURL: srv.URL, MaxCallsPerDay: 1})
	_, _ = r.Complete(context.Background(), Request{Point: L1, User: "x"})
	if _, err := r.Complete(context.Background(), Request{Point: L1, User: "x"}); !errors.Is(err, ErrBudget) {
		t.Fatalf("err=%v", err)
	}
}

func TestBeforeSendHookRewritesRequest(t *testing.T) {
	var seen Request
	var n atomic.Int32
	srv := okServer(t, &n)
	r := newTestRouter(t, Config{Provider: ProviderAnthropic, AnthropicAPIKey: "k", AnthropicBaseURL: srv.URL,
		BeforeSend: func(_ context.Context, req Request) (Request, error) {
			seen = req
			req.User = "MASKED"
			return req, nil
		}})
	if _, err := r.Complete(context.Background(), Request{Point: L7, User: "secret", JSON: true}); err != nil {
		t.Fatal(err)
	}
	if seen.Point != L7 || seen.Model != ModelDeep || seen.User != "secret" || seen.System != jsonInstruction {
		t.Fatalf("hook saw %+v", seen)
	}
}

func TestBeforeSendHookCanReject(t *testing.T) {
	var n atomic.Int32
	srv := okServer(t, &n)
	boom := errors.New("egress blocked")
	r := newTestRouter(t, Config{Provider: ProviderAnthropic, AnthropicAPIKey: "k", AnthropicBaseURL: srv.URL, MaxCallsPerDay: 1,
		BeforeSend: func(context.Context, Request) (Request, error) { return Request{}, boom }})
	for i := 0; i < 3; i++ { // rejected calls never count against the cap
		res, err := r.Complete(context.Background(), Request{Point: L1, User: "x"})
		if !errors.Is(err, boom) || n.Load() != 0 || res.Call.ID != "" {
			t.Fatalf("err=%v requests=%d", err, n.Load())
		}
	}
	if calls, _ := r.Spent(); calls != 0 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestPerPointModelAndRequestOverride(t *testing.T) {
	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sent = body.Model
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"x"}],"usage":{}}`))
	}))
	defer srv.Close()
	r := newTestRouter(t, Config{Provider: ProviderAnthropic, AnthropicAPIKey: "k", AnthropicBaseURL: srv.URL,
		Models: map[Point]string{L3: "custom-model"}})
	for _, tc := range []struct {
		req  Request
		want string
	}{
		{Request{Point: L3, User: "x"}, "custom-model"},
		{Request{Point: L6, User: "x"}, ModelDeep},
		{Request{Point: L6, User: "x", Model: "explicit"}, "explicit"},
	} {
		res, err := r.Complete(context.Background(), tc.req)
		if err != nil || sent != tc.want || res.Call.Model != tc.want {
			t.Errorf("%+v: sent=%q call=%q err=%v", tc.req, sent, res.Call.Model, err)
		}
	}
}

func TestPriceLookup(t *testing.T) {
	c := Config{Prices: map[string]Price{"claude-x": {Input: 1}, "sonnet": {Input: 9}}}
	if c.priceFor("claude-x").Input != 1 || c.priceFor("claude-sonnet-5-5").Input != 9 ||
		c.priceFor("claude-opus-5-5").Output != 20 || c.priceFor("mystery") != (Price{}) {
		t.Fatal("price lookup")
	}
	if got := (Config{}).cost("claude-sonnet-5-5", 1_000_000, 1_000_000, 1_000_000); got != 2+10+0.10 {
		t.Fatalf("cost %v", got)
	}
}
