package ask

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestSymbolsRankBeforeCut: when more symbols name a concept than a search
// reads, the ones naming more concepts (in their name, then their file's
// path) are read first — a cut by insertion order drops the file that
// names every word of the question (merge-duplicate-patients.ts).
func TestSymbolsRankBeforeCut(t *testing.T) {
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
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'be', '{}')`)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`)
	exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (1, 'N', 'src/patients/list.ts', 'ts', 10, 'h1')`)
	exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (2, 'N', 'scripts/tools/merge-duplicate-patients.ts', 'ts', 10, 'h2')`)
	exec(`INSERT INTO file_blobs (content_hash, content) VALUES ('h1', 'export function getPatient() {\n  return 1\n}\n'), ('h2', 'export function findDuplicatePatients() {\n  return merge()\n}\n')`)
	for i := range likeRows + 10 {
		exec(`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (1, 'function', ?, ?, 1, 2, 'x')`, "getPatient"+strings.Repeat("x", i%7)+string(rune('a'+i%26)), "p#"+string(rune('a'+i%26)))
	}
	exec(`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (2, 'function', 'findDuplicatePatients', 'scripts/tools/merge-duplicate-patients.ts#findDuplicatePatients', 1, 2, 'x')`)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	s := searcher{db: db, snapshots: []string{"N"}, concepts: []Concept{
		{Key: "patient", Terms: []string{"patient"}, Ident: true},
		{Key: "merge", Terms: []string{"merge"}, Ident: true},
	}}
	items, err := s.symbols(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(items, func(it Item) bool { return strings.Contains(it.Evidence.Locator.Path, "merge-duplicate") }) {
		t.Errorf("merge-duplicate-patients.ts not read: %d items", len(items))
	}
}
