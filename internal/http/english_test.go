package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// TestEnglishServerResponses: on an English server the API answers in English
// — the LLM status (labels, notes, reasons) and a source's last error, even
// one an older version saved in Korean (oss-r4 U1).
func TestEnglishServerResponses(t *testing.T) {
	before := i18n.Current()
	i18n.SetLang(i18n.English)
	t.Cleanup(func() { i18n.SetLang(before) })
	t.Setenv("ATLAS_LLM_CLAUDE_BIN", "/usr/bin/false")
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{}, 1)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, nil)
	body, _ := json.Marshal(map[string]string{"path": codeRepo(t)})
	send(t, h, "POST", "/v1/workspaces/acme/sources", string(body), nil)
	ws, err := m.Open(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	// what an older version saved when the folder went away
	if _, err := ws.DB().Exec(`UPDATE sources SET last_error = ?`, "/x/gone-repo: 폴더가 없거나 git 저장소가 아니에요(git log: exit status 128: fatal: cannot change to '/x/gone-repo': No such file or directory)"); err != nil {
		t.Fatal(err)
	}
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:4720"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/v1/llm/status", "/v1/workspaces/acme/sources"} {
		rec := get(path)
		out := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, out)
		}
		if i := strings.IndexFunc(out, func(r rune) bool { return unicode.Is(unicode.Hangul, r) }); i >= 0 {
			// the claude CLI destination is stored as is (consent compares it)
			if !(path == "/v1/llm/status" && strings.Contains(out[max(0, i-60):i], `"destination":"Anthropic`)) {
				t.Errorf("%s: Korean at %q", path, out[max(0, i-60):min(len(out), i+60)])
			}
		}
	}
	// shown short, in English, without the local path or git's own error (oss-r4 B3)
	out := get("/v1/workspaces/acme/sources").Body.String()
	if !strings.Contains(out, `"lastError":"Folder not found or not a git repository"`) {
		t.Errorf("old Korean last_error not shown short in English: %s", out)
	}
	if strings.Contains(out, "/x/gone-repo") || strings.Contains(out, "exit status") {
		t.Errorf("path or git error shown: %s", out)
	}
}
