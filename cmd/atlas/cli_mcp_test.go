package main

import (
	"errors"
	"strings"
	"testing"
)

func TestParseMCPArgs(t *testing.T) {
	t.Setenv("ATLAS_MCP_WORKSPACE", "from-env")
	for _, tc := range []struct {
		args []string
		want string
		err  error
	}{
		{nil, "from-env", nil},
		{[]string{"--workspace", "shop"}, "shop", nil},
		{[]string{"extra"}, "", errUsage},
		{[]string{"--bogus"}, "", errUsage},
	} {
		got, err := parseMCPArgs(tc.args)
		if got != tc.want || !errors.Is(err, tc.err) {
			t.Errorf("%v: got %q, %v", tc.args, got, err)
		}
	}
}

func TestMCPIsInUsageAndRunsBeforeCLI(t *testing.T) {
	if !strings.Contains(usageText(), "atlas [--data-dir DIR] mcp") {
		t.Error("usage text lacks mcp")
	}
	if !isMCP([]string{"mcp", "--workspace", "x"}) || isMCP([]string{"ask"}) || isMCP(nil) {
		t.Error("isMCP")
	}
}
