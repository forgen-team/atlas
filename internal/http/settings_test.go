package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func TestLLMSettingsAndEgressAPI(t *testing.T) {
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
	// Sealed file instead of the real keychain.
	llmSecrets = func(*sql.DB) (*secrets.Store, error) {
		return &secrets.Store{DataDir: dir, Getenv: func(string) string { return "" }}, nil
	}
	t.Cleanup(func() { llmSecrets = secretStore })
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ATLAS_LLM_CLAUDE_BIN", filepath.Join(dir, "no-claude"))
	h := NewRouter(RouterDependencies{Store: app, Workspaces: m})
	base := "/v1/workspaces/" + info.ID

	var view llmSettingsView
	if code := send(t, h, "GET", base+"/settings/llm", "", &view); code != 200 || view.Provider != "none" || len(view.Points) != 13 || view.ConsentValid ||
		view.Points[8].Point != "L9" || view.Points[8].Label != "사용자 여정 설명" || view.Points[8].DefaultModel != "claude-sonnet-5-5" ||
		view.Points[9].Point != "L10" || view.Points[9].Label != "업무 영역 초안" ||
		view.Points[10].Point != "L11" || view.Points[10].Label != "시작점 고르기" || view.Points[10].DefaultModel != "claude-haiku-5-5" ||
		view.Points[11].Point != "L12" || view.Points[11].Label != "기능 설명" || view.Points[11].DefaultModel != "claude-sonnet-5-5" ||
		view.Points[12].Point != "L13" || view.Points[12].Label != "주간 릴리즈 노트" || view.Points[12].DefaultModel != "claude-sonnet-5-5" ||
		view.JourneyAutoLimit != 20 || view.JourneyRetryLimit != 3 {
		t.Fatalf("defaults: %d %+v", code, view)
	}
	// provider none: no point sends, whatever its switch says (oss-r6 N7)
	for _, p := range view.Points {
		if !p.Enabled || p.Sends {
			t.Errorf("default point %s: enabled %v sends %v", p.Point, p.Enabled, p.Sends)
		}
	}
	settingsRoundTrip(t, h, base)
	consentFlow(t, h, base)
	egressLogAPI(t, h, base)

	var status struct {
		Providers []struct{ Name string }  `json:"providers"`
		ClaudeCli struct{ Installed bool } `json:"claudeCli"`
	}
	wantProviders := 3 // claudecli, anthropic, none — the gateway is listed only in the witems build
	if egress.GatewayListed {
		wantProviders++
	}
	if code := send(t, h, "GET", "/v1/llm/status", "", &status); code != 200 || len(status.Providers) != wantProviders || status.ClaudeCli.Installed {
		t.Fatalf("status %d %+v", code, status)
	}
	envOverride(t, h, base)
	outputLanguageAPI(t, h, base)
	if code := send(t, h, "DELETE", base, "", nil); code != http.StatusNoContent {
		t.Fatalf("delete workspace: %d", code)
	}
	if code := send(t, h, "GET", base+"/settings/llm", "", nil); code != 404 {
		t.Fatalf("after delete: %d", code)
	}
}

func settingsRoundTrip(t *testing.T, h http.Handler, base string) {
	const key = "fake-llm-key-for-test-9876"
	body := `{"provider":"anthropic","points":[{"point":"L1","enabled":false},{"point":"L6","model":"claude-sonnet-5-5","enabled":true}],
		"maxCallsPerDay":10,"maxUsdPerDay":1.5,"deny":{"paths":[" hr/ ",""],"channels":["#hr"],"projectKeys":["PAY"]},"anthropicApiKey":"` + key + `"}`
	req := httptest.NewRequest("PUT", base+"/settings/llm", strings.NewReader(body))
	req.Host = "127.0.0.1:4720"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), key) || !strings.Contains(rec.Body.String(), `"hint":"…9876"`) {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	var v llmSettingsView
	send(t, h, "GET", base+"/settings/llm", "", &v)
	if v.Provider != "anthropic" || v.Points[0].Enabled || v.Points[5].Model != "claude-sonnet-5-5" || v.MaxCallsPerDay != 10 ||
		len(v.Deny.Paths) != 1 || v.Deny.Paths[0] != "hr/" || !v.AnthropicKey.Set || v.AnthropicKey.Source != "stored" {
		t.Fatalf("get after put: %+v", v)
	}
	if v.Points[0].Sends || !v.Points[5].Sends {
		t.Fatalf("sends after put: L1 %v L6 %v", v.Points[0].Sends, v.Points[5].Sends)
	}
	if code := send(t, h, "PUT", base+"/settings/llm", `{"provider":"openai"}`, nil); code != 400 {
		t.Fatalf("bad provider: %d", code)
	}
	journeyLimits(t, h, base)
}

