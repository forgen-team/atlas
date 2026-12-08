//go:build !witems

package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// TestPublicBuildRefusesGatewayConsent: POST /egress/consent under
// ATLAS_LLM_PROVIDER=gateway in a build without the gateway answers 409 with
// the same words as the question API, and records nothing (oss-r4 S25).
func TestPublicBuildRefusesGatewayConsent(t *testing.T) {
	prev := i18n.Current()
	i18n.SetLang(i18n.English)
	t.Cleanup(func() { i18n.SetLang(prev) })
	ctx := context.Background()
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(ctx, migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, nil, 1)
	defer m.Close()
	info, err := m.Create(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATLAS_LLM_PROVIDER", "gateway")
	t.Setenv("CLAUDE_GATEWAY_URL", "http://127.0.0.1:1")
	h := NewRouter(RouterDependencies{Store: app, Workspaces: m})
	base := "/v1/workspaces/" + info.ID

	req := httptest.NewRequest("POST", base+"/egress/consent", strings.NewReader(`{"by":"me"}`))
	req.Host = "127.0.0.1:4720"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not part of this build, so nothing was sent") {
		t.Fatalf("consent under gateway: %d %s", rec.Code, rec.Body)
	}
	var v llmSettingsView
	if send(t, h, "GET", base+"/settings/llm", "", &v); v.Consent != nil || v.ConsentValid {
		t.Fatalf("consent recorded: %+v", v.Consent)
	}
}
