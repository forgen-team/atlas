// Package workspace manages workspaces: the list lives in the app database
// (atlas.db, table workspaces) and each workspace has its own database file
// <DATA_DIR>/workspaces/<id>.db (design D7) with the migrations/workspace schema.
// An opened workspace also runs its job queue.
package workspace

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// ErrNotFound is returned when no workspace matches an id or name.
var ErrNotFound = errors.New("workspace not found")

// Info is one row of the app database's workspaces table.
type Info struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	DBFile    string `json:"dbFile"`
	CreatedAt string `json:"createdAt"`
}

// Workspace is an opened workspace: its database and its job queue.
type Workspace struct {
	Info
	Store *store.SQLiteStore
	Jobs  *jobs.Runner
}

// DB is the workspace database handle.
func (w *Workspace) DB() *sql.DB { return w.Store.DB() }

// Manager opens workspaces once and keeps them open (the cache) until Close.
type Manager struct {
	dataDir  string
	app      *store.SQLiteStore
	openApp  func() (*store.SQLiteStore, error) // set by NewLazyManager; app is opened on first use
	appOnce  sync.Once
	appErr   error
	handlers map[string]jobs.Handler
	workers  int

	mu   sync.Mutex
	open map[string]*Workspace
	ctx  context.Context
	stop context.CancelFunc
}

// NewManager uses app (atlas.db, already migrated) for the list and starts a
// job runner with workers goroutines and handlers for each opened workspace.
func NewManager(dataDir string, app *store.SQLiteStore, handlers map[string]jobs.Handler, workers int) *Manager {
	ctx, stop := context.WithCancel(context.Background())
	return &Manager{dataDir: dataDir, app: app, handlers: handlers, workers: workers,
		open: map[string]*Workspace{}, ctx: ctx, stop: stop}
}

// NewLazyManager is NewManager whose app database is opened (and migrated) by
// openApp only when a method first needs it, so commands that fail on their
// arguments or print help never create or migrate atlas.db. Close closes it.
func NewLazyManager(dataDir string, openApp func() (*store.SQLiteStore, error), handlers map[string]jobs.Handler, workers int) *Manager {
	m := NewManager(dataDir, nil, handlers, workers)
	m.openApp = openApp
	return m
}

// appDB is the app database handle, opening it first for a lazy manager.
func (m *Manager) appDB() (*sql.DB, error) {
	if m.openApp != nil {
		m.appOnce.Do(func() { m.app, m.appErr = m.openApp() })
	}
	if m.appErr != nil {
		return nil, m.appErr
	}
	return m.app.DB(), nil
}

// AppDB is the app database (atlas.db): what lives across a workspace's
// replacement, such as the change-impact conversations (impactask).
func (m *Manager) AppDB() (*sql.DB, error) { return m.appDB() }

func (m *Manager) dir() string { return filepath.Join(m.dataDir, "workspaces") }

