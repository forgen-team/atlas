package egress

import (
	"context"
	"strings"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/llm"
)

// ProviderInfo describes a provider for the "what leaves this machine" table.
// Note only points the user to the terms; it does not judge them.
type ProviderInfo struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Destination string `json:"destination"`
	TermsURL    string `json:"termsUrl,omitempty"`
	Note        string `json:"note"`
	Available   bool   `json:"available"`
	Reason      string `json:"reason,omitempty"`
}

// StatusReport is GET /v1/llm/status: what each provider needs, no secrets.
type StatusReport struct {
	Providers []ProviderInfo `json:"providers"`
	ClaudeCLI llm.CLIStatus  `json:"claudeCli"`
	// EnvProvider is ATLAS_LLM_PROVIDER when set (Settings.EnvProvider): it
	// beats every workspace's saved provider.
	EnvProvider string `json:"envProvider,omitempty"`
}

// envOffReason is shown for every provider while ATLAS_LLM_PROVIDER=none.
func envOffReason() string { return i18n.T("srv.egress.env_off") }

// Status checks the machine-level availability of every provider. The
// anthropic and gateway providers may still get a key from workspace settings.
//
// Under ATLAS_LLM_PROVIDER=none nothing is checked (the claude CLI is not
// even started) and every provider but none is unavailable.
func Status(ctx context.Context, base llm.Config) StatusReport {
	var env Settings
	env.applyEnv()
	// ATLAS_LLM_PROVIDER=none, or gateway in a build without it (refused:
	// nothing is sent): every provider but none is unavailable, with why.
	off := ""
	switch {
	case env.EnvProvider == llm.ProviderNone:
		off = envOffReason()
	case env.EnvProvider == llm.ProviderGateway && !llm.GatewayInBuild:
		off = llm.ErrGatewayRefused.Error()
	}
	if off != "" {
		r := status(base, llm.CLIStatus{Error: off})
		for i := range r.Providers {
			if r.Providers[i].Name != llm.ProviderNone {
				r.Providers[i].Available, r.Providers[i].Reason = false, off
			}
		}
		r.EnvProvider = env.EnvProvider
		return r
	}
	r := status(base, llm.CheckClaudeCLI(ctx, base.ClaudeBin))
	r.EnvProvider = env.EnvProvider
	return r
}

func status(base llm.Config, cli llm.CLIStatus) StatusReport {
	cliReason := cli.Error
	anthropicReason, gatewayReason := "", ""
	if strings.TrimSpace(base.AnthropicAPIKey) == "" {
		anthropicReason = i18n.T("srv.egress.reason_key")
	}
	if strings.TrimSpace(base.GatewayURL) == "" {
		gatewayReason = i18n.T("srv.egress.reason_gateway")
	}
	providers := []ProviderInfo{
		{Name: llm.ProviderClaudeCLI, Label: i18n.T("srv.egress.label.claudecli"), Destination: Destination(Settings{Provider: llm.ProviderClaudeCLI}),
			TermsURL:  "https://www.anthropic.com/legal/consumer-terms",
			Note:      i18n.T("srv.egress.note.claudecli"),
			Available: cli.Installed && cli.LoggedIn, Reason: cliReason},
		{Name: llm.ProviderAnthropic, Label: i18n.T("srv.egress.label.anthropic"), Destination: Destination(Settings{Provider: llm.ProviderAnthropic}),
			TermsURL:  "https://www.anthropic.com/legal/commercial-terms",
			Note:      i18n.T("srv.egress.note.anthropic"),
			Available: anthropicReason == "", Reason: anthropicReason},
	}
	if GatewayListed {
		providers = append(providers, ProviderInfo{Name: llm.ProviderGateway, Label: "claude-gateway(Witems)", Destination: Destination(Settings{Provider: llm.ProviderGateway, GatewayURL: base.GatewayURL}),
			Note:      i18n.T("srv.egress.note.gateway"),
			Available: gatewayReason == "", Reason: gatewayReason})
	}
	providers = append(providers, ProviderInfo{Name: llm.ProviderNone, Label: i18n.T("srv.egress.label.none"), Note: i18n.T("srv.egress.note.none"), Available: true})
	return StatusReport{ClaudeCLI: cli, Providers: providers}
}
