package impactask

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestTableAt: a span over a table's definition in a schema file names the
// table (the change), not the file all the schema's tables share; a span
// with no definition, or with no lines, names none.
func TestTableAt(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	for _, q := range []string{
		`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'shop', '{}')`,
		`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`,
		`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (1, 'N', 'src/schema.ts', 'typescript', 90, 'h')`,
		`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, 'orders', '[]', 10)`,
		`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (1, 'order_items', '[]', 40)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, c := range []struct {
		start, end int
		want       string
	}{
		{38, 55, "order_items"},
		{5, 45, "orders"},
		{20, 30, ""},
		{0, 0, ""},
	} {
		got, err := tableAt(ctx, db, evidence.Locator{SnapshotID: "N", Path: "src/schema.ts", StartLine: c.start, EndLine: c.end})
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%d-%d: got %q, want %q", c.start, c.end, got, c.want)
		}
	}
}
