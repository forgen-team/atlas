//go:build !witems

package egress

// GatewayListed is false in the public build: /v1/llm/status has no
// claude-gateway (Witems) provider, and the name is not in the binary
// (scripts/check-public-build.sh).
const GatewayListed = false

// gatewayName is how the gateway destination is written to the user.
const gatewayName = "gateway"