// Create adds a workspace and creates its database file. Names must be unique.
func (m *Manager) Create(ctx context.Context, name string) (Info, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Info{}, errors.New("workspace name is empty")
	}
	if _, err := m.byName(ctx, name); err == nil {
		return Info{}, fmt.Errorf("workspace %q already exists", name)
	} else if !errors.Is(err, ErrNotFound) {
		return Info{}, err
	}
	info := Info{ID: id.New(), Name: name, CreatedAt: id.Now()}
	info.DBFile = info.ID + ".db"
	db, err := m.appDB()
	if err != nil {
		return Info{}, err
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO workspaces (id, name, db_file, created_at) VALUES (?, ?, ?, ?)`,
		info.ID, info.Name, info.DBFile, info.CreatedAt); err != nil {
		return Info{}, fmt.Errorf("insert workspace: %w", err)
	}
	w, err := m.Open(ctx, info.ID)
	if err != nil {
		return Info{}, err
	}
	// New workspaces write AI output in English; older ones, without the
	// setting, keep Korean (outlang.Unset).
	if err := outlang.Save(ctx, w.DB(), outlang.NewWorkspace); err != nil {
		return Info{}, err
	}
	return info, nil
}

// List returns all workspaces, oldest first.
func (m *Manager) List(ctx context.Context) ([]Info, error) {
	db, err := m.appDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id, name, db_file, created_at FROM workspaces ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list workspaces: %w", err)
	}
	defer rows.Close()
	out := []Info{}
	for rows.Next() {
		var w Info
		if err := rows.Scan(&w.ID, &w.Name, &w.DBFile, &w.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Resolve finds a workspace by id, then by name.
func (m *Manager) Resolve(ctx context.Context, ref string) (Info, error) {
	w, err := m.scanOne(ctx, `SELECT id, name, db_file, created_at FROM workspaces WHERE id = ?`, ref)
	if errors.Is(err, ErrNotFound) {
		return m.byName(ctx, ref)
	}
	return w, err
}

func (m *Manager) byName(ctx context.Context, name string) (Info, error) {
	return m.scanOne(ctx, `SELECT id, name, db_file, created_at FROM workspaces WHERE name = ?`, name)
}

func (m *Manager) scanOne(ctx context.Context, q, arg string) (Info, error) {
	var w Info
	db, err := m.appDB()
	if err != nil {
		return Info{}, err
	}
	err = db.QueryRowContext(ctx, q, arg).Scan(&w.ID, &w.Name, &w.DBFile, &w.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Info{}, fmt.Errorf("%w: %s", ErrNotFound, arg)
	}
	return w, err
}

// Open returns the opened workspace (id or name), opening, migrating and
// starting its job runner on first use.
func (m *Manager) Open(ctx context.Context, ref string) (*Workspace, error) {
	info, err := m.Resolve(ctx, ref)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if w, ok := m.open[info.ID]; ok {
		return w, nil
	}
	if m.ctx.Err() != nil {
		return nil, errors.New("workspace manager is closed")
	}
	st, err := store.Open(filepath.Join(m.dir(), info.DBFile))
	if err != nil {
		return nil, err
	}
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		_ = st.Close()
		return nil, fmt.Errorf("workspace %s migrations: %w", info.Name, err)
	}
	runner := jobs.NewRunner(st.DB(), m.handlers, m.workers)
	if err := runner.Start(m.ctx); err != nil {
		_ = st.Close()
		return nil, err
	}
	w := &Workspace{Info: info, Store: st, Jobs: runner}
	m.open[info.ID] = w
	return w, nil
}

// Delete closes the workspace, removes it from the list and deletes its
// database files (including the WAL side files).
func (m *Manager) Delete(ctx context.Context, ref string) error {
	info, err := m.Resolve(ctx, ref)
	if err != nil {
		return err
	}
	m.mu.Lock()
	w, ok := m.open[info.ID]
	delete(m.open, info.ID)
	m.mu.Unlock()
	if ok {
		if err := closeWorkspace(w); err != nil {
			return err
		}
	}
	db, err := m.appDB()
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM workspaces WHERE id = ?`, info.ID); err != nil {
		return fmt.Errorf("delete workspace row: %w", err)
	}
	base := filepath.Join(m.dir(), info.DBFile)
	for _, p := range []string{base, base + "-wal", base + "-shm", base + PrevSuffix} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("delete %s: %w", filepath.Base(p), err)
		}
	}
	return nil
}

// Rename gives a workspace a new name (names stay unique). The opened
// workspace keeps its database; only the list and the cached name change.
func (m *Manager) Rename(ctx context.Context, ref, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("workspace name is empty")
	}
	info, err := m.Resolve(ctx, ref)
	if err != nil {
		return err
	}
	if other, err := m.byName(ctx, name); err == nil && other.ID != info.ID {
		return fmt.Errorf("workspace %q already exists", name)
	} else if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	db, err := m.appDB()
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `UPDATE workspaces SET name = ? WHERE id = ?`, name, info.ID); err != nil {
		return fmt.Errorf("rename workspace: %w", err)
	}
	m.mu.Lock()
	if w, ok := m.open[info.ID]; ok {
		w.Name = name
	}
	m.mu.Unlock()
	return nil
}

// DataDir is the data folder (atlas.db and workspaces/).
func (m *Manager) DataDir() string { return m.dataDir }

// Path is the database file of a workspace.
func (m *Manager) Path(info Info) string { return filepath.Join(m.dir(), info.DBFile) }

// PrevSuffix names the one previous database kept by Replace.
const PrevSuffix = ".prev"

