package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func send(t *testing.T, h http.Handler, method, target, body string, into any) int {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "127.0.0.1:4720"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if into != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
			t.Fatalf("%s %s: %v: %s", method, target, err, rec.Body)
		}
	}
	return rec.Code
}

func tempRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.ts"), []byte("export const a = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

func TestWorkspaceAPI(t *testing.T) {
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{snapshot.JobKind: snapshot.JobHandler}, 2)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})

	var ws workspace.Info
	if code := send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, &ws); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	if code := send(t, h, "GET", "/v1/workspaces/nope/sources", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown workspace: %d", code)
	}
	repo := tempRepo(t)
	body, _ := json.Marshal(map[string]string{"kind": "git", "path": repo})
	if code := send(t, h, "POST", "/v1/workspaces/acme/sources", string(body), nil); code != http.StatusCreated {
		t.Fatalf("add source: %d", code)
	}
	if code := send(t, h, "POST", "/v1/workspaces/acme/sources", `{"path":"/definitely/not/here"}`, nil); code != http.StatusBadRequest {
		t.Errorf("bad path: %d", code)
	}
	var synced struct{ Jobs []jobs.Job }
	if code := send(t, h, "POST", "/v1/workspaces/"+ws.ID+"/sync", "", &synced); code != http.StatusAccepted || len(synced.Jobs) != 1 {
		t.Fatalf("sync: %d %+v", code, synced)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		var list struct{ Jobs []jobs.Job }
		send(t, h, "GET", "/v1/workspaces/acme/jobs", "", &list)
		// The snapshot job chains an extract job; wait for the snapshot job itself.
		if j := jobOfKind(list.Jobs, snapshot.JobKind); j != nil && j.State == jobs.Done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job not done: %+v", list.Jobs)
		}
		time.Sleep(50 * time.Millisecond)
	}
	var snaps struct{ Snapshots []snapshot.Info }
	if code := send(t, h, "GET", "/v1/workspaces/acme/snapshots", "", &snaps); code != http.StatusOK || len(snaps.Snapshots) != 1 || snaps.Snapshots[0].Files != 1 {
		t.Fatalf("snapshots: %d %+v", code, snaps)
	}
}

func jobOfKind(list []jobs.Job, kind string) *jobs.Job {
	for i := range list {
		if list[i].Kind == kind {
			return &list[i]
		}
	}
	return nil
}
