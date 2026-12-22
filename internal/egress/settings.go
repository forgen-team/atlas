// Package egress is the only way atlas sends workspace data to an LLM
// (DESIGN §8.2·§8.3). It wraps llm.Router per workspace: the workspace's own
// provider settings, the do-not-send list and size limit (redact.Outbound in
// the BeforeSend hook), per-point switches, daily call/cost caps counted from
// llm_calls, consent before the first outbound call, and a record of every
// call (llm_calls, egress_log without the payload, llm_outputs).
package egress

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/llm"
)

// Workspace settings keys (table settings).
const (
	KeyLLM         = "llm.settings"
	KeyConsentedAt = "egress.consented_at"
	KeyConsent     = "egress.consent" // JSON Consent
)

// Default daily caps (DESIGN §6.5 상한 장치) [추정 — 첫 실측 뒤 조정].
const (
	DefaultMaxCallsPerDay = 300
	DefaultMaxUSDPerDay   = 5.0
	// DefaultJourneyAutoLimit: journeys narrated per collection [추정].
	DefaultJourneyAutoLimit = 20
	// DefaultJourneyRetryLimit: failed tries at the same input after which
	// automatic narration skips a journey until its input changes [추정].
	DefaultJourneyRetryLimit = 3
)

// PointSetting turns one usage point on or off and may override its model.
type PointSetting struct {
	Enabled bool   `json:"enabled"`
	Model   string `json:"model,omitempty"`
}

// Deny is the stored "do not send" list (redact.Denylist).
type Deny struct {
	Paths       []string `json:"paths"`
	Channels    []string `json:"channels"`
	ProjectKeys []string `json:"projectKeys"`
	MaxBytes    int      `json:"maxBytes,omitempty"` // 0 = redact.MaxOutboundBytes
}

// Settings is a workspace's LLM configuration. Secrets are credentials ids
// (internal/secrets), never values.
type Settings struct {
	Provider       string                     `json:"provider"`
	Points         map[llm.Point]PointSetting `json:"points"`
	MaxCallsPerDay int                        `json:"maxCallsPerDay"`
	MaxUSDPerDay   float64                    `json:"maxUsdPerDay"`
	Deny           Deny                       `json:"deny"`
	GatewayURL     string                     `json:"gatewayUrl,omitempty"`
	AnthropicKeyID string                     `json:"anthropicKeyId,omitempty"`
	GatewayTokenID string                     `json:"gatewayTokenId,omitempty"`
	// Hints are secrets.Hint (last 4 characters) taken when the key was saved.
	AnthropicKeyHint string `json:"anthropicKeyHint,omitempty"`
	GatewayTokenHint string `json:"gatewayTokenHint,omitempty"`
	// JourneyAutoLimit caps the journeys narrated after one collection on
	// the standalone app (0 = DefaultJourneyAutoLimit; the L9 switch turns
	// it off).
	JourneyAutoLimit int `json:"journeyAutoLimit,omitempty"`
	// JourneyRetryLimit: after this many failed tries at the same input a
	// journey is left out of automatic narration until the input changes
	// (0 = DefaultJourneyRetryLimit). [설명 만들기] still sends it.
	JourneyRetryLimit int `json:"journeyRetryLimit,omitempty"`

	// EnvProvider is ATLAS_LLM_PROVIDER when it is set: it beats Provider
	// for everything that decides a send (Enabled, Config, Destination,
	// consent). An unknown value counts as none. Filled by Load, never stored
	// — the saved choice applies again once the variable is gone.
	EnvProvider string `json:"-"`
	// EnvPointsOff: points ATLAS_LLM_PROVIDER_<POINT>=none turns off. Other
	// per-point values are ignored here (one provider and one consent per
	// workspace). Filled by Load, never stored.
	EnvPointsOff map[llm.Point]bool `json:"-"`
}

// Getenv reads the ATLAS_LLM_PROVIDER* override (a variable for tests).
var Getenv = os.Getenv

// applyEnv fills the environment override of s.
func (s *Settings) applyEnv() {
	s.EnvProvider, s.EnvPointsOff = "", nil
	if v := strings.ToLower(strings.TrimSpace(Getenv("ATLAS_LLM_PROVIDER"))); v != "" {
		switch v {
		case llm.ProviderClaudeCLI, llm.ProviderAnthropic, llm.ProviderGateway, llm.ProviderNone:
			s.EnvProvider = v
		default:
			s.EnvProvider = llm.ProviderNone // a typo must not send
		}
	}
	for _, p := range llm.Points {
		if strings.EqualFold(strings.TrimSpace(Getenv("ATLAS_LLM_PROVIDER_"+string(p))), llm.ProviderNone) {
			if s.EnvPointsOff == nil {
				s.EnvPointsOff = map[llm.Point]bool{}
			}
			s.EnvPointsOff[p] = true
		}
	}
}

// Effective is the provider sends use: ATLAS_LLM_PROVIDER when set, else
// the workspace's choice. This is the one place that decides it.
func (s Settings) Effective() string {
	if s.EnvProvider != "" {
		return s.EnvProvider
	}
	return s.Provider
}

