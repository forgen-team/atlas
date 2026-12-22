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

// The change log of a workspace with no record is an empty list (and no
// week), and an unknown record is a 404.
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
	if code := send(t, h, "GET", "/v1/workspaces/acme/changes/weeks", "", &got); code != http.StatusOK || got["weeks"] == nil || len(got["weeks"]) != 0 {
		t.Fatalf("weeks: %d %v", code, got)
	}
	// a row recorded before renames and breaking changes were kept: the week
	// counts it, the old shape still reads
	ws, err := m.Open(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ws.DB().Exec(`INSERT INTO base_changes (id, source_id, repo, branch, kind, prev_commit, commit_sha, committed_at, snapshot_id,
		recorded_at, commit_count, diff_json) VALUES ('c1', 's1', 'shop', 'main', 'change', 'a1', 'b2', '2026-12-21T01:00:00Z', 'snap1',
		'2026-12-21T01:05:00Z', 3, '{"added":[{"id":"refund","name":"환불"}],"removed":[],"changed":[{"id":"order","name":"주문","files":["shop:a.ts"]}]}')`); err != nil {
		t.Fatal(err)
	}
	var weeks struct {
		Weeks []struct {
			Start, End                        string
			Changes, Added, Changed, Breaking int
			Missed, Unchecked                 int
			Highlights                        struct{ Added, Changed []string }
			Items                             []map[string]any
		}
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/changes/weeks", "", &weeks); code != http.StatusOK || len(weeks.Weeks) != 1 {
		t.Fatalf("weeks: %d %+v", code, weeks)
	}
	w := weeks.Weeks[0]
	if w.Start != "2026-12-21" || w.End != "2026-12-27" || w.Changes != 1 || w.Added != 1 || w.Changed != 1 || w.Breaking != 0 ||
		w.Highlights.Added[0] != "환불" || w.Highlights.Changed[0] != "주문" || w.Items[0]["id"] != "c1" {
		t.Fatalf("week: %+v", w)
	}
	var other struct {
		Weeks []any
		Repos []string
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/changes/weeks?repo=web", "", &other); code != http.StatusOK || len(other.Weeks) != 0 || len(other.Repos) != 1 || other.Repos[0] != "shop" {
		t.Fatalf("weeks of another repository: %d %+v", code, other)
	}
	// the week as release notes: the row's features, its repository; a week
	// without rows is a 404, a date that is not one a 400
	var note struct {
		Start, End, JudgedAt    string
		Commits                 int
		Repos                   []struct{ Repo, From, To string }
		Missed, Unchecked       []any
		Settled, Renamed        []any
		Added, Changed, Removed []struct {
			Key   string
			Repos []struct{ Repo, ChangeID string }
		}
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/changes/weeks/2026-12-23", "", &note); code != http.StatusOK {
		t.Fatalf("week note: %d", code)
	}
	if note.Start != "2026-12-21" || note.End != "2026-12-27" || note.Commits != 3 || len(note.Repos) != 1 || note.Repos[0].From != "a1" || note.Repos[0].To != "b2" ||
		len(note.Added) != 1 || note.Added[0].Key != "feature:refund" || len(note.Changed) != 1 || note.Changed[0].Repos[0].ChangeID != "c1" ||
		note.Missed == nil || note.Unchecked == nil || note.Settled == nil || note.Removed == nil || note.Renamed == nil {
		t.Fatalf("week note: %+v", note)
	}
	if w.Missed != 0 || w.Unchecked != 0 {
		t.Fatalf("week verdicts: %+v", w)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/changes/weeks/2026-12-14", "", nil); code != http.StatusNotFound {
		t.Fatalf("week without rows: %d", code)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/changes/weeks/last-week", "", nil); code != http.StatusBadRequest {
		t.Fatalf("not a date: %d", code)
	}
	var one map[string]any
	if code := send(t, h, "GET", "/v1/workspaces/acme/changes/c1", "", &one); code != http.StatusOK {
		t.Fatalf("old row: %d", code)
	}
	if f := one["features"].(map[string]any); len(f["breaking"].([]any)) != 0 || len(f["renamed"].([]any)) != 0 || one["breaking"] != float64(0) {
		t.Fatalf("old row features: %v", one)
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
