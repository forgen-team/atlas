package connector_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/store"
	wsmig "github.com/forgen-team/atlas/migrations/workspace"
)

func openWS(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(context.Background(), wsmig.Files); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st.DB()
}

// fake pulls two pages; page two re-sends item 1 with a new body.
type fake struct{}

func (fake) Test(context.Context) (connector.Scope, error) {
	return connector.Scope{Account: "me"}, nil
}
func (fake) Pull(_ context.Context, cursor string) (connector.Batch, string, error) {
	switch cursor {
	case "":
		return connector.Batch{Items: []connector.Item{
			{Kind: "issue", ExternalID: "A-1", Title: "결제 상한", Body: "token=sk_" + "live_abcdefghijklmnopqrstuvwx"},
			{Kind: "issue", ExternalID: "A-2", Title: "two", Body: "본문"},
		}}, "p2", nil
	case "p2":
		return connector.Batch{Items: []connector.Item{{Kind: "issue", ExternalID: "A-1", Title: "결제 상한", Body: "바뀐 본문"}}, Done: true}, "done", nil
	}
	return connector.Batch{Done: true}, cursor, nil
}

func TestRunStoresMaskedIncrementally(t *testing.T) {
	connector.Register("jira", func(connector.Source, string) (connector.Connector, error) { return fake{}, nil })
	ctx := context.Background()
	db := openWS(t)
	src, err := connector.AddSource(ctx, db, "ws", "jira", "test", map[string]string{"site": "x"}, "")
	if err != nil {
		t.Fatal(err)
	}
	res, err := connector.Run(ctx, db, src.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Inserted != 2 || res.Updated != 1 || res.Redactions < 1 {
		t.Fatalf("result = %+v", res)
	}
	var body, cursor string
	if err := db.QueryRow(`SELECT body FROM raw_items WHERE external_id='A-1'`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if body != "바뀐 본문" {
		t.Fatalf("body = %q", body)
	}
	if err := db.QueryRow(`SELECT cursor FROM sources WHERE id=?`, src.ID).Scan(&cursor); err != nil || cursor != "done" {
		t.Fatalf("cursor = %q, %v", cursor, err)
	}
	// FTS follows updates: the old body is gone, the new one is found.
	for q, want := range map[string]int{`"바뀐 본문"`: 1, `"sk_live"`: 0} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM raw_items_fts WHERE raw_items_fts MATCH ?`, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("fts %s = %d, want %d", q, n, want)
		}
	}
	// Second run from the stored cursor changes nothing.
	res, err = connector.Run(ctx, db, src.ID, nil)
	if err != nil || res.Inserted+res.Updated != 0 {
		t.Fatalf("rerun = %+v, %v", res, err)
	}
}

func TestRunRecordsError(t *testing.T) {
	connector.Register("slack", func(connector.Source, string) (connector.Connector, error) { return failing{}, nil })
	ctx := context.Background()
	db := openWS(t)
	src, err := connector.AddSource(ctx, db, "ws", "slack", "s", map[string]any{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := connector.Run(ctx, db, src.ID, nil); err == nil {
		t.Fatal("want error")
	}
	var last sql.NullString
	if err := db.QueryRow(`SELECT last_error FROM sources WHERE id=?`, src.ID).Scan(&last); err != nil || !last.Valid {
		t.Fatalf("last_error = %v, %v", last, err)
	}
}

type failing struct{}

func (failing) Test(context.Context) (connector.Scope, error) { return connector.Scope{}, nil }
func (failing) Pull(context.Context, string) (connector.Batch, string, error) {
	return connector.Batch{}, "", fmt.Errorf("429 too many requests")
}

func TestListAllShowsStatusForEveryKind(t *testing.T) {
	ctx := context.Background()
	db := openWS(t)
	if _, err := db.Exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('g1','ws','git','repo','{"path":"/r","origin":"o"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('s1','g1','abc','2026-11-25T00:00:00.000Z','1','done')`); err != nil {
		t.Fatal(err)
	}
	ext, err := connector.AddSource(ctx, db, "ws", "jira", "j", map[string]string{"site": "x"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE sources SET cursor='c', last_error='429' WHERE id=?`, ext.ID); err != nil {
		t.Fatal(err)
	}
	list, err := connector.ListAll(ctx, db)
	if err != nil || len(list) != 2 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	g, j := list[0], list[1]
	if g.Kind != "git" || g.Path != "/r" || g.LastOkAt == nil || *g.LastOkAt != "2026-11-25T00:00:00.000Z" {
		t.Errorf("git row = %+v", g)
	}
	if j.Kind != "jira" || j.Cursor == nil || *j.Cursor != "c" || j.LastError == nil || j.LastOkAt != nil {
		t.Errorf("jira row = %+v", j)
	}
}
