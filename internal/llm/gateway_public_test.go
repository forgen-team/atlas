//go:build !witems

package llm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode"

	"github.com/forgen-team/atlas/internal/i18n"
)

// TestPublicBuildRefusesGateway: the public build has no gateway provider
// (it is not in "what goes out"), so a configuration naming it — whole or
// for one point — is refused with what to set instead, and nothing is sent
// (oss-r4 S25).
func TestPublicBuildRefusesGateway(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(srv.Close)
	for _, cfg := range []Config{
		{Provider: ProviderGateway, GatewayURL: srv.URL},
		{Provider: ProviderNone, PointProvider: map[Point]string{L6: ProviderGateway}, GatewayURL: srv.URL},
		FromEnv(func(k string) string {
			return map[string]string{"ATLAS_LLM_PROVIDER": "gateway", "CLAUDE_GATEWAY_URL": srv.URL}[k]
		}),
	} {
		if _, err := New(cfg); !errors.Is(err, ErrGatewayRefused) {
			t.Fatalf("%+v: err=%v", cfg.PointProvider, err)
		}
	}
	if _, err := (refused{}).complete(context.Background(), Request{}); !errors.Is(err, ErrGatewayRefused) {
		t.Fatalf("refused provider: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("sent %d requests", hits.Load())
	}
	defer i18n.SetLang(i18n.Current())
	i18n.SetLang(i18n.English)
	msg := ErrGatewayRefused.Error()
	if !strings.Contains(msg, "nothing was sent") || !strings.Contains(msg, "claudecli, anthropic or none") ||
		strings.IndexFunc(msg, func(r rune) bool { return unicode.Is(unicode.Hangul, r) }) >= 0 {
		t.Fatalf("message %q", msg)
	}
}
