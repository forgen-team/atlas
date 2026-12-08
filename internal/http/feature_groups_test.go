package httpapi

import (
	"context"
	"net/http"
	"path/filepath"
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
