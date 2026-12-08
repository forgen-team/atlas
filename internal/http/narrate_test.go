package httpapi

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func TestNarrateAPI(t *testing.T) {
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
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{narrate.JobKind: narrate.JobHandler(nil)}, 1)
	defer m.Close()
	if _, err := m.Create(ctx, "acme"); err != nil {
		t.Fatal(err)
	}
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	var pv narrate.PreviewResult
	if code := send(t, h, "POST", "/v1/workspaces/acme/narrate/preview", `{"points":["L2","l4"]}`, &pv); code != http.StatusOK ||
		len(pv.Points) != 2 || pv.Provider != "none" || pv.Calls != 0 {
		t.Fatalf("preview: %d %+v", code, pv)
	}
	for _, bad := range []string{`{"points":["L6"]}`, `{"limit":-1}`, `x`} {
		if code := send(t, h, "POST", "/v1/workspaces/acme/narrate/preview", bad, nil); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}
	var queued struct{ Job jobs.Job }
	if code := send(t, h, "POST", "/v1/workspaces/acme/narrate", `{"points":["L2"],"limit":5}`, &queued); code != http.StatusAccepted || queued.Job.Kind != narrate.JobKind {
		t.Fatalf("narrate: %d %+v", code, queued)
	}
	ws, err := m.Open(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	done, err := ws.Jobs.Wait(ctx, []string{queued.Job.ID})
	if err != nil || done[0].State != jobs.Done {
		t.Fatalf("job %+v %v", done, err)
	}
	var runs struct{ Points []narrate.PointRuns }
	if code := send(t, h, "GET", "/v1/workspaces/acme/narrate/runs", "", &runs); code != http.StatusOK || len(runs.Points) != len(narrate.Points) {
		t.Fatalf("runs: %d %+v", code, runs)
	}
}
