package mcpserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/forgen-team/atlas/internal/extract"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// The server never goes through workspace.Manager: Manager.Open migrates the
// database and starts a job runner whose Recover puts the running jobs of the
// atlas app (another process) back in the queue. Here every database is
// opened with query_only, so a read path that tried to write fails loudly
// instead of changing the owner's data. The one exception is the egress
// record of an AI answer (see openWritable).

// openReadOnly opens an existing SQLite file for reading only.
func openReadOnly(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=query_only(1)&_pragma=busy_timeout(10000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return db, nil
}

// openWritable opens the workspace database for the egress record of one AI
// answer (llm_calls, egress_log, llm_outputs — what atlas keeps of every
// request that left the machine). No migrations, no job runner.
func openWritable(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return db, nil
}

// workspaceInfo is one row of atlas.db workspaces.
type workspaceInfo struct {
	ID, Name, DBFile string
}

// wsHandle is an opened workspace.
type wsHandle struct {
	info workspaceInfo
	path string
	db   *sql.DB // query_only
	// notes are warnings every answer of this workspace carries (stale index …).
	notes []string
}

// registry resolves and caches the opened workspaces.
type registry struct {
	dataDir string
	def     string // default workspace ref

	mu   sync.Mutex
	app  *sql.DB
	open map[string]*wsHandle
}

func (r *registry) close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var errs []error
	for _, h := range r.open {
		errs = append(errs, h.db.Close())
	}
	r.open = map[string]*wsHandle{}
	if r.app != nil {
		errs = append(errs, r.app.Close())
		r.app = nil
	}
	return errors.Join(errs...)
}

func (r *registry) appDB() (*sql.DB, error) {
	if r.app != nil {
		return r.app, nil
	}
	db, err := openReadOnly(filepath.Join(r.dataDir, "atlas.db"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no atlas.db in the atlas data folder (%s); run the atlas app once or check --data-dir", r.dataDir)
	}
	if err != nil {
		return nil, err
	}
	r.app = db
	return db, nil
}

func (r *registry) list(ctx context.Context) ([]workspaceInfo, error) {
	app, err := r.appDB()
	if err != nil {
		return nil, err
	}
	rows, err := app.QueryContext(ctx, `SELECT id, name, db_file FROM workspaces ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()
	var out []workspaceInfo
	for rows.Next() {
		var w workspaceInfo
		if err := rows.Scan(&w.ID, &w.Name, &w.DBFile); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// resolve picks the workspace: the argument, else the server default, else
// the only workspace there is.
func (r *registry) resolve(ctx context.Context, ref string) (workspaceInfo, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = r.def
	}
	all, err := r.list(ctx)
	if err != nil {
		return workspaceInfo{}, err
	}
	names := make([]string, len(all))
	for i, w := range all {
		names[i] = w.Name
		if ref != "" && (w.ID == ref || w.Name == ref) {
			return w, nil
		}
	}
	switch {
	case len(all) == 0:
		return workspaceInfo{}, errors.New("no workspace yet; create one in the atlas app and collect the repositories first")
	case ref != "":
		return workspaceInfo{}, fmt.Errorf("workspace %q not found; available: %s", ref, strings.Join(names, ", "))
	case len(all) == 1:
		return all[0], nil
	}
	return workspaceInfo{}, fmt.Errorf("there are several workspaces; choose one with the workspace argument: %s", strings.Join(names, ", "))
}

func (r *registry) get(ctx context.Context, ref string) (*wsHandle, error) {
	info, err := r.resolve(ctx, ref)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if h, ok := r.open[info.ID]; ok {
		return h, nil
	}
	path := filepath.Join(r.dataDir, "workspaces", info.DBFile)
	db, err := openReadOnly(path)
	if err != nil {
		return nil, fmt.Errorf("workspace %s: %w", info.Name, err)
	}
	h := &wsHandle{info: info, path: path, db: db}
	if err := h.check(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	r.open[info.ID] = h
	return h, nil
}

// check refuses a database older than this binary's schema (the app migrates
// it on its next start; the server never does) and notes a stale code index.
func (h *wsHandle) check(ctx context.Context) error {
	missing, err := missingMigrations(ctx, h.db)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return fmt.Errorf("the database of workspace %s is older than this atlas (%d migrations missing, first: %s); run the atlas app of the same version once to bring it up to date",
			h.info.Name, len(missing), missing[0])
	}
	var current, other int
	err = h.db.QueryRowContext(ctx, `SELECT COUNT(CASE WHEN version = ? THEN 1 END), COUNT(CASE WHEN version <> ? THEN 1 END) FROM extract_runs`,
		extract.Version, extract.Version).Scan(&current, &other)
	if err != nil {
		return fmt.Errorf("check extract runs: %w", err)
	}
	switch {
	case current == 0 && other > 0:
		h.notes = append(h.notes, "The code index was made by a different atlas version, so code, API and table results are empty; collect again in the atlas app (extract)")
	case current == 0:
		h.notes = append(h.notes, "There is no code index yet; collect the repositories in the atlas app")
	}
	return nil
}

func missingMigrations(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("read schema_migrations: %w", err)
	}
	defer rows.Close()
	applied := map[string]bool{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	entries, err := fs.ReadDir(wsmigrations.Files, ".")
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, e := range entries { // ReadDir sorts by name
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") && !applied[e.Name()] {
			missing = append(missing, e.Name())
		}
	}
	return missing, nil
}
