//go:build witems

package egress

// GatewayListed: the Witems build lists the claude-gateway provider in
// /v1/llm/status ("what leaves this machine"); the public build does not.
const GatewayListed = true

// gatewayName is how the gateway destination is written to the user.
const gatewayName = "claude-gateway"
