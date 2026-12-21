package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// While the code index is built again (a restart, a swapped-in copy) the
// feature list answers at once with the last one — from memory, or from the
// file after a restart — and answers fresh once the build is done.
func TestFeatureListAnswersLastWhileBuilding(t *testing.T) {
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
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{}, 1)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, nil)
	ws, err := m.Open(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	get := func() *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/v1/workspaces/acme/features", nil)
		req.Host = "127.0.0.1:4720"
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("features: %d %s", rec.Code, rec.Body)
		}
		return rec
	}
	fresh := get()
	if fresh.Header().Get("X-Atlas-Stale") != "" {
		t.Fatal("the first list must be built, not kept")
	}
	kept, err := os.ReadFile(featureListFile(m, ws.ID))
	if err != nil || string(kept) != fresh.Body.String() {
		t.Fatalf("the answered list is kept on disk: %v", err)
	}

	waitBuilt := func() {
		t.Helper()
		for start := time.Now(); time.Since(start) < 10*time.Second; time.Sleep(10 * time.Millisecond) {
			if ok, _ := flow.Ready(ctx, ws.DB()); ok {
				return
			}
		}
		t.Fatal("the index was not built behind the kept answer")
	}
	// a build under way (the warm-up) with the index already built: the kept
	// list answers, not a second build of the list
	lastFeatures.Lock()
	lastFeatures.building[ws.ID] = true
	lastFeatures.Unlock()
	if r := get(); r.Header().Get("X-Atlas-Stale") != "1" {
		t.Fatal("while the list is built, the kept list answers")
	}
	lastFeatures.Lock()
	delete(lastFeatures.building, ws.ID)
	lastFeatures.Unlock()
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) { // a build that request started
		lastFeatures.Lock()
		idle := !lastFeatures.building[ws.ID]
		lastFeatures.Unlock()
		if idle {
			break
		}
		if time.Since(start) > 10*time.Second {
			t.Fatal("the list build did not end")
		}
	}

	// the warm-up keeps the list it builds, so the first restart has one
	if err := os.Remove(featureListFile(m, ws.ID)); err != nil {
		t.Fatal(err)
	}
	if err := BuildFeatureList(ctx, m, ws); err != nil {
		t.Fatal(err)
	}
	if kept, err := os.ReadFile(featureListFile(m, ws.ID)); err != nil || string(kept) != fresh.Body.String() {
		t.Fatalf("the warm-up keeps the list: %v", err)
	}

	for _, restart := range []bool{false, true} {
		flow.Forget(ws.DB()) // the index is gone, as after a swap or a restart
		if restart {
			lastFeatures.Lock()
			delete(lastFeatures.byWS, ws.ID)
			lastFeatures.Unlock()
		}
		stale := get()
		if stale.Header().Get("X-Atlas-Stale") != "1" || stale.Body.String() != fresh.Body.String() {
			t.Fatalf("restart=%v: while building, the last list answers (stale=%q)", restart, stale.Header().Get("X-Atlas-Stale"))
		}
		waitBuilt()
		if again := get(); again.Header().Get("X-Atlas-Stale") != "" {
			t.Fatalf("restart=%v: once built, the list answers fresh", restart)
		}
	}
}
