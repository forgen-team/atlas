package workspace_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/migrations/workspace"
)

func TestWorkspaceSchemaApplies(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for range 2 {
		if err := s.Migrate(context.Background(), workspace.Files); err != nil {
			t.Fatalf("migrate: %v", err)
		}
	}
	for _, table := range []string{"sources", "snapshots", "files", "file_blobs", "code_fts", "jobs", "cards_fts", "egress_log"} {
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = ?`, table).Scan(&n); err != nil || n != 1 {
			t.Errorf("table %s: n=%d err=%v", table, n, err)
		}
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'workspaces'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("workspaces must live in atlas.db only (n=%d err=%v)", n, err)
	}
}
