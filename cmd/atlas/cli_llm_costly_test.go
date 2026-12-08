package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/i18n"
)

// R7 N17: `llm consent` names every Opus-tier point that is on (not just the
// L6 the preview is built from) and says how to turn one off.
func TestCLIConsentNamesCostlyPoints(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir()}
	if err := runCLI(cfg, []string{"ws", "create", "acme"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	setProvider(t, cfg.DataDir, "acme")
	consent := func() string {
		var out bytes.Buffer
		if err := runCLI(cfg, []string{"llm", "consent", "acme", "--by", "tester", "--yes"}, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	got := consent()
	for _, want := range []string{"L6 (질의응답)", "L7 (영향 설명)", "ATLAS_LLM_PROVIDER_<지점>=none", "ATLAS_LLM_PROVIDER_L6=none"} {
		if !strings.Contains(got, want) {
			t.Errorf("consent output lacks %q:\n%s", want, got)
		}
	}

	// A point the environment turns off is not listed.
	t.Setenv("ATLAS_LLM_PROVIDER_L7", "none")
	got = consent()
	if !strings.Contains(got, "L6 (질의응답)") || strings.Contains(got, "L7 (") {
		t.Errorf("with L7 off by the environment:\n%s", got)
	}

	// In English the line is English too.
	withLang(t, i18n.English)
	t.Setenv("ATLAS_LLM_PROVIDER_L7", "")
	got = consent()
	for _, want := range []string{"L6 (Q&A)", "L7 (Impact explanation)", "ATLAS_LLM_PROVIDER_<POINT>=none", "ATLAS_LLM_PROVIDER_L6=none"} {
		if !strings.Contains(got, want) {
			t.Errorf("English consent output lacks %q:\n%s", want, got)
		}
	}
}
