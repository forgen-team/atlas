package egress

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/llm"
)

// cliOK is what `claude -p --output-format json` prints on success.
const cliOK = `{"type":"result","subtype":"success","is_error":false,"result":"ok","total_cost_usd":0.001,` +
	`"usage":{"input_tokens":7,"output_tokens":3},"modelUsage":{"claude-haiku-5-5":{}}}`

// fakeClaudeBin writes a `claude` stand-in that appends one line per run to
// hits.txt (also for `auth status`), and returns its path and a hit counter.
func fakeClaudeBin(t *testing.T) (bin string, hits func() int) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "hits.txt")
	bin = filepath.Join(dir, "claude")
	script := "#!/bin/sh\necho \"$1\" >> '" + log + "'\ncat > /dev/null\necho '" + cliOK + "'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, func() int {
		b, err := os.ReadFile(log)
		if err != nil {
			return 0
		}
		return strings.Count(string(b), "\n")
	}
}

// claudeWorkspace stores provider claudecli with consent, as the settings
// screen would, and returns a client whose claude binary is the fake.
func claudeWorkspace(t *testing.T) (*Client, func() int) {
	t.Helper()
	t.Setenv("ATLAS_LLM_PROVIDER", "")
	db := newDB(t)
	s := Defaults()
	s.Provider = llm.ProviderClaudeCLI
	if err := Save(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	if _, err := Give(ctx, db, "tester", time.Now()); err != nil {
		t.Fatal(err)
	}
	bin, hits := fakeClaudeBin(t)
	return &Client{DB: db, Base: llm.Config{ClaudeBin: bin, TempBase: filepath.Join(t.TempDir(), "tmp"), RetryDelay: time.Millisecond}}, hits
}

// ATLAS_LLM_PROVIDER=none beats a workspace set to claudecli with consent:
// no point sends (the fake claude is never started), the status check does
// not start it either, consent cannot be given, and the saved choice stays.
func TestEnvNoneBeatsWorkspace(t *testing.T) {
	c, hits := claudeWorkspace(t)
	// Without the variable the workspace setting sends (the fake is reached).
	if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L8, User: "say ok"}}); err != nil || hits() != 1 {
		t.Fatalf("baseline: %v, %d runs", err, hits())
	}

	t.Setenv("ATLAS_LLM_PROVIDER", "none")
	before := hits()
	for _, p := range llm.Points {
		if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: p, User: "say ok"}}); !errors.Is(err, llm.ErrDisabled) {
			t.Errorf("%s: %v, want ErrDisabled", p, err)
		}
	}
	s, err := Load(ctx, c.DB)
	if err != nil {
		t.Fatal(err)
	}
	if s.Provider != llm.ProviderClaudeCLI || s.EnvProvider != llm.ProviderNone || s.Effective() != llm.ProviderNone {
		t.Fatalf("settings %q env %q effective %q", s.Provider, s.EnvProvider, s.Effective())
	}
	for _, p := range llm.Points {
		if s.Enabled(p) || !s.EnvOff(p) {
			t.Errorf("%s enabled under ATLAS_LLM_PROVIDER=none", p)
		}
	}
	consent, err := LoadConsent(ctx, c.DB)
	if err != nil || consent == nil || consent.Valid(s) || Destination(s) != "" {
		t.Fatalf("consent %+v valid %v destination %q (%v)", consent, consent.Valid(s), Destination(s), err)
	}
	if _, err := Give(ctx, c.DB, "tester", time.Now()); !errors.Is(err, ErrNoProvider) {
		t.Fatalf("give: %v", err)
	}
	p, err := Preview(ctx, c.DB, PreviewRequest{Point: llm.L6})
	if err != nil || p.Enabled || p.Provider != llm.ProviderNone || p.ConsentValid {
		t.Fatalf("preview %+v %v", p, err)
	}
	st := Status(ctx, c.Base)
	if st.EnvProvider != llm.ProviderNone || st.ClaudeCLI.Installed || st.ClaudeCLI.Error != envOffReason() {
		t.Fatalf("status %+v", st)
	}
	for _, pi := range st.Providers {
		if pi.Name != llm.ProviderNone && (pi.Available || pi.Reason != envOffReason()) {
			t.Errorf("status %s: %+v", pi.Name, pi)
		}
	}
	if hits() != before || count(t, c.DB, "llm_calls") != 1 {
		t.Fatalf("claude ran %d times under ATLAS_LLM_PROVIDER=none", hits()-before)
	}

	// Saving under the variable keeps the workspace choice (applied again without it).
	s.MaxCallsPerDay = 7
	if err := Save(ctx, c.DB, s); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATLAS_LLM_PROVIDER", "")
	if s, err = Load(ctx, c.DB); err != nil || s.Provider != llm.ProviderClaudeCLI || s.MaxCallsPerDay != 7 || !s.Enabled(llm.L6) {
		t.Fatalf("after save: %+v %v", s, err)
	}
	if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L8, User: "say ok"}}); err != nil || hits() != before+1 {
		t.Fatalf("after unset: %v, %d runs", err, hits()-before)
	}
}