// journeyAutoLimit / journeyRetryLimit: saved when sent, kept when left out,
// negative refused.
func journeyLimits(t *testing.T, h http.Handler, base string) {
	put := func(extra string) int {
		return send(t, h, "PUT", base+"/settings/llm", `{"provider":"anthropic","maxCallsPerDay":10,"maxUsdPerDay":1.5`+extra+`}`, nil)
	}
	if code := put(`,"journeyAutoLimit":5,"journeyRetryLimit":4,"points":[{"point":"L9","enabled":false}]`); code != 200 {
		t.Fatalf("put limits: %d", code)
	}
	var v llmSettingsView
	send(t, h, "GET", base+"/settings/llm", "", &v)
	if v.JourneyAutoLimit != 5 || v.JourneyRetryLimit != 4 || v.Points[8].Enabled || !v.Points[3].Enabled {
		t.Fatalf("limits after put: %+v", v)
	}
	if code := put(``); code != 200 {
		t.Fatalf("put without limits: %d", code)
	}
	send(t, h, "GET", base+"/settings/llm", "", &v)
	if v.JourneyAutoLimit != 5 || v.JourneyRetryLimit != 4 {
		t.Fatalf("limits not kept: %+v", v)
	}
	if code := put(`,"journeyAutoLimit":-1`); code != 400 {
		t.Fatalf("negative limit: %d", code)
	}
}

func consentFlow(t *testing.T, h http.Handler, base string) {
	var refused struct {
		Error   struct{ Code string } `json:"error"`
		Preview string                `json:"preview"`
	}
	if code := send(t, h, "POST", base+"/settings/llm/test", "", &refused); code != http.StatusConflict ||
		refused.Error.Code != "CONSENT_REQUIRED" || !strings.HasSuffix(refused.Preview, "/egress/preview") {
		t.Fatalf("test call without consent: %d %+v", code, refused)
	}
	var p struct {
		Provider     string `json:"provider"`
		ConsentValid bool   `json:"consentValid"`
	}
	if code := send(t, h, "POST", base+"/egress/preview", `{"point":"L6"}`, &p); code != 200 || p.Provider != "anthropic" || p.ConsentValid {
		t.Fatalf("preview %d %+v", code, p)
	}
	if code := send(t, h, "POST", base+"/egress/preview", `{"point":"L99"}`, nil); code != 400 {
		t.Fatalf("bad point: %d", code)
	}
	if code := send(t, h, "POST", base+"/egress/consent", `{"by":"me"}`, nil); code != http.StatusCreated {
		t.Fatalf("consent: %d", code)
	}
	var v llmSettingsView
	if send(t, h, "GET", base+"/settings/llm", "", &v); !v.ConsentValid || v.Consent.By != "me" {
		t.Fatalf("consent not shown: %+v", v.Consent)
	}
	if code := send(t, h, "DELETE", base+"/egress/consent", "", nil); code != http.StatusNoContent {
		t.Fatalf("revoke: %d", code)
	}
}

func egressLogAPI(t *testing.T, h http.Handler, base string) {
	var list struct {
		Rows []any `json:"rows"`
	}
	if code := send(t, h, "GET", base+"/egress?from=2026-11-01&to=2026-11-30", "", &list); code != 200 || list.Rows == nil {
		t.Fatalf("egress list %d %+v", code, list)
	}
	if code := send(t, h, "GET", base+"/egress?from=11/01", "", nil); code != 400 {
		t.Fatalf("bad date: %d", code)
	}
	req := httptest.NewRequest("GET", base+"/egress?format=csv", nil)
	req.Host = "127.0.0.1:4720"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv") || !strings.Contains(rec.Body.String(), "payload_sha256") {
		t.Fatalf("csv %d %s", rec.Code, rec.Body)
	}
}

