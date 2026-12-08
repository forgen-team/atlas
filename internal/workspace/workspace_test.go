package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/migrations"
)

func newManager(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := NewManager(dir, app, nil, 1)
	t.Cleanup(func() { _ = m.Close() })
	return m, dir
}

func TestCreateListOpenDelete(t *testing.T) {
	ctx := context.Background()
	m, dir := newManager(t)
	info, err := m.Create(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ctx, "acme"); err == nil {
		t.Error("duplicate name must be refused")
	}
	dbPath := filepath.Join(dir, "workspaces", info.ID+".db")
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("workspace db file: %v", err)
	}
	list, err := m.List(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "acme" {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	a, err := m.Open(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Open(ctx, info.ID)
	if err != nil || a != b {
		t.Fatalf("open by name and id must return the cached workspace (err=%v)", err)
	}
	var n int
	if err := a.DB().QueryRow(`SELECT COUNT(*) FROM sources`).Scan(&n); err != nil {
		t.Fatalf("workspace schema missing: %v", err)
	}
	if err := m.Delete(ctx, "acme"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dbPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("db file still there: %v", err)
	}
	if _, err := m.Open(ctx, "acme"); !errors.Is(err, ErrNotFound) {
		t.Errorf("open after delete: %v", err)
	}
}

// A new workspace writes AI output in English (outlang.NewWorkspace); a
// database without the setting is read as Korean.
func TestCreateSetsOutputLanguage(t *testing.T) {
	ctx := context.Background()
	m, _ := newManager(t)
	info, err := m.Create(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	w, err := m.Open(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := outlang.Resolve(ctx, w.DB()); err != nil || r.Lang != outlang.EN || r.Source != outlang.SourceStored {
		t.Fatalf("new workspace: %+v %v", r, err)
	}
	if _, err := w.DB().Exec(`DELETE FROM settings WHERE key = ?`, outlang.Key); err != nil {
		t.Fatal(err)
	}
	if l, err := outlang.Load(ctx, w.DB()); err != nil || l != outlang.KO {
		t.Fatalf("older workspace: %s %v", l, err)
	}
}
