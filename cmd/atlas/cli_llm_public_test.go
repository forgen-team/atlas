//go:build !witems

package main

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/llm"
)

// TestCLIRefusesGatewayInPublicBuild: with ATLAS_LLM_PROVIDER=gateway in a
// build without the gateway, `llm status` says why every provider is off
// (as the server's status does) and `llm consent` refuses before asking or
// recording anything (oss-r4 S25).
func TestCLIRefusesGatewayInPublicBuild(t *testing.T) {
	withLang(t, i18n.English)
	cfg := config.Config{DataDir: t.TempDir()}
	if err := runCLI(cfg, []string{"ws", "create", "acme"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	setProvider(t, cfg.DataDir, "acme")
	t.Setenv("ATLAS_LLM_PROVIDER", "gateway")
	t.Setenv("CLAUDE_GATEWAY_URL", "http://127.0.0.1:1")

	var out bytes.Buffer
	if err := runCLI(cfg, []string{"llm", "status"}, &out); err != nil {
		t.Fatal(err)
	}
	refused := llm.ErrGatewayRefused.Error()
	for _, line := range strings.Split(out.String(), "\n") {
		if (strings.HasPrefix(line, "claudecli") || strings.HasPrefix(line, "anthropic")) && !strings.Contains(line, refused) {
			t.Fatalf("status line without the reason: %q\n%s", line, out.String())
		}
	}
	if !strings.Contains(refused, "not part of this build, so nothing was sent") {
		t.Fatalf("reason %q", refused)
	}

	out.Reset()
	if err := runCLI(cfg, []string{"llm", "consent", "acme", "--yes"}, &out); !errors.Is(err, llm.ErrGatewayRefused) {
		t.Fatalf("consent under gateway: %v\n%s", err, out.String())
	}
	if strings.Contains(out.String(), "Consent recorded") {
		t.Fatalf("recorded:\n%s", out.String())
	}
	t.Setenv("ATLAS_LLM_PROVIDER", "")
	out.Reset()
	if err := runCLI(cfg, []string{"llm", "consent", "acme", "--by", "tester", "--yes"}, &out); err != nil || !strings.Contains(out.String(), "Consent recorded") {
		t.Fatalf("consent after unsetting: %v\n%s", err, out.String())
	}
}
