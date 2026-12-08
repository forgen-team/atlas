package store

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/forgen-team/atlas/migrations"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func openTemp(t *testing.T) *SQLiteStore {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "sub", "atlas.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func scalar(t *testing.T, s *SQLiteStore, q string) string {
	t.Helper()
	var v string
	if err := s.DB().QueryRow(q).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return v
}

func TestOpenPragmas(t *testing.T) {
	s := openTemp(t)
	if got := scalar(t, s, `PRAGMA journal_mode`); got != "wal" {
		t.Errorf("journal_mode = %q, want wal", got)
	}
	if got := scalar(t, s, `PRAGMA foreign_keys`); got != "1" {
		t.Errorf("foreign_keys = %q, want 1", got)
	}
	if err := s.Ping(context.Background()); err != nil {
		t.Errorf("ping: %v", err)
	}
}

func TestMigrateEmbeddedIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	for range 2 {
		if err := s.Migrate(ctx, migrations.Files); err != nil {
			t.Fatalf("migrate: %v", err)
		}
	}
	if got := scalar(t, s, `SELECT COUNT(*) FROM schema_migrations WHERE version = '001_init.sql'`); got != "1" {
		t.Errorf("001_init.sql recorded %s times, want 1", got)
	}
	if _, err := s.DB().Exec(`INSERT INTO workspaces (id, name, db_file) VALUES ('w1', 'acme', 'acme.db')`); err != nil {
		t.Fatalf("insert workspace: %v", err)
	}
	if got := scalar(t, s, `SELECT created_at FROM workspaces WHERE id = 'w1'`); got == "" {
		t.Error("created_at default not applied")
	}
	if _, err := s.DB().Exec(`INSERT INTO workspaces (id, name, db_file) VALUES ('w2', 'other', 'acme.db')`); err == nil {
		t.Error("duplicate db_file must be rejected")
	}
}

func TestMigrateFailedFileLeavesNoState(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	files := fstest.MapFS{
		"001_ok.sql":  {Data: []byte(`CREATE TABLE a (id INTEGER);`)},
		"002_bad.sql": {Data: []byte(`CREATE TABLE b (id INTEGER); INSERT INTO missing VALUES (1);`)},
	}
	if err := s.Migrate(ctx, files); err == nil {
		t.Fatal("want an error from 002_bad.sql")
	}
	if got := scalar(t, s, `SELECT COUNT(*) FROM schema_migrations`); got != "1" {
		t.Errorf("recorded %s migrations, want only 001_ok.sql", got)
	}
	if got := scalar(t, s, `SELECT COUNT(*) FROM sqlite_master WHERE name = 'b'`); got != "0" {
		t.Error("table b from the failed file must be rolled back")
	}
	// A fixed file is applied on the next run; the applied one is not rerun.
	files["002_bad.sql"] = &fstest.MapFile{Data: []byte(`CREATE TABLE b (id INTEGER);`)}
	if err := s.Migrate(ctx, files); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if got := scalar(t, s, `SELECT COUNT(*) FROM schema_migrations`); got != "2" {
		t.Errorf("recorded %s migrations, want 2", got)
	}
}

func TestMigrateForeignKeysOffMarker(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	files := fstest.MapFS{
		"001_t.sql": {Data: []byte(`
CREATE TABLE p (id INTEGER PRIMARY KEY);
CREATE TABLE c (id INTEGER PRIMARY KEY, p INTEGER REFERENCES p(id));
INSERT INTO p VALUES (1); INSERT INTO c VALUES (1, 1);`)},
		// Rebuild p: dropping it with foreign keys on would cascade/fail; with the marker it is safe.
		"002_rebuild.sql": {Data: []byte(fkOffMarker + `
CREATE TABLE p2 (id INTEGER PRIMARY KEY, extra TEXT);
INSERT INTO p2 (id) SELECT id FROM p;
DROP TABLE p;
ALTER TABLE p2 RENAME TO p;`)},
	}
	if err := s.Migrate(ctx, files); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if got := scalar(t, s, `PRAGMA foreign_keys`); got != "1" {
		t.Errorf("foreign_keys = %q after the migration, want 1 again", got)
	}
	if got := scalar(t, s, `SELECT COUNT(*) FROM c`); got != "1" {
		t.Errorf("child rows = %s, want 1", got)
	}
}

// cascadeFixture is a parent p with a child c (ON DELETE CASCADE) and a
// grandchild g, each holding rows — what a rebuild of p must leave intact.
const cascadeFixture = `
CREATE TABLE p (id INTEGER PRIMARY KEY);
CREATE TABLE c (id INTEGER PRIMARY KEY, p INTEGER REFERENCES p(id) ON DELETE CASCADE);
CREATE TABLE g (id INTEGER PRIMARY KEY, c INTEGER REFERENCES c(id) ON DELETE CASCADE);
INSERT INTO p VALUES (1), (2); INSERT INTO c VALUES (1, 1), (2, 2); INSERT INTO g VALUES (1, 1);`