// ATLAS_LLM_PROVIDER=none: the screen keeps the saved provider and says the
// variable turned AI off; /llm/status marks every provider unavailable;
// the test call sends nothing; a save is kept.
func envOverride(t *testing.T, h http.Handler, base string) {
	t.Setenv("ATLAS_LLM_PROVIDER", "none")
	defer t.Setenv("ATLAS_LLM_PROVIDER", "")
	var v llmSettingsView
	if code := send(t, h, "GET", base+"/settings/llm", "", &v); code != 200 || v.Provider != "anthropic" || v.EnvProvider != "none" ||
		v.ConsentValid || v.Destination != "" {
		t.Fatalf("view under env none: %d %+v", code, v)
	}
	for _, p := range v.Points {
		if p.Sends {
			t.Errorf("point %s sends under env none", p.Point)
		}
	}
	var status struct {
		EnvProvider string `json:"envProvider"`
		Providers   []struct {
			Name      string `json:"name"`
			Available bool   `json:"available"`
		} `json:"providers"`
	}
	if code := send(t, h, "GET", "/v1/llm/status", "", &status); code != 200 || status.EnvProvider != "none" {
		t.Fatalf("status %d %+v", code, status)
	}
	for _, p := range status.Providers {
		if p.Available != (p.Name == "none") {
			t.Errorf("status %+v", p)
		}
	}
	var refused struct {
		Error struct{ Code string } `json:"error"`
	}
	if code := send(t, h, "POST", base+"/settings/llm/test", "", &refused); code < 400 || refused.Error.Code == "" {
		t.Fatalf("test call under env none: %d %+v", code, refused)
	}
	if code := send(t, h, "PUT", base+"/settings/llm", `{"provider":"anthropic","maxCallsPerDay":11,"maxUsdPerDay":1.5}`, &v); code != 200 ||
		v.Provider != "anthropic" || v.MaxCallsPerDay != 11 || v.EnvProvider != "none" {
		t.Fatalf("save under env none: %d %+v", code, v)
	}
}

// A new workspace writes AI output in English; PUT changes it (omitted
// keeps it, an unknown language is refused); ATLAS_OUTPUT_LANG wins.
func outputLanguageAPI(t *testing.T, h http.Handler, base string) {
	var view llmSettingsView
	if code := send(t, h, "GET", base+"/settings/llm", "", &view); code != 200 || view.OutputLanguage != "en" || view.OutputLanguageSource != "stored" {
		t.Fatalf("new workspace language: %d %s %s", code, view.OutputLanguage, view.OutputLanguageSource)
	}
	put := func(extra string) (int, llmSettingsView) {
		var v llmSettingsView
		code := send(t, h, "PUT", base+"/settings/llm", `{"provider":"none","points":[],"maxCallsPerDay":10,"maxUsdPerDay":1,"deny":{}`+extra+`}`, &v)
		return code, v
	}
	if code, v := put(`,"outputLanguage":"ko"`); code != 200 || v.OutputLanguage != "ko" {
		t.Fatalf("put ko: %d %+v", code, v.OutputLanguage)
	}
	if code, v := put(""); code != 200 || v.OutputLanguage != "ko" {
		t.Fatalf("omitted must keep ko: %d %s", code, v.OutputLanguage)
	}
	if code, _ := put(`,"outputLanguage":"fr"`); code != http.StatusBadRequest {
		t.Fatalf("put fr: %d", code)
	}
	t.Setenv("ATLAS_OUTPUT_LANG", "en")
	if code := send(t, h, "GET", base+"/settings/llm", "", &view); code != 200 || view.OutputLanguage != "en" || view.OutputLanguageSource != "env" || view.EnvOutputLanguage != "en" || view.OutputLanguageSetting != "ko" {
		t.Fatalf("env: %d %+v", code, view)
	}
}