// inherits names the point a stored setting without its own entry follows:
// L9 (사용자 여정 설명) went through the L4 setting before it was a point
// of its own, so a workspace saved then keeps its L4 choice (switch and
// model) for journeys; L10 (업무 영역 초안) likewise follows L4 (컴포넌트·흐름
// 서술) until it is saved on its own; L11 (시작점 고르기) is part of answering
// and follows L6 (질의응답); L12 (기능 설명) and L13 (주간 릴리즈 노트)
// follow L4 too. Applied when reading; nothing stored is rewritten.
var inherits = map[llm.Point]llm.Point{llm.L9: llm.L4, llm.L10: llm.L4, llm.L11: llm.L6, llm.L12: llm.L4, llm.L13: llm.L4}

// Defaults: provider none (sending out is an explicit choice, DESIGN §8.4),
// every point on with its default model.
func Defaults() Settings {
	s := Settings{Provider: llm.ProviderNone, Points: map[llm.Point]PointSetting{},
		MaxCallsPerDay: DefaultMaxCallsPerDay, MaxUSDPerDay: DefaultMaxUSDPerDay}
	for _, p := range llm.Points {
		s.Points[p] = PointSetting{Enabled: true}
	}
	return s
}

// gatewayURL is the gateway sends use: under the environment override
// CLAUDE_GATEWAY_URL first, else the stored address.
func (s Settings) gatewayURL() string {
	if s.EnvProvider != "" {
		if u := strings.TrimSpace(Getenv("CLAUDE_GATEWAY_URL")); u != "" {
			return u
		}
	}
	return s.GatewayURL
}

// Enabled reports whether point p would send anything (the environment
// override first, then the workspace switches).
func (s Settings) Enabled(p llm.Point) bool {
	return s.Effective() != llm.ProviderNone && !s.EnvPointsOff[p] && s.Points[p].Enabled
}

// EnvOff reports whether the environment turns point p off whatever the
// workspace settings say.
func (s Settings) EnvOff(p llm.Point) bool {
	return s.EnvProvider == llm.ProviderNone || s.EnvPointsOff[p]
}

// Model is the model used for p.
func (s Settings) Model(p llm.Point) string {
	if m := strings.TrimSpace(s.Points[p].Model); m != "" {
		return m
	}
	return llm.Config{}.ModelFor(p)
}

// JourneyAuto is the per-collection cap of automatic journey narration.
func (s Settings) JourneyAuto() int {
	if s.JourneyAutoLimit > 0 {
		return s.JourneyAutoLimit
	}
	return DefaultJourneyAutoLimit
}

// JourneyRetry is how many failed tries at the same input automatic
// narration makes before it skips the journey until the input changes.
func (s Settings) JourneyRetry() int {
	if s.JourneyRetryLimit > 0 {
		return s.JourneyRetryLimit
	}
	return DefaultJourneyRetryLimit
}

// Validate checks the provider, points, caps and gateway address.
func (s Settings) Validate() error {
	switch s.Provider {
	case llm.ProviderGateway:
		if !llm.GatewayInBuild {
			return llm.ErrGatewayRefused
		}
	case llm.ProviderClaudeCLI, llm.ProviderAnthropic, llm.ProviderNone:
	default:
		if !llm.GatewayInBuild {
			return fmt.Errorf("provider must be claudecli, anthropic or none (got %q)", s.Provider)
		}
		return fmt.Errorf("provider must be claudecli, anthropic, gateway or none (got %q)", s.Provider)
	}
	for p := range s.Points {
		if !knownPoint(p) {
			return fmt.Errorf("unknown point %q", p)
		}
	}
	if s.MaxCallsPerDay < 0 || s.MaxUSDPerDay < 0 || s.Deny.MaxBytes < 0 || s.JourneyAutoLimit < 0 || s.JourneyRetryLimit < 0 {
		return errors.New("caps must not be negative")
	}
	if s.Provider == llm.ProviderGateway && !strings.HasPrefix(s.GatewayURL, "http") {
		return errors.New("gateway provider needs gatewayUrl (http(s)://…)")
	}
	return nil
}

func knownPoint(p llm.Point) bool {
	for _, q := range llm.Points {
		if q == p {
			return true
		}
	}
	return false
}

// Load reads the workspace settings, filling defaults for what is missing
// (a point without an entry follows the point it inherits from, if any).
// The ATLAS_LLM_PROVIDER* override is read here too (EnvProvider), so every
// caller that decides a send sees it.
func Load(ctx context.Context, db evidence.DB) (Settings, error) {
	s, err := load(ctx, db)
	s.applyEnv()
	return s, err
}

func load(ctx context.Context, db evidence.DB) (Settings, error) {
	s := Defaults()
	raw, err := getSetting(ctx, db, KeyLLM)
	if err != nil || raw == "" {
		return s, err
	}
	s.Points = map[llm.Point]PointSetting{} // only the stored points: the rest are filled below
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return Defaults(), fmt.Errorf("egress: settings %s: %w", KeyLLM, err)
	}
	if s.Points == nil {
		s.Points = map[llm.Point]PointSetting{}
	}
	for _, p := range llm.Points {
		if _, ok := s.Points[p]; ok {
			continue
		}
		if from, ok := s.Points[inherits[p]]; ok {
			s.Points[p] = from
			continue
		}
		s.Points[p] = PointSetting{Enabled: true}
	}
	return s, nil
}

// Save validates and stores s.
func Save(ctx context.Context, db evidence.DB, s Settings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return setSetting(ctx, db, KeyLLM, string(b))
}

func getSetting(ctx context.Context, db evidence.DB, key string) (string, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("egress: read setting %s: %w", key, err)
	}
	return v, nil
}

func setSetting(ctx context.Context, db evidence.DB, key, value string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("egress: write setting %s: %w", key, err)
	}
	return nil
}