const rebuildP = `
CREATE TABLE p_new (id INTEGER PRIMARY KEY, extra TEXT);
INSERT INTO p_new (id) SELECT id FROM p;
DROP TABLE p;
ALTER TABLE p_new RENAME TO p;`

func assertCascadeRowsIntact(t *testing.T, s *SQLiteStore) {
	t.Helper()
	for table, want := range map[string]string{"p": "2", "c": "2", "g": "1"} {
		if got := scalar(t, s, `SELECT COUNT(*) FROM `+table); got != want {
			t.Errorf("%s rows = %s, want %s", table, got, want)
		}
	}
}

func TestMigrateMarkerAfterLeadingComments(t *testing.T) {
	s := openTemp(t)
	files := fstest.MapFS{
		"001_t.sql":       {Data: []byte(cascadeFixture)},
		"002_rebuild.sql": {Data: []byte("-- 설명 한 줄\n\n--   ATLAS:Foreign_Keys = off  \n" + rebuildP)},
	}
	if err := s.Migrate(context.Background(), files); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	assertCascadeRowsIntact(t, s)
	if got := scalar(t, s, `SELECT COUNT(*) FROM pragma_table_info('p') WHERE name = 'extra'`); got != "1" {
		t.Error("rebuild not applied")
	}
}

func TestMigrateRebuildWithoutMarkerIsRefused(t *testing.T) {
	s := openTemp(t)
	files := fstest.MapFS{"001_t.sql": {Data: []byte(cascadeFixture)}}
	if err := s.Migrate(context.Background(), files); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	files["002_rebuild.sql"] = &fstest.MapFile{Data: []byte("-- atlas:foreign_keys=of\n" + rebuildP)}
	err := s.Migrate(context.Background(), files)
	if err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("want a refusal, got %v", err)
	}
	assertCascadeRowsIntact(t, s)
	if got := scalar(t, s, `SELECT COUNT(*) FROM schema_migrations WHERE version = '002_rebuild.sql'`); got != "0" {
		t.Error("refused migration must not be recorded")
	}
}

func TestMigrateListedRebuildRunsWithoutMarker(t *testing.T) {
	s := openTemp(t)
	fkOffMigrations["902_listed.sql"] = true
	t.Cleanup(func() { delete(fkOffMigrations, "902_listed.sql") })
	files := fstest.MapFS{
		"901_t.sql":      {Data: []byte(cascadeFixture)},
		"902_listed.sql": {Data: []byte(rebuildP)},
	}
	if err := s.Migrate(context.Background(), files); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	assertCascadeRowsIntact(t, s)
}

func TestMigrateStopsWhenForeignKeysStayOn(t *testing.T) {
	s := openTemp(t)
	files := fstest.MapFS{"001_t.sql": {Data: []byte(cascadeFixture)}}
	if err := s.Migrate(context.Background(), files); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	prev := pragmaForeignKeysOff
	pragmaForeignKeysOff = `SELECT 1` // the PRAGMA silently does nothing
	t.Cleanup(func() { pragmaForeignKeysOff = prev })
	files["002_rebuild.sql"] = &fstest.MapFile{Data: []byte(fkOffMarker + "\n" + rebuildP)}
	err := s.Migrate(context.Background(), files)
	if err == nil || !strings.Contains(err.Error(), "still on") {
		t.Fatalf("want a foreign-keys-still-on error, got %v", err)
	}
	assertCascadeRowsIntact(t, s)
}

func TestMigrateRowLossIsRolledBack(t *testing.T) {
	for name, body := range map[string]string{
		// The copy forgets a parent row.
		"parent": strings.Replace(rebuildP, "SELECT id FROM p;", "SELECT id FROM p WHERE id = 1;", 1),
		// A grandchild (found through the foreign key graph) loses a row.
		"grandchild": rebuildP + "\nDELETE FROM g;",
	} {
		t.Run(name, func(t *testing.T) {
			s := openTemp(t)
			files := fstest.MapFS{"001_t.sql": {Data: []byte(cascadeFixture)}}
			if err := s.Migrate(context.Background(), files); err != nil {
				t.Fatalf("migrate: %v", err)
			}
			files["002_rebuild.sql"] = &fstest.MapFile{Data: []byte(fkOffMarker + "\n" + body)}
			err := s.Migrate(context.Background(), files)
			if err == nil || !strings.Contains(err.Error(), "rows lost") {
				t.Fatalf("want a rows-lost error, got %v", err)
			}
			assertCascadeRowsIntact(t, s)
			if got := scalar(t, s, `SELECT COUNT(*) FROM pragma_table_info('p') WHERE name = 'extra'`); got != "0" {
				t.Error("failed rebuild must be rolled back")
			}
		})
	}
}

func TestRebuildMigrationsAreListedAndMarked(t *testing.T) {
	entries, err := fs.ReadDir(wsmigrations.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := fs.ReadFile(wsmigrations.Files, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if len(rebuildTargets(string(b))) > 0 && !(fkOffMigrations[e.Name()] && hasFKOffMarker(string(b))) {
			t.Errorf("%s rebuilds a table: list it in fkOffMigrations and keep the %q marker", e.Name(), fkOffMarker)
		}
	}
}
