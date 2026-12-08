package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/history"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// Sync chains a history job after the snapshot job; the reads answer.
func TestHistoryAPI(t *testing.T) {
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{snapshot.JobKind: snapshot.JobHandler, history.JobKind: history.JobHandler}, 2)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, nil)
	body, _ := json.Marshal(map[string]string{"path": tempRepo(t)})
	send(t, h, "POST", "/v1/workspaces/acme/sources", string(body), nil)
	send(t, h, "POST", "/v1/workspaces/acme/sync", "", nil)
	deadline := time.Now().Add(15 * time.Second)
	for {
		var list struct{ Jobs []jobs.Job }
		send(t, h, "GET", "/v1/workspaces/acme/jobs", "", &list)
		// The snapshot job also chains an extract job (no handler here); wait for snapshot + history.
		sj, hj := jobOfKind(list.Jobs, snapshot.JobKind), jobOfKind(list.Jobs, history.JobKind)
		if sj != nil && hj != nil && sj.State == jobs.Done && hj.State == jobs.Done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("jobs not done: %+v", list.Jobs)
		}
		time.Sleep(50 * time.Millisecond)
	}
	var people struct{ People []history.Person }
	if code := send(t, h, "GET", "/v1/workspaces/acme/people", "", &people); code != http.StatusOK || len(people.People) != 1 || people.People[0].Commits != 1 {
		t.Errorf("people: %d %+v", code, people)
	}
	var hot struct{ Hotspots []history.Hotspot }
	if code := send(t, h, "GET", "/v1/workspaces/acme/hotspots?limit=5", "", &hot); code != http.StatusOK || len(hot.Hotspots) != 1 || hot.Hotspots[0].Path != "a.ts" {
		t.Errorf("hotspots: %d %+v", code, hot)
	}
	var owners struct{ Owners []history.PathOwners }
	if code := send(t, h, "GET", "/v1/workspaces/acme/owners?path=a.ts", "", &owners); code != http.StatusOK || len(owners.Owners) != 1 {
		t.Errorf("owners: %d %+v", code, owners)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/couplings?path=a.ts", "", nil); code != http.StatusOK {
		t.Errorf("couplings: %d", code)
	}
	for _, target := range []string{"/v1/workspaces/acme/owners", "/v1/workspaces/acme/couplings?path=a.ts&window=1y", "/v1/workspaces/acme/owners?path=a.ts&source=nope"} {
		if code := send(t, h, "GET", target, "", nil); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", target, code)
		}
	}
}
