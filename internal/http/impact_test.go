package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// impactFixture: a.ts#f is called by b.ts#g (one source, latest extracted snapshot).
func impactFixture(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, q := range []string{
		`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'app', '{"path":"/nowhere"}')`,
		`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'c', '2026-01-01', '1', 'done')`,
		`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('N', '` + extract.Version + `', '2026-01-01', '{}')`,
		`INSERT INTO files (id, snapshot_id, path, content_hash) VALUES (1, 'N', 'src/a.ts', 'h1'), (2, 'N', 'src/b.ts', 'h2')`,
		`INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES
			(10, 1, 'function', 'f', 'src/a.ts#f', 1, 3, 1, 'x'), (20, 2, 'function', 'g', 'src/b.ts#g', 1, 3, 0, 'x')`,
		`INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty) VALUES ('g', 20, 2, 10, 1, 'call_resolved', 'static')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func TestImpactAPI(t *testing.T) {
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
	handlers := map[string]jobs.Handler{impact.JobKind: impact.JobHandler(func(*sql.DB) *egress.Client { return nil })}
	m := workspace.NewManager(dir, app, handlers, 1)
	defer m.Close()
	info, err := m.Create(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := m.Open(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	impactFixture(t, ws.DB())
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})

	var bad struct {
		Error struct{ Code, Message string }
	}
	if code := send(t, h, "POST", "/v1/workspaces/acme/impact", `{"kind":"diff"}`, &bad); code != http.StatusBadRequest ||
		bad.Error.Code != impact.CodeBadInput || bad.Error.Message != "diff 입력에는 source·base·head 가 필요해요" {
		t.Errorf("bad input: %d %+v", code, bad)
	}
	var run impact.Run
	if code := send(t, h, "POST", "/v1/workspaces/acme/impact", `{"kind":"symbols","targets":["src/a.ts#f"],"prediction":"b.ts"}`, &run); code != http.StatusAccepted || run.State != impact.StateQueued {
		t.Fatalf("start: %d %+v", code, run)
	}
	done := waitRun(t, h, run.ID)
	if done.Graph == nil || len(done.Graph.Nodes) != 1 || done.Graph.Nodes[0].Symbol != "src/b.ts#g" || done.Graph.Prediction == nil {
		t.Fatalf("run = %+v", done)
	}
	// No history in the fixture, so nothing changed together: coupled must
	// still be a list — `null` blanked the whole app (oss-r1 M2).
	raw := httptest.NewRequest("GET", "/v1/workspaces/acme/impact/runs/"+run.ID, nil)
	raw.Host = "127.0.0.1:4720"
	rawRec := httptest.NewRecorder()
	h.ServeHTTP(rawRec, raw)
	if body := rawRec.Body.String(); !strings.Contains(body, `"coupled":[]`) || strings.Contains(body, `":null`) {
		t.Errorf("run JSON has a null field (lists must be []): %s", body)
	}
	var list struct{ Runs []impact.RunListItem }
	if code := send(t, h, "GET", "/v1/workspaces/acme/impact/runs", "", &list); code != http.StatusOK || len(list.Runs) != 1 {
		t.Errorf("list: %d %+v", code, list)
	}
	req := httptest.NewRequest("GET", "/v1/workspaces/acme/impact/runs/"+run.ID+"/export?format=md", nil)
	req.Host = "127.0.0.1:4720"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") || !strings.Contains(rec.Body.String(), "src/b.ts#g") {
		t.Errorf("export: %d %s", rec.Code, rec.Body)
	}
	var again impact.Run
	if code := send(t, h, "POST", "/v1/workspaces/acme/impact/runs/"+run.ID+"/rerun", "", &again); code != http.StatusAccepted || again.ID == run.ID {
		t.Errorf("rerun: %d %+v", code, again)
	}
	waitRun(t, h, again.ID)
	if code := send(t, h, "GET", "/v1/workspaces/acme/impact/runs/NOPE", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown run: %d", code)
	}
}

func waitRun(t *testing.T, h http.Handler, id string) impact.Run {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var r impact.Run
		if code := send(t, h, "GET", "/v1/workspaces/acme/impact/runs/"+id, "", &r); code != http.StatusOK {
			t.Fatalf("get run: %d", code)
		}
		if r.State == impact.StateDone || r.State == impact.StateFailed {
			if r.State == impact.StateFailed {
				t.Fatalf("run failed: %s", r.Error)
			}
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s still %s", id, r.State)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
