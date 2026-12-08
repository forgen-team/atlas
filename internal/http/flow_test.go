package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// Sync → extract → graph, then the flow reads answer from the same data.
func TestFlowAPI(t *testing.T) {
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{snapshot.JobKind: snapshot.JobHandler, extract.JobKind: extract.JobHandler,
		graph.JobKind: graph.JobHandler}, 2)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, nil)
	body, _ := json.Marshal(map[string]string{"path": codeRepo(t)})
	send(t, h, "POST", "/v1/workspaces/acme/sources", string(body), nil)
	send(t, h, "POST", "/v1/workspaces/acme/sync", "", nil)
	waitJob(t, h, graph.JobKind)

	var sys flow.System
	if code := send(t, h, "GET", "/v1/workspaces/acme/flow/system", "", &sys); code != http.StatusOK || sys.Totals.Routes != 1 || sys.Totals.HTTP != 1 {
		t.Fatalf("system: %d %+v", code, sys)
	}
	var routeTrace string
	for _, n := range sys.Nodes {
		if n.Routes == 1 && len(n.Items) == 1 {
			routeTrace = n.Items[0].Trace
		}
	}
	q, err := url.ParseQuery(routeTrace)
	if err != nil || q.Get("route") == "" {
		t.Fatalf("route item trace %q: %v", routeTrace, err)
	}
	var tr flow.Trace
	if code := send(t, h, "GET", "/v1/workspaces/acme/flow/trace?depth=2&"+q.Encode(), "", &tr); code != http.StatusOK || tr.Kind != "route" ||
		len(tr.Steps) == 0 || len(tr.Callers) != 1 || tr.Depth != 2 {
		t.Errorf("trace: %d %+v", code, tr)
	}
	var found struct{ Hits []flow.Hit }
	if code := send(t, h, "GET", "/v1/workspaces/acme/flow/search?q=items", "", &found); code != http.StatusOK || len(found.Hits) != 1 {
		t.Errorf("search: %d %+v", code, found)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/flow/trace", "", nil); code != http.StatusBadRequest {
		t.Errorf("trace without input: %d", code)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/flow/trace?file=acme:nope.ts", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown file: %d", code)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/flow/areas/nope", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown area: %d", code)
	}
	var erd flow.ERD
	if code := send(t, h, "GET", "/v1/workspaces/acme/flow/erd?scope=system", "", &erd); code != http.StatusOK || erd.Totals.APIs != 1 ||
		erd.Scope != "system" || len(erd.Lanes) == 0 || len(erd.Boxes) == 0 {
		t.Errorf("erd: %d %+v", code, erd)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/flow/erd?noise=1", "", &erd); code != http.StatusOK || erd.Totals.HiddenFiles != 0 {
		t.Errorf("erd with noise: %d %+v", code, erd.Totals)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/flow/erd?scope=bad", "", nil); code != http.StatusBadRequest {
		t.Errorf("bad scope: %d", code)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/flow/erd?scope=area:nope", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown area scope: %d", code)
	}
}
