package llm

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Default models per tier (DESIGN §12 D3: Sonnet / Haiku / Opus by point).
const (
	ModelStandard = "claude-sonnet-5-5" // L2..L5·L9·L10·L12·L13 서술
	ModelFast     = "claude-haiku-5-5"  // L1, L8, L11 걸러내기·다듬기·고르기
	ModelDeep     = "claude-opus-5-5"   // L6, L7 질의·영향
)

var defaultModels = map[Point]string{
	L1: ModelFast, L2: ModelStandard, L3: ModelStandard, L4: ModelStandard, L5: ModelStandard,
	L6: ModelDeep, L7: ModelDeep, L8: ModelFast, L9: ModelStandard, L10: ModelStandard, L11: ModelFast, L12: ModelStandard, L13: ModelStandard,
}

// Config configures a Router. The zero value disables every point.
type Config struct {
	// Provider is the default provider: claudecli | anthropic | gateway | none.
	// Empty = none (sending data out must be an explicit choice; FromEnv
	// defaults to claudecli, the owner's decision D4).
	Provider string
	// PointProvider overrides Provider per point (e.g. L1: none turns it off).
	PointProvider map[Point]string
	// Models overrides the default model per point.
	Models map[Point]string

	AnthropicAPIKey  string
	AnthropicBaseURL string // default https://api.anthropic.com
	GatewayURL       string // CLAUDE_GATEWAY_URL
	GatewayToken     string // WITEMS_INTERNAL_TOKEN (X-Internal-Token)
	// GatewayApp is sent as X-Witems-App (WITEMS_APP_NAME, "atlas" in Witems)
	// so the gateway picks this app's Claude account profile. "" = no header.
	GatewayApp string
	ClaudeBin  string // claudecli executable; "" = auto-detect
	// TempBase holds the claudecli per-call working dirs. "" = os.TempDir()/atlas-claude.
	TempBase string
	// CLIConcurrency caps parallel claude processes. 0 = 2.
	CLIConcurrency int

	// Timeout is the default whole-call timeout. 0 = 180s.
	Timeout time.Duration
	// RetryDelay is the wait before the single 5xx retry and the first wait
	// of the 429 backoff (then doubled each time). 0 = 1s.
	RetryDelay time.Duration
	// RetryMaxWait caps the time spent waiting on 429 answers in one call
	// (the call's deadline also bounds it). 0 = 60s.
	RetryMaxWait time.Duration
	// GatewayQueueWait is how long an interactive gateway call keeps asking
	// for a slot while the gateway answers 429 queue_full, on top of Timeout.
	// 0 = 180s.
	GatewayQueueWait time.Duration

	// MaxCostUSDPerDay / MaxCallsPerDay cap one local day (memory counters,
	// reset on restart). 0 = unlimited.
	MaxCostUSDPerDay float64
	MaxCallsPerDay   int

	// Prices overrides or extends the price table. Keys: an exact model id or
	// a family word ("opus", "sonnet", "haiku").
	Prices map[string]Price

	// HTTPClient is used by anthropic and gateway. nil = a default client
	// (built only when one of them is in use).
	HTTPClient *http.Client
	BeforeSend BeforeSend
	// Now is for tests. nil = time.Now.
	Now func() time.Time
}

// FromEnv reads the ATLAS_LLM_* settings; getenv is usually os.Getenv.
//
//	ATLAS_LLM_PROVIDER, ATLAS_LLM_PROVIDER_<POINT>, ATLAS_LLM_MODEL_<POINT>,
//	ANTHROPIC_API_KEY, CLAUDE_GATEWAY_URL, WITEMS_INTERNAL_TOKEN, WITEMS_APP_NAME,
//	ATLAS_LLM_CLAUDE_BIN, ATLAS_LLM_MAX_USD_PER_DAY, ATLAS_LLM_MAX_CALLS_PER_DAY
func FromEnv(getenv func(string) string) Config {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	cfg := Config{
		Provider:         strings.ToLower(get("ATLAS_LLM_PROVIDER")),
		PointProvider:    map[Point]string{},
		Models:           map[Point]string{},
		AnthropicAPIKey:  get("ANTHROPIC_API_KEY"),
		GatewayURL:       get("CLAUDE_GATEWAY_URL"),
		GatewayToken:     get("WITEMS_INTERNAL_TOKEN"),
		GatewayApp:       get("WITEMS_APP_NAME"),
		ClaudeBin:        get("ATLAS_LLM_CLAUDE_BIN"),
		MaxCostUSDPerDay: parseFloat(get("ATLAS_LLM_MAX_USD_PER_DAY")),
		MaxCallsPerDay:   int(parseFloat(get("ATLAS_LLM_MAX_CALLS_PER_DAY"))),
	}
	if cfg.Provider == "" {
		cfg.Provider = ProviderClaudeCLI
	}
	for _, p := range Points {
		if v := strings.ToLower(get("ATLAS_LLM_PROVIDER_" + string(p))); v != "" {
			cfg.PointProvider[p] = v
		}
		if v := get("ATLAS_LLM_MODEL_" + string(p)); v != "" {
			cfg.Models[p] = v
		}
	}
	return cfg
}

func parseFloat(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 {
		return 0 // unset or malformed: no cap
	}
	return v
}

// providerFor is the provider name configured for p.
func (c Config) providerFor(p Point) string {
	if v := c.PointProvider[p]; v != "" {
		return v
	}
	if c.Provider == "" {
		return ProviderNone
	}
	return c.Provider
}

// ModelFor is the model configured for p.
func (c Config) ModelFor(p Point) string {
	if v := c.Models[p]; v != "" {
		return v
	}
	return defaultModels[p]
}

func (c Config) validate() error {
	names := []string{c.Provider}
	for _, n := range c.PointProvider {
		names = append(names, n)
	}
	for _, n := range names {
		switch n {
		case ProviderGateway:
			if !GatewayInBuild {
				return ErrGatewayRefused
			}
		case "", ProviderClaudeCLI, ProviderAnthropic, ProviderNone:
		default:
			return fmt.Errorf("llm: unknown provider %q (claudecli|anthropic|gateway|none)", n)
		}
	}
	return nil
}

func (c Config) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return 180 * time.Second
}

func (c Config) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}
