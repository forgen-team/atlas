package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"
)

// OnMigrate, when set, is told each migration that was applied. nil by
// default: a first run prints nothing about migrations (atlas -v sets it).
var OnMigrate func(version string)

// Migrate applies the embedded *.sql files in name order. Each file runs in
// its own transaction together with its schema_migrations record, so a
// failed file leaves no partial state.
func (s *SQLiteStore) Migrate(ctx context.Context, files fs.FS) error {
	if _, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
		)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		if err := s.applyOne(ctx, files, e.Name()); err != nil {
			return err
		}
	}
	return nil
}

// fkOffMarker anywhere in a migration (on its own line; comments and blank
// lines before it are fine) runs it with foreign keys disabled — SQLite's
// documented 12-step table rebuild: a CHECK constraint can only be changed by
// recreating the table, and dropping the old table with foreign keys on would
// cascade-delete every referencing row (raw_items, snapshots, … for sources).
const fkOffMarker = "-- atlas:foreign_keys=off"

// fkOffMigrations names the rebuild migrations that must run with foreign keys
// off even if their marker is lost or mangled. A migration runs with foreign
// keys off when it is listed here OR carries the marker; a migration that
// drops or renames a table with neither is refused before it runs.
var fkOffMigrations = map[string]bool{
	"021_reviews_undo.sql":         true,
	"150_sources_claude_kinds.sql": true,
	"290_sources_github_gh.sql":    true,
}

// pragmaForeignKeysOff is a variable so a test can make it a no-op and prove
// the runner refuses to go on when foreign keys did not actually turn off.
var pragmaForeignKeysOff = `PRAGMA foreign_keys = OFF`

var (
	sqlLineComment = regexp.MustCompile(`--[^\n]*`)
	dropTableRe    = regexp.MustCompile(`(?i)\bDROP\s+TABLE\s+(?:IF\s+EXISTS\s+)?["\x60\[]?(\w+)`)
	renameTableRe  = regexp.MustCompile(`(?i)\bALTER\s+TABLE\s+["\x60\[]?(\w+)["\x60\]]?\s+RENAME\s+TO\b`)
)

func hasFKOffMarker(content string) bool {
	norm := strings.ToLower(strings.Join(strings.Fields(fkOffMarker), ""))
	for _, line := range strings.Split(content, "\n") {
		if strings.ToLower(strings.Join(strings.Fields(line), "")) == norm {
			return true
		}
	}
	return false
}

// rebuildTargets returns the tables a migration drops or renames away (the
// 12-step rebuild pattern), lower-cased. Comments are ignored.
func rebuildTargets(content string) []string {
	code := sqlLineComment.ReplaceAllString(content, "")
	seen := map[string]bool{}
	var out []string
	for _, re := range []*regexp.Regexp{dropTableRe, renameTableRe} {
		for _, m := range re.FindAllStringSubmatch(code, -1) {
			n := strings.ToLower(m[1])
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	return out
}

// guardedTables is the targets plus every table that references them,
// transitively, through a foreign key — the rows a cascade would take.
func guardedTables(ctx context.Context, tx *sql.Tx, targets []string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT lower(m.name), lower(f."table")
		FROM sqlite_master m, pragma_foreign_key_list(m.name) f WHERE m.type = 'table'`)
	if err != nil {
		return nil, err
	}
	children := map[string][]string{}
	for rows.Next() {
		var child, parent string
		if err := rows.Scan(&child, &parent); err != nil {
			_ = rows.Close()
			return nil, err
		}
		children[parent] = append(children[parent], child)
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	queue := append([]string(nil), targets...)
	for len(queue) > 0 {
		t := queue[0]
		queue = queue[1:]
		if seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
		queue = append(queue, children[t]...)
	}
	sort.Strings(out)
	return out, nil
}

// rowCounts counts rows of the given tables that exist; missing ones are skipped.
func rowCounts(ctx context.Context, tx *sql.Tx, tables []string) (map[string]int64, error) {
	out := map[string]int64{}
	for _, t := range tables {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND lower(name) = ?`, t).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			continue
		}
		var c int64
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+t+`"`).Scan(&c); err != nil {
			return nil, err
		}
		out[t] = c
	}
	return out, nil
}

func (s *SQLiteStore) applyOne(ctx context.Context, files fs.FS, version string) error {
	var applied string
	err := s.db.QueryRowContext(ctx, `SELECT version FROM schema_migrations WHERE version = ?`, version).Scan(&applied)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("check migration %s: %w", version, err)
	}
	content, err := fs.ReadFile(files, version)
	if err != nil {
		return fmt.Errorf("read migration %s: %w", version, err)
	}
	fkOff := fkOffMigrations[version] || hasFKOffMarker(string(content))
	targets := rebuildTargets(string(content))
	if len(targets) > 0 && !fkOff {
		return fmt.Errorf("migration %s drops or renames a table (%s) but is neither marked %q nor listed in fkOffMigrations; refusing to run it with foreign keys on (a cascade would delete referencing rows)",
			version, strings.Join(targets, ", "), fkOffMarker)
	}

	// Pin one connection: PRAGMA foreign_keys is per connection and a no-op inside a transaction.
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("migration %s: %w", version, err)
	}
	defer conn.Close()
	if fkOff {
		if _, err := conn.ExecContext(ctx, pragmaForeignKeysOff); err != nil {
			return fmt.Errorf("migration %s: foreign keys off: %w", version, err)
		}
		defer func() { _, _ = conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`) }()
		var on int
		if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&on); err != nil {
			return fmt.Errorf("migration %s: read foreign_keys: %w", version, err)
		}
		if on != 0 {
			return fmt.Errorf("migration %s: foreign keys are still on after %q; refusing to run a table rebuild", version, pragmaForeignKeysOff)
		}
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %s: %w", version, err)
	}
	defer func() { _ = tx.Rollback() }()
	var guarded []string
	var before map[string]int64
	if len(targets) > 0 {
		if guarded, err = guardedTables(ctx, tx, targets); err != nil {
			return fmt.Errorf("migration %s: foreign key graph: %w", version, err)
		}
		if before, err = rowCounts(ctx, tx, guarded); err != nil {
			return fmt.Errorf("migration %s: count rows: %w", version, err)
		}
	}
	if _, err := tx.ExecContext(ctx, string(content)); err != nil {
		return fmt.Errorf("apply migration %s: %w", version, err)
	}
	if len(targets) > 0 {
		after, err := rowCounts(ctx, tx, guarded)
		if err != nil {
			return fmt.Errorf("migration %s: count rows: %w", version, err)
		}
		var lost []string
		for _, t := range guarded {
			b, had := before[t]
			a, has := after[t]
			if had && has && a < b {
				lost = append(lost, fmt.Sprintf("%s %d→%d", t, b, a))
			}
		}
		if len(lost) > 0 {
			return fmt.Errorf("migration %s: rows lost (%s); rolled back", version, strings.Join(lost, ", "))
		}
	}
	if fkOff {
		rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
		if err != nil {
			return fmt.Errorf("migration %s: foreign key check: %w", version, err)
		}
		bad := rows.Next()
		_ = rows.Close()
		if bad {
			return fmt.Errorf("migration %s: foreign key check failed; rolled back", version)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES (?)`, version); err != nil {
		return fmt.Errorf("record migration %s: %w", version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %s: %w", version, err)
	}
	if OnMigrate != nil {
		OnMigrate(version)
	}
	return nil
}
