package snapshot

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/connector/git"
)

// TestUnlinkedSubmoduleIsEmbedded: with no source holding lib, its files at
// the pointer commit are stored in app's snapshot under the submodule path
// (ERP: the request schemas live in internal-erp-utilities). Registering lib
// later links it; the embedded files stay in that snapshot.
func TestUnlinkedSubmoduleIsEmbedded(t *testing.T) {
	ctx := context.Background()
	app, _ := fixture(t)
	db := openDB(t)
	appSrc, _, err := git.Register(ctx, db, "ws", app)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Take(ctx, db, appSrc.ID)
	if err != nil {
		t.Fatalf("take: %v", err)
	}
	if len(res.Submodules) != 1 || !res.Submodules[0].Embedded || res.Submodules[0].LinkedSourceID != "" {
		t.Fatalf("submodule = %+v, want embedded and unlinked", res.Submodules)
	}
	lsFiles := len(strings.Fields(gitRun(t, app, "ls-files")))
	libFiles := len(strings.Fields(gitRun(t, filepath.Join(app, "libs", "lib"), "ls-files")))
	if want := lsFiles - 1 + libFiles; res.Files != want {
		t.Errorf("files = %d, want app %d - gitlink + lib %d", res.Files, lsFiles, libFiles)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM files WHERE snapshot_id = ? AND path = 'libs/lib/index.ts' AND excluded_reason IS NULL`, res.SnapshotID); n != 1 {
		t.Errorf("libs/lib/index.ts stored %d times, want 1", n)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM code_fts WHERE code_fts MATCH 'const' AND rowid IN (SELECT id FROM files WHERE snapshot_id = ? AND path LIKE 'libs/lib/%')`, res.SnapshotID); n == 0 {
		t.Error("embedded file is not searchable")
	}
	var raw string
	if err := db.QueryRow(`SELECT submodules_json FROM snapshots WHERE id = ?`, res.SnapshotID).Scan(&raw); err != nil || !strings.Contains(raw, `"embedded":true`) {
		t.Errorf("submodules_json = %s err=%v", raw, err)
	}
}

// TestTakeReadsOriginWhenBehind: a clone whose main origin moved past is
// snapshotted at origin's commit, and Sync's fetch is what brings it in.
func TestTakeReadsOriginWhenBehind(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	up := filepath.Join(root, "up")
	newRepo(t, up, map[string]string{"a.ts": "export const a = 1\n"})
	clone := filepath.Join(root, "clone")
	gitRun(t, root, "clone", "-q", up, clone)
	write(t, up, "b.ts", "export const b = 2\n")
	gitRun(t, up, "add", "-A")
	gitRun(t, up, "commit", "-q", "-m", "two")
	want := strings.TrimSpace(gitRun(t, up, "rev-parse", "HEAD"))

	db := openDB(t)
	src, _, err := git.Register(ctx, db, "ws", clone)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM sources WHERE id = ? AND last_ok_at IS NOT NULL`, src.ID); n != 0 {
		t.Fatal("last_ok_at set before any fetch")
	}
	fetchAll(ctx, db, []git.Source{src})
	if n := count(t, db, `SELECT COUNT(*) FROM sources WHERE id = ? AND last_ok_at IS NOT NULL`, src.ID); n != 1 {
		t.Error("a fetch that worked did not set last_ok_at")
	}
	res, err := Take(ctx, db, src.ID)
	if err != nil {
		t.Fatalf("take: %v", err)
	}
	if res.Commit != want {
		t.Errorf("commit = %s, want origin's %s", res.Commit, want)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM files WHERE snapshot_id = ? AND path = 'b.ts'`, res.SnapshotID); n != 1 {
		t.Error("b.ts (only on origin) is not in the snapshot")
	}
	if got := strings.TrimSpace(gitRun(t, clone, "rev-parse", "HEAD")); got == want {
		t.Error("the local branch was moved")
	}

	// A fetch that fails leaves last_ok_at as it was.
	db.Exec(`UPDATE sources SET last_ok_at = NULL WHERE id = ?`, src.ID)
	gitRun(t, clone, "remote", "set-url", "origin", filepath.Join(root, "gone"))
	fetchAll(ctx, db, []git.Source{src})
	if n := count(t, db, `SELECT COUNT(*) FROM sources WHERE id = ? AND last_ok_at IS NOT NULL`, src.ID); n != 0 {
		t.Error("a failed fetch set last_ok_at")
	}
}
