//go:build !witems

package httpapi

import (
	"net/http"
	"testing"

	"github.com/forgen-team/atlas/internal/collectnow"
)

// TestPublicBuildHasNoWitemsRoutes: without the witems tag the standalone
// router (as main builds it) has neither the Witems link nor the paths the
// Witems app serves to the Mac.
func TestPublicBuildHasNoWitemsRoutes(t *testing.T) {
	m := todayManager(t)
	todayWorkspace(t, m, "acme")
	ui := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) })
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m, CollectNow: &collectnow.Runner{}, UI: ui})
	for _, c := range []struct{ method, path string }{
		{"GET", "/v1/witems-link"},
		{"POST", "/v1/witems-link/disconnect"},
		{"PUT", "/v1/witems-link/hint"},
		{"POST", "/v1/collect/full"},
		{"GET", "/v1/collect/requests"},
		{"GET", "/v1/import/full"},
		{"GET", "/v1/collection"},
		{"POST", "/v1/collector-token"},
		{"GET", "/v1/workspaces/acme/publish/full"},
		{"POST", "/v1/workspaces/acme/publish/full"},
		{"PUT", "/v1/workspaces/acme/collect/paused"},
	} {
		if code := send(t, h, c.method, c.path, "{}", nil); code != http.StatusNotFound {
			t.Errorf("%s %s: %d, want 404", c.method, c.path, code)
		}
	}
	// Even a handler given as Import is not mounted: the paths are in import_witems.go.
	withImport := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m,
		Import: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })})
	for _, p := range []string{"/v1/collect/full", "/v1/import/full", "/v1/collector-token", "/v1/collection"} {
		if code := send(t, withImport, "GET", p, "", nil); code != http.StatusNotFound {
			t.Errorf("GET %s with Import: %d, want 404", p, code)
		}
	}
	// 지금 모으기 itself stays: it collects and analyses without sending.
	if code := send(t, h, "GET", "/v1/workspaces/acme/collect/now", "", nil); code != http.StatusOK {
		t.Errorf("GET collect/now: %d", code)
	}
	var cards []TodayCard
	if code := send(t, h, "GET", "/v1/today-cards?detail=1", "", &cards); code != http.StatusOK {
		t.Fatalf("today: %d", code)
	}
	for _, c := range cards {
		if c.ID == "witems-link" {
			t.Fatalf("Witems hint in a build without the tag: %+v", c)
		}
	}
}