// Replace swaps the database of workspace id for the file at src (it must be on
// the same file system as the data folder) and opens it again, migrating an
// older schema. A missing workspace row is created with this id, so the
// workspace_id columns inside the file match; another workspace with the same
// name (an earlier summary import) is deleted first. The replaced database is
// kept as <file>.prev — one copy only.
func (m *Manager) Replace(ctx context.Context, wsID, name, src string) (*Workspace, error) {
	return m.ReplaceKeeping(ctx, wsID, name, src, nil)
}

// KeepFunc copies what must outlive a replace from the database being
// replaced (old, closed by then) into the one moving in (src).
type KeepFunc func(ctx context.Context, old, src string) error

// ReplaceKeeping is Replace with keep run between closing the current
// database and moving src in, under the manager lock, so nothing written to
// the current database in between is lost. keep is skipped when there is no
// current database; an error from it stops the replace (the current database
// stays).
func (m *Manager) ReplaceKeeping(ctx context.Context, wsID, name, src string, keep KeepFunc) (*Workspace, error) {
	name = strings.TrimSpace(name)
	if wsID == "" || name == "" {
		return nil, errors.New("replace: workspace id and name are required")
	}
	if other, err := m.byName(ctx, name); err == nil && other.ID != wsID {
		if err := m.Delete(ctx, other.ID); err != nil {
			return nil, fmt.Errorf("replace: remove workspace %q with another id: %w", name, err)
		}
	} else if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	info := Info{ID: wsID, Name: name, DBFile: wsID + ".db", CreatedAt: id.Now()}
	db, err := m.appDB()
	if err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO workspaces (id, name, db_file, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name`, info.ID, info.Name, info.DBFile, info.CreatedAt); err != nil {
		return nil, fmt.Errorf("replace: workspace row: %w", err)
	}
	info, err = m.Resolve(ctx, wsID)
	if err != nil {
		return nil, err
	}
	if err := m.swap(ctx, info, src, keep); err != nil {
		return nil, err
	}
	return m.Open(ctx, info.ID)
}

// swap closes the opened workspace and moves src into place under the lock,
// so no request reopens the old file in between.
func (m *Manager) swap(ctx context.Context, info Info, src string, keep KeepFunc) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w, ok := m.open[info.ID]; ok {
		delete(m.open, info.ID)
		if err := closeWorkspace(w); err != nil {
			return fmt.Errorf("replace: close %s: %w", info.Name, err)
		}
	}
	base := m.Path(info)
	if err := os.MkdirAll(filepath.Dir(base), 0o700); err != nil {
		return err
	}
	if keep != nil {
		if _, err := os.Stat(base); err == nil {
			if err := keep(ctx, base, src); err != nil {
				return fmt.Errorf("replace: keep rows of the current database: %w", err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.Remove(base + PrevSuffix); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("replace: remove the older copy: %w", err)
	}
	if err := os.Rename(base, base+PrevSuffix); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("replace: keep the previous copy: %w", err)
	}
	// A WAL left beside the old file would be replayed into the new one.
	for _, p := range []string{base + "-wal", base + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("replace: remove %s: %w", filepath.Base(p), err)
		}
	}
	if err := os.Rename(src, base); err != nil {
		return fmt.Errorf("replace: move the new copy in: %w", err)
	}
	return nil
}

// Close stops every job runner and closes every opened workspace database
// (and the app database a lazy manager opened).
func (m *Manager) Close() error {
	m.stop()
	m.mu.Lock()
	defer m.mu.Unlock()
	var errs []error
	for key, w := range m.open {
		errs = append(errs, closeWorkspace(w))
		delete(m.open, key)
	}
	if m.openApp != nil && m.app != nil { // a lazy manager owns the app database it opened
		errs = append(errs, m.app.Close())
		m.app = nil
	}
	return errors.Join(errs...)
}

func closeWorkspace(w *Workspace) error {
	w.Jobs.Stop()
	db := w.DB()
	err := w.Store.Close()
	closeHooks.Lock()
	hooks := closeHooks.f
	closeHooks.Unlock()
	for _, f := range hooks {
		f(db)
	}
	return err
}

var closeHooks struct {
	sync.Mutex
	f []func(*sql.DB)
}

// OnClose runs f with a workspace database once it is closed (a replaced
// copy, a deleted workspace, the manager closing), so what is kept per
// database — a code index, a term index — is let go with it.
func OnClose(f func(*sql.DB)) {
	closeHooks.Lock()
	defer closeHooks.Unlock()
	closeHooks.f = append(closeHooks.f, f)
}
