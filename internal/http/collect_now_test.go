package httpapi

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/collectnow"
	"github.com/forgen-team/atlas/internal/collector"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// TestCollectNowAPI: POST starts 지금 모으기 (409 while it runs), GET shows
// its stage; without an uploader nothing is sent (collect_now_witems_test.go
// has the Mac link).
func TestCollectNowAPI(t *testing.T) {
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
	m := workspace.NewManager(dir, app, nil, 1)
	defer m.Close()
	if _, err := m.Create(ctx, "acme"); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	var stages []string
	runner := &collectnow.Runner{Collect: func(_ context.Context, _ *workspace.Workspace, stage func(string)) error {
		<-gate
		stage(collector.StageAnalyze)
		stages = append(stages, collector.StageAnalyze)
		return nil
	}}
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m, CollectNow: runner})
	base := "/v1/workspaces/acme/collect/now"

	var got struct{ Run *collectnow.Run }
	if code := send(t, h, "GET", base, "", &got); code != http.StatusOK || got.Run != nil {
		t.Fatalf("before: %d %+v", code, got.Run)
	}
	if code := send(t, h, "POST", base, "", &got); code != http.StatusAccepted || got.Run == nil || got.Run.State != "collect" || got.Run.Upload {
		t.Fatalf("start: %d %+v", code, got.Run)
	}
	if code := send(t, h, "POST", base, "", nil); code != http.StatusConflict {
		t.Fatalf("second start while running: %d", code)
	}
	close(gate)
	runner.Wait()
	if code := send(t, h, "GET", base, "", &got); code != http.StatusOK || got.Run.State != "done" || got.Run.EndedAt == "" || len(stages) != 1 {
		t.Fatalf("after: %d %+v %v", code, got.Run, stages)
	}
}
