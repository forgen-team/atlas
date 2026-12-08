package llm

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestSmokeRealClaudeCLI makes one real `claude -p` call. Gate:
// ATLAS_LLM_SMOKE=1. Only a harmless sentence is sent.
func TestSmokeRealClaudeCLI(t *testing.T) {
	if os.Getenv("ATLAS_LLM_SMOKE") != "1" {
		t.Skip("set ATLAS_LLM_SMOKE=1 to call the real claude CLI")
	}
	cfg := FromEnv(func(string) string { return "" })
	cfg.TempBase = t.TempDir()
	if m := os.Getenv("ATLAS_LLM_SMOKE_MODEL"); m != "" {
		cfg.Models = map[Point]string{L8: m}
	}
	r, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res, err := r.Complete(context.Background(), Request{Point: L8, System: "You are terse.", User: "say ok", Timeout: 120 * time.Second})
	t.Logf("elapsed=%s err=%v text=%q call={provider:%s model:%s in:%d out:%d cacheRead:%d cost:%.6f ok:%v}",
		time.Since(start).Round(time.Millisecond), err, res.Text, res.Call.Provider, res.Call.Model,
		res.Call.InputTokens, res.Call.OutputTokens, res.Call.CacheReadTokens, res.Call.CostUSD, res.Call.OK)
	if err != nil {
		t.Fatalf("claude: %v", err)
	}
	if !strings.Contains(strings.ToLower(res.Text), "ok") {
		t.Fatalf("unexpected text %q", res.Text)
	}
}
