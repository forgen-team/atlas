package httpapi

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/policy"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func TestPolicyCandidateAPI(t *testing.T) {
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
	info, err := m.Create(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := m.Open(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	db := ws.DB()
	src, snap := id.New(), id.New()
	content := "export function cancel(m: number) {\n  if (m < 30) throw new BadRequestException('주문 30분 전까지만 취소할 수 있습니다')\n}\n"
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'git', 'app', '{}')`, []any{src, ws.ID}},
		{`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, 'c1', ?, 't', 'done')`, []any{snap, src, id.Now()}},
		{`INSERT INTO file_blobs (content_hash, content) VALUES ('h1', ?)`, []any{content}},
		{`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (1, ?, 'src/reservation/cancel.ts', 'typescript', 3, 'h1')`, []any{snap}},
		{`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (1, 'function', 'cancel', 'src/reservation/cancel.ts#cancel', 1, 3, '')`, nil},
	} {
		if _, err := db.Exec(q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := policy.Run(ctx, db, ws.ID, policy.Options{}); err != nil {
		t.Fatal(err)
	}
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	var list struct{ Candidates []policy.Candidate }
	if code := send(t, h, "GET", "/v1/workspaces/acme/policy-candidates?limit=10&min_score=1", "", &list); code != http.StatusOK || len(list.Candidates) != 1 {
		t.Fatalf("list: %d %+v", code, list)
	}
	var d policy.Detail
	if code := send(t, h, "GET", "/v1/workspaces/acme/policy-candidates/"+list.Candidates[0].ID, "", &d); code != http.StatusOK ||
		d.Card == nil || d.Card.Grade != "code" || len(d.Candidate.Signals) == 0 || len(d.Links) != 1 {
		t.Fatalf("detail: %d %+v", code, d)
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/policy-candidates?min_score=99", "", &list); code != http.StatusOK || len(list.Candidates) != 0 {
		t.Errorf("min_score filter: %d %d", code, len(list.Candidates))
	}
	for _, bad := range []string{"limit=0", "min_score=x", "kind=foo"} {
		if code := send(t, h, "GET", "/v1/workspaces/acme/policy-candidates?"+bad, "", nil); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", bad, code)
		}
	}
	if code := send(t, h, "GET", "/v1/workspaces/acme/policy-candidates/nope", "", nil); code != http.StatusNotFound {
		t.Errorf("missing candidate: %d", code)
	}
}
