//go:build punisher

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func TestExportAPI(t *testing.T) {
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
	ws, err := m.Open(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	mk := func(title string, confirm bool) string {
		ev := evidence.Evidence{WorkspaceID: ws.ID, Kind: evidence.KindDocSection, Quote: "세션은 30분 후 만료", Anchor: evidence.Anchor{ContentVersion: "1"}}
		if err := evidence.Save(ctx, ws.DB(), &ev); err != nil {
			t.Fatal(err)
		}
		c, err := cards.Create(ctx, ws.DB(), cards.NewCard{WorkspaceID: ws.ID, Kind: "policy", Title: title, Origin: "extracted",
			Claims: []cards.NewClaim{{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{ev.ID}}}})
		if err != nil {
			t.Fatal(err)
		}
		if confirm {
			if _, err := cards.Review(ctx, ws.DB(), c.Card.Claims[0].ID, cards.VerdictConfirmed, ""); err != nil {
				t.Fatal(err)
			}
		}
		return c.Card.ID
	}
	confirmed, draft := mk("세션 만료", true), mk("미확인 규칙", false)
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	base := "/v1/workspaces/acme"

	if code := send(t, h, "POST", base+"/export/punisher", "", nil); code != http.StatusConflict {
		t.Fatalf("no target: %d", code)
	}
	req := httptest.NewRequest("GET", base+"/export/cards?format=csv", nil)
	req.Host = "127.0.0.1:4720"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv") ||
		!strings.Contains(rec.Body.String(), "atlas:"+confirmed) || strings.Contains(rec.Body.String(), draft) {
		t.Fatalf("csv: %d %s %q", rec.Code, rec.Header(), rec.Body.String())
	}
	if code := send(t, h, "GET", base+"/export/cards?format=xml", "", nil); code != http.StatusBadRequest {
		t.Fatalf("bad format: %d", code)
	}

	var posts atomic.Int32
	punisher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "p-" + body["externalId"].(string)})
	}))
	defer punisher.Close()
	if code := send(t, h, "PUT", base+"/export/settings", `{"punisherUrl":"javascript:x"}`, nil); code != http.StatusBadRequest {
		t.Fatalf("bad url: %d", code)
	}
	var settings exportSettings
	if code := send(t, h, "PUT", base+"/export/settings", `{"punisherUrl":"`+punisher.URL+`"}`, &settings); code != http.StatusOK || settings.PunisherURL != punisher.URL {
		t.Fatalf("settings: %d %+v", code, settings)
	}
	var sent struct{ RemoteID string }
	if code := send(t, h, "POST", base+"/cards/"+confirmed+"/export", "", &sent); code != http.StatusOK || sent.RemoteID != "p-atlas:"+confirmed {
		t.Fatalf("export one: %d %+v", code, sent)
	}
	if code := send(t, h, "POST", base+"/cards/"+draft+"/export", "", nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("unconfirmed card: %d", code)
	}
	if code := send(t, h, "POST", base+"/cards/nope/export", "", nil); code != http.StatusNotFound {
		t.Fatalf("missing card: %d", code)
	}
	var res struct{ Sent, Unchanged int }
	if code := send(t, h, "POST", base+"/export/punisher", "", &res); code != http.StatusOK || res.Sent != 0 || res.Unchanged != 1 || posts.Load() != 1 {
		t.Fatalf("export all: %d %+v posts=%d", code, res, posts.Load())
	}
}
