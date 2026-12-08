package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func codeRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"package.json": `{"dependencies": {"fastify": "^5", "axios": "^1"}}`,
		"server.ts":    "export default async function routes(app) {\n  app.get('/items/:id', async () => ({}))\n}\n",
		"client.ts":    "import axios from 'axios'\nexport const getItem = (id: string) => axios.get(`/items/${id}`)\nexport const other = () => axios.get('/nowhere')\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

func TestCodeAPI(t *testing.T) {
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{snapshot.JobKind: snapshot.JobHandler, extract.JobKind: extract.JobHandler}, 2)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	if code := send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, nil); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	body, _ := json.Marshal(map[string]string{"path": codeRepo(t)})
	send(t, h, "POST", "/v1/workspaces/acme/sources", string(body), nil)
	send(t, h, "POST", "/v1/workspaces/acme/sync", "", nil)
	waitJob(t, h, extract.JobKind)

	var syms struct{ Symbols []extract.SymbolInfo }
	if code := send(t, h, "GET", "/v1/workspaces/acme/symbols?q=item", "", &syms); code != http.StatusOK || len(syms.Symbols) != 1 || syms.Symbols[0].SymbolPath != "client.ts#getItem" {
		t.Fatalf("symbols: %d %+v", code, syms)
	}
	var outline extract.Outline
	path := fmt.Sprintf("/v1/workspaces/acme/files/%d/outline", syms.Symbols[0].File.ID)
	if code := send(t, h, "GET", path, "", &outline); code != http.StatusOK || len(outline.Symbols) != 2 {
		t.Errorf("outline: %d %+v", code, outline)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/files/999999/outline", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown file: %d", code)
	}
	var routes struct{ Routes []extract.RouteInfo }
	if send(t, h, "GET", "/v1/workspaces/acme/routes", "", &routes); len(routes.Routes) != 1 || routes.Routes[0].Path != "/items/:id" || routes.Routes[0].Callers != 1 {
		t.Errorf("routes: %+v", routes)
	}
	var calls struct{ HTTPCalls []extract.HTTPCallInfo }
	if send(t, h, "GET", "/v1/workspaces/acme/http-calls?unmatched=1", "", &calls); len(calls.HTTPCalls) != 1 || calls.HTTPCalls[0].URL != "/nowhere" {
		t.Errorf("unmatched http calls: %+v", calls)
	}
	var unseen extract.UnseenList
	if send(t, h, "GET", "/v1/workspaces/acme/unseen", "", &unseen); unseen.Counts[extract.UnseenHTTPUnmatched] != 1 {
		t.Errorf("unseen: %+v", unseen)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/unseen?limit=x", "", nil); code != http.StatusBadRequest {
		t.Errorf("bad limit: %d", code)
	}
	var tables struct{ Tables []extract.TableInfo }
	if code := send(t, h, "GET", "/v1/workspaces/acme/tables", "", &tables); code != http.StatusOK || len(tables.Tables) != 0 {
		t.Errorf("tables: %d %+v", code, tables)
	}
}

func waitJob(t *testing.T, h http.Handler, kind string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var list struct{ Jobs []jobs.Job }
		send(t, h, "GET", "/v1/workspaces/acme/jobs", "", &list)
		if j := jobOfKind(list.Jobs, kind); j != nil && j.Terminal() {
			if j.State != jobs.Done {
				t.Fatalf("%s job failed: %s", kind, j.LastError)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s job not done: %+v", kind, list.Jobs)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