// An unknown value fails closed (none); ATLAS_LLM_PROVIDER_<POINT>=none turns
// only that point off.
func TestEnvTypoAndPointOff(t *testing.T) {
	c, hits := claudeWorkspace(t)
	t.Setenv("ATLAS_LLM_PROVIDER", "nnone")
	if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L8, User: "x"}}); !errors.Is(err, llm.ErrDisabled) || hits() != 0 {
		t.Fatalf("typo: %v, %d runs", err, hits())
	}
	t.Setenv("ATLAS_LLM_PROVIDER", "")
	t.Setenv("ATLAS_LLM_PROVIDER_L9", "None")
	s, err := Load(ctx, c.DB)
	if err != nil || s.Enabled(llm.L9) || !s.EnvOff(llm.L9) || !s.Enabled(llm.L8) || s.EnvOff(llm.L8) {
		t.Fatalf("point off: %+v %v", s, err)
	}
	if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L9, User: "x"}}); !errors.Is(err, llm.ErrDisabled) || hits() != 0 {
		t.Fatalf("L9: %v, %d runs", err, hits())
	}
	if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L8, User: "x"}}); err != nil || hits() != 1 {
		t.Fatalf("L8: %v, %d runs", err, hits())
	}
}

// The variable naming another provider wins too, and the consent rule
// stays: the claudecli consent does not cover it, so nothing leaves until
// someone agrees to that provider.
func TestEnvOtherProviderNeedsItsConsent(t *testing.T) {
	c, hits := claudeWorkspace(t)
	f := newFakeAnthropic(t)
	c.Base.AnthropicAPIKey, c.Base.AnthropicBaseURL = "sk-test-0000", f.srv.URL
	t.Setenv("ATLAS_LLM_PROVIDER", "anthropic")
	if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L8, User: "x"}}); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("without its consent: %v", err)
	}
	got, err := Give(ctx, c.DB, "tester", time.Now())
	if err != nil || got.Provider != llm.ProviderAnthropic {
		t.Fatalf("give %+v %v", got, err)
	}
	if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L8, User: "x"}}); err != nil {
		t.Fatal(err)
	}
	if f.hits.Load() != 1 || hits() != 0 {
		t.Fatalf("anthropic %d, claude %d", f.hits.Load(), hits())
	}
	if s, _ := Load(ctx, c.DB); s.Provider != llm.ProviderClaudeCLI {
		t.Fatalf("stored provider changed: %q", s.Provider)
	}
}

// Under the variable gateway, CLAUDE_GATEWAY_URL is the destination.
func TestEnvGatewayURL(t *testing.T) {
	t.Setenv("ATLAS_LLM_PROVIDER", "gateway")
	t.Setenv("CLAUDE_GATEWAY_URL", "http://gw.example:8080/")
	s, err := Load(ctx, newDB(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := Destination(s); got != "http://gw.example:8080 ("+gatewayName+")" {
		t.Fatalf("destination %q", got)
	}
	if cfg := s.Config(llm.Config{}); cfg.Provider != llm.ProviderGateway || cfg.GatewayURL != "http://gw.example:8080/" {
		t.Fatalf("config %q %q", cfg.Provider, cfg.GatewayURL)
	}
}
