package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// Before any grouping: the list has no groups, and edits name no group.
func TestFeatureGroupsBeforeGrouping(t *testing.T) {
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{}, 1)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, nil)

	var got struct {
		Groups    []any  `json:"groups"`
		GroupedAt string `json:"groupedAt"`
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/features", "", &got); code != http.StatusOK || len(got.Groups) != 0 || got.GroupedAt != "" {
		t.Fatalf("features: %d %+v", code, got)
	}
	if code := send(t, h, "PATCH", "/v1/workspaces/acme/features/groups/g1", `{"name":"주문"}`, nil); code != http.StatusNotFound {
		t.Errorf("rename unknown group: %d", code)
	}
	if code := send(t, h, "PUT", "/v1/workspaces/acme/features/order/group", `{"group":"g1"}`, nil); code != http.StatusNotFound {
		t.Errorf("move unknown feature: %d", code)
	}
	if code := send(t, h, "PATCH", "/v1/workspaces/acme/features/groups/g1", `{`, nil); code != http.StatusBadRequest {
		t.Errorf("bad body: %d", code)
	}
}

// The feature map of a workspace with nothing collected: no groups, no lines, empty lists (not null).
func TestFeatureMapEmpty(t *testing.T) {
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{}, 1)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, nil)
	var got map[string][]any
	if code := send(t, h, "GET", "/v1/workspaces/acme/feature-map", "", &got); code != http.StatusOK {
		t.Fatalf("feature map: %d", code)
	}
	for _, k := range []string{"groups", "links", "shared"} {
		if got[k] == nil || len(got[k]) != 0 {
			t.Errorf("%s = %v, want []", k, got[k])
		}
	}
}

// The change log of a workspace with no record is an empty list, and an
// unknown record is a 404.
func TestChangesEmpty(t *testing.T) {
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{}, 1)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, nil)
	var got map[string][]any
	if code := send(t, h, "GET", "/v1/workspaces/acme/changes", "", &got); code != http.StatusOK || got["items"] == nil || len(got["items"]) != 0 {
		t.Fatalf("changes: %d %v", code, got)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/changes/nope", "", nil); code != http.StatusNotFound {
		t.Fatalf("unknown change: %d", code)
	}
}

// The Mac's own screen picks a git source's base branch: the branches of the
// folder, then the base saved on the source (and shown in the source list).
func TestSourceBase(t *testing.T) {
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, map[string]jobs.Handler{}, 1)
	defer m.Close()
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	send(t, h, "POST", "/v1/workspaces", `{"name":"acme"}`, nil)
	repo := tempRepo(t)
	if out, err := exec.Command("git", "-C", repo, "branch", "develop").CombinedOutput(); err != nil {
		t.Fatalf("branch: %v %s", err, out)
	}
	body, _ := json.Marshal(map[string]string{"kind": "git", "path": repo})
	var src struct{ ID string }
	if code := send(t, h, "POST", "/v1/workspaces/acme/sources", string(body), &src); code != http.StatusCreated || src.ID == "" {
		t.Fatalf("add source: %d %+v", code, src)
	}
	base := "/v1/workspaces/acme/sources/" + src.ID
	var br struct {
		Branches []string
		Base     string
	}
	if code := send(t, h, "GET", base+"/branches", "", &br); code != http.StatusOK || !slices.Contains(br.Branches, "develop") || br.Base != "" {
		t.Fatalf("branches: %d %+v", code, br)
	}
	if code := send(t, h, "PUT", base+"/base", `{"base":"origin/develop"}`, nil); code != http.StatusOK {
		t.Fatalf("set base: %d", code)
	}
	var list struct{ Sources []struct{ ID, Base string } }
	send(t, h, "GET", "/v1/workspaces/acme/sources", "", &list)
	if len(list.Sources) != 1 || list.Sources[0].Base != "develop" {
		t.Fatalf("sources: %+v", list.Sources)
	}
	if code := send(t, h, "PUT", base+"/base", `{"base":"-x"}`, nil); code != http.StatusBadRequest {
		t.Errorf("option-like base: %d", code)
	}
	if code := send(t, h, "PUT", "/v1/workspaces/acme/sources/nope/base", `{"base":"main"}`, nil); code != http.StatusNotFound {
		t.Errorf("unknown source: %d", code)
	}
	if code := send(t, h, "PUT", base+"/base", `{"base":""}`, nil); code != http.StatusOK {
		t.Fatalf("clear base: %d", code)
	}
	var cleared struct{ Sources []struct{ ID, Base string } }
	send(t, h, "GET", "/v1/workspaces/acme/sources", "", &cleared)
	if len(cleared.Sources) != 1 || cleared.Sources[0].Base != "" {
		t.Fatalf("cleared: %+v", cleared.Sources)
	}
}
