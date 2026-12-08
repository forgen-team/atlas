package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/audit"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func auditServer(t *testing.T) http.Handler {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	if err := app.Migrate(ctx, migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{audit.JobKind: audit.JobHandler(audit.DefaultDeps())}, 1)
	t.Cleanup(func() {
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := m.Create(ctx, "acme"); err != nil {
		t.Fatal(err)
	}
	return NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
}

func TestAuditRunAndSettings(t *testing.T) {
	h := auditServer(t)
	rec := raw(t, h, http.MethodPost, "/v1/workspaces/acme/audit", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}
	var run audit.Run
	if err := json.Unmarshal(rec.Body.Bytes(), &run); err != nil || run.State != audit.StateQueued {
		t.Fatalf("run = %+v %v", run, err)
	}
	// An empty workspace: the job finishes with every metric "자료 없음".
	var list struct{ Runs []audit.Run }
	for deadline := time.Now().Add(10 * time.Second); ; {
		rec = raw(t, h, http.MethodGet, "/v1/workspaces/acme/audit/runs", "")
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Runs) != 1 {
			t.Fatalf("runs = %s %v", rec.Body, err)
		}
		if list.Runs[0].State == audit.StateDone || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	r := list.Runs[0]
	if r.State != audit.StateDone || r.Report == nil || len(r.Report.Metrics) == 0 {
		t.Fatalf("run = %+v", r)
	}
	for _, m := range r.Report.Metrics {
		if m.Status != audit.StatusNoData {
			t.Errorf("%s = %s", m.Key, m.Status)
		}
	}

	if rec = raw(t, h, http.MethodGet, "/v1/workspaces/acme/audit/settings", ""); rec.Body.String() != "{\"daily\":true}\n" {
		t.Fatalf("settings = %s", rec.Body)
	}
	if rec = raw(t, h, http.MethodPut, "/v1/workspaces/acme/audit/settings", `{"daily":false}`); rec.Code != http.StatusOK {
		t.Fatalf("put = %d %s", rec.Code, rec.Body)
	}
	if rec = raw(t, h, http.MethodGet, "/v1/workspaces/acme/audit/settings", ""); rec.Body.String() != "{\"daily\":false}\n" {
		t.Fatalf("settings after off = %s", rec.Body)
	}
	if rec = raw(t, h, http.MethodPut, "/v1/workspaces/acme/audit/settings", `{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("put without daily = %d", rec.Code)
	}
}
