package egress

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/llm"
)

// The claude-gateway (Witems) provider is listed in "what leaves this machine"
// only when the build has the witems tag; the default (public) build neither
// lists it nor writes its name in the report.
func TestStatusListsGatewayOnlyInWitemsBuild(t *testing.T) {
	r := status(llm.Config{GatewayURL: "http://gw.example:8080"}, llm.CLIStatus{})
	names := map[string]bool{}
	for _, p := range r.Providers {
		names[p.Name] = true
	}
	if !names[llm.ProviderClaudeCLI] || !names[llm.ProviderAnthropic] || !names[llm.ProviderNone] {
		t.Fatalf("providers %v", names)
	}
	if names[llm.ProviderGateway] != GatewayListed {
		t.Fatalf("gateway listed = %v, want %v", names[llm.ProviderGateway], GatewayListed)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if !GatewayListed && strings.Contains(string(raw), "claude-gateway") {
		t.Fatalf("public status mentions claude-gateway: %s", raw)
	}
}
