package egress

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode"

	"github.com/forgen-team/atlas/internal/llm"
)

// TestClaudeCLIDestinationEnglish: the claude CLI destination is stored and
// sent in English (screens and the CLI localize it by provider), and a
// consent stored with the old Korean wording still covers the same settings,
// so nobody has to agree again after the upgrade (oss-r4 S25).
func TestClaudeCLIDestinationEnglish(t *testing.T) {
	s := Settings{Provider: llm.ProviderClaudeCLI}
	d := Destination(s)
	if d == "" || strings.IndexFunc(d, func(r rune) bool { return unicode.Is(unicode.Hangul, r) }) >= 0 {
		t.Fatalf("destination %q", d)
	}

	db := newDB(t)
	t.Setenv("ATLAS_LLM_PROVIDER", "")
	saved := Defaults()
	saved.Provider = llm.ProviderClaudeCLI
	if err := Save(ctx, db, saved); err != nil {
		t.Fatal(err)
	}
	old, _ := json.Marshal(Consent{At: "2026-11-26T00:00:00Z", By: "me", Provider: llm.ProviderClaudeCLI, Destination: legacyClaudeCLIDestination})
	if err := setSetting(ctx, db, KeyConsent, string(old)); err != nil {
		t.Fatal(err)
	}
	if err := setSetting(ctx, db, KeyConsentedAt, "2026-11-26T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConsent(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	cur, err := Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Valid(cur) {
		t.Fatalf("old Korean consent no longer valid: %+v for %q", c, Destination(cur))
	}
	// The old wording only stands in for the claude CLI, not for others.
	c.Provider = llm.ProviderAnthropic
	if c.Valid(Settings{Provider: llm.ProviderAnthropic}) {
		t.Fatal("old claude CLI wording accepted for the Anthropic API")
	}
}
