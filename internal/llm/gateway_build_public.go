//go:build !witems

package llm

// GatewayInBuild is false in the public build: the gateway provider (the
// host app's HTTP gateway) is not one of the destinations "what goes out"
// lists, so a configuration naming it is refused and nothing is sent
// (oss-r4 S25). The host-app build (-tags witems) has it.
const GatewayInBuild = false
