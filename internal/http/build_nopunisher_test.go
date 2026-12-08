//go:build !punisher

package httpapi

import (
	"net/http"
	"testing"
)

// TestPublicBuildHasNoExportRoutes: without the punisher tag there is no
// card export (send to punisher, json/csv copy, its settings).
func TestPublicBuildHasNoExportRoutes(t *testing.T) {
	m := todayManager(t)
	todayWorkspace(t, m, "acme")
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	for _, c := range []struct{ method, path string }{
		{"POST", "/v1/workspaces/acme/export/punisher"},
		{"GET", "/v1/workspaces/acme/export/cards?format=json"},
		{"GET", "/v1/workspaces/acme/export/cards?to=punisher"},
		{"GET", "/v1/workspaces/acme/export/settings"},
		{"PUT", "/v1/workspaces/acme/export/settings"},
		{"POST", "/v1/workspaces/acme/cards/x/export"},
	} {
		if code := send(t, h, c.method, c.path, "{}", nil); code != http.StatusNotFound {
			t.Errorf("%s %s: %d, want 404", c.method, c.path, code)
		}
	}
}
