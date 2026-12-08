package egress

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
)

// ErrConsentRequired: nobody agreed to send this workspace's data to the
// configured provider yet (or the provider changed since). HTTP 409 — show
// the preview and ask.
var ErrConsentRequired = errors.New("egress: consent required before the first outbound call (see the preview)")

// ErrNoProvider: consent asked while the provider is none (nothing would be sent).
var ErrNoProvider = errors.New("egress: provider is none — choose a provider first")

// Consent records who agreed, when, and to which provider and destination.
type Consent struct {
	At          string `json:"at"`
	By          string `json:"by"`
	Provider    string `json:"provider"`
	Destination string `json:"destination"`
}

// claudeCLIDestination is the stored claude CLI destination. Screens and the
// CLI show it in the user's language by provider; legacyClaudeCLIDestination
// is the Korean wording consents were stored with before, still accepted.
const (
	claudeCLIDestination       = "Anthropic — through the local claude CLI (personal Claude subscription)"
	legacyClaudeCLIDestination = "Anthropic — 로컬 claude CLI(개인 Claude 구독) 경유"
)

// GatewayRefused reports whether s would send through the gateway in a build
// without it: nothing can be agreed to or sent then.
func GatewayRefused(s Settings) bool {
	return !llm.GatewayInBuild && s.Effective() == llm.ProviderGateway
}

// Destination is where the effective provider (Settings.Effective) sends
// requests, as shown to the user.
func Destination(s Settings) string {
	switch s.Effective() {
	case llm.ProviderClaudeCLI:
		return claudeCLIDestination
	case llm.ProviderAnthropic:
		return "https://api.anthropic.com (Anthropic API)"
	case llm.ProviderGateway:
		u := s.gatewayURL()
		if u == "" {
			return ""
		}
		return strings.TrimRight(u, "/") + " (" + gatewayName + ")"
	}
	return ""
}

// LoadConsent returns the stored consent, or nil when there is none.
func LoadConsent(ctx context.Context, db evidence.DB) (*Consent, error) {
	at, err := getSetting(ctx, db, KeyConsentedAt)
	if err != nil || at == "" {
		return nil, err
	}
	c := Consent{At: at}
	raw, err := getSetting(ctx, db, KeyConsent)
	if err != nil {
		return nil, err
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return nil, fmt.Errorf("egress: consent record: %w", err)
		}
		c.At = at
	}
	return &c, nil
}

// Valid reports whether c covers the current settings: same effective
// provider and destination (an environment override needs its own consent).
func (c *Consent) Valid(s Settings) bool {
	if c == nil || c.At == "" || c.Provider != s.Effective() {
		return false
	}
	d := Destination(s)
	return c.Destination == d || (d == claudeCLIDestination && c.Destination == legacyClaudeCLIDestination)
}

// Give records consent for the effective provider (Settings.Effective). by
// is who agreed (free text).
func Give(ctx context.Context, db evidence.DB, by string, now time.Time) (Consent, error) {
	s, err := Load(ctx, db)
	if err != nil {
		return Consent{}, err
	}
	if s.Effective() == llm.ProviderNone {
		return Consent{}, ErrNoProvider
	}
	if GatewayRefused(s) {
		return Consent{}, llm.ErrGatewayRefused
	}
	if strings.TrimSpace(by) == "" {
		by = "local-user"
	}
	c := Consent{At: id.Time(now), By: strings.TrimSpace(by), Provider: s.Effective(), Destination: Destination(s)}
	b, err := json.Marshal(c)
	if err != nil {
		return Consent{}, err
	}
	if err := setSetting(ctx, db, KeyConsent, string(b)); err != nil {
		return Consent{}, err
	}
	return c, setSetting(ctx, db, KeyConsentedAt, c.At)
}

// Revoke removes the consent; the next outbound call needs a new one.
func Revoke(ctx context.Context, db evidence.DB) error {
	_, err := db.ExecContext(ctx, `DELETE FROM settings WHERE key IN (?, ?)`, KeyConsentedAt, KeyConsent)
	return err
}
