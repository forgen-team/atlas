package snapshot

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "protocol.file.allow=always"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newRepo(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "init", "-q", "-b", "main")
	for name, content := range files {
		write(t, dir, name, content)
	}
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "init")
}

// fixture: app (with a submodule pointing at lib) and lib.
func fixture(t *testing.T) (app, lib string) {
	root := t.TempDir()
	lib = filepath.Join(root, "lib")
	newRepo(t, lib, map[string]string{"index.ts": "export const x = 1\n", "README.md": "# lib\n"})
	app = filepath.Join(root, "app")
	code := "export function f() {\n  return 1\n}\n"
	// Fake secrets are built by concatenation so scanners do not flag this file.
	newRepo(t, app, map[string]string{
		"src/a.ts":                  code,
		"src/b.ts":                  code, // same blob as a.ts
		"src/config.ts":             "const key = \"" + "AKIA" + "ABCDEFGHIJKLMNOP\"\nconst dbPassword = \"" + "hunter2hunter2\"\n",
		".env":                      "DB_PASSWORD=" + "realvalue123\n",
		"node_modules/pkg/index.js": "module.exports = 1\n",
		"public/logo.png":           "\x89PNG\x00\x01",
		"data/big.txt":              strings.Repeat("0123456789\n", 100_000), // 1.1MB
		"assets/blob.dat":           "abc\x00def",
		"docs/guide.md":             "# guide\n\nline\n",
	})
	if err := os.Symlink("src/a.ts", filepath.Join(app, "link.ts")); err != nil {
		t.Fatal(err)
	}
	gitRun(t, app, "submodule", "add", "-q", lib, "libs/lib")
	gitRun(t, app, "add", "-A")
	gitRun(t, app, "commit", "-q", "-m", "add lib")
	return app, lib
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Migrate(context.Background(), wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	return s.DB()
}

func count(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

func TestTakeSnapshot(t *testing.T) {
	ctx := context.Background()
	app, lib := fixture(t)
	db := openDB(t)
	appSrc, created, err := git.Register(ctx, db, "ws", filepath.Join(app, "src"))
	if err != nil || !created {
		t.Fatalf("register app: created=%v err=%v", created, err)
	}
	if again, created, err := git.Register(ctx, db, "ws", app); err != nil || created || again.ID != appSrc.ID {
		t.Fatalf("registering the same repo twice must return the existing source: %v %v", created, err)
	}
	libSrc, _, err := git.Register(ctx, db, "ws", lib)
	if err != nil {
		t.Fatal(err)
	}

	res, err := Take(ctx, db, appSrc.ID)
	if err != nil {
		t.Fatalf("take: %v", err)
	}
	lsFiles := len(strings.Fields(gitRun(t, app, "ls-files")))
	if want := lsFiles - 1; res.Files != want { // minus the submodule gitlink
		t.Errorf("files = %d, want git ls-files %d - 1 submodule", res.Files, lsFiles)
	}
	if got := count(t, db, `SELECT COUNT(*) FROM files WHERE snapshot_id = ?`, res.SnapshotID); got != res.Files {
		t.Errorf("files rows = %d, result says %d", got, res.Files)
	}
	wantExcluded := map[string]int{"env_file": 1, "dependencies": 1, "binary": 2, "too_large": 1, "symlink": 1}
	if res.Excluded != 6 || !equalCounts(res.ExcludedByReason, wantExcluded) {
		t.Errorf("excluded = %d %v, want 6 %v", res.Excluded, res.ExcludedByReason, wantExcluded)
	}
	if res.Redactions != 2 || res.FilesByRedactionKind["aws_access_key"] != 1 || res.FilesByRedactionKind["assigned_secret"] != 1 {
		t.Errorf("redactions = %d %v, want 2 (aws key + password)", res.Redactions, res.FilesByRedactionKind)
	}
	assertStored(t, db, res.SnapshotID)

	if len(res.Submodules) != 1 {
		t.Fatalf("submodules = %+v", res.Submodules)
	}
	sm := res.Submodules[0]
	if sm.Path != "libs/lib" || sm.URL != lib || sm.LinkedSourceID != libSrc.ID || len(sm.Commit) != 40 {
		t.Errorf("submodule = %+v (lib source %s)", sm, libSrc.ID)
	}

	// Same commit again: nothing new.
	again, err := Take(ctx, db, appSrc.ID)
	if err != nil || !again.Skipped || again.SnapshotID != res.SnapshotID || again.Files != res.Files || again.Excluded != res.Excluded {
		t.Fatalf("second take: %+v err=%v", again, err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM snapshots`); n != 1 {
		t.Errorf("snapshots = %d after a repeated take, want 1", n)
	}
}

func assertStored(t *testing.T, db *sql.DB, snapID string) {
	t.Helper()
	// a.ts and b.ts share one blob; excluded files store no content.
	if n := count(t, db, `SELECT COUNT(DISTINCT content_hash) FROM files WHERE snapshot_id = ? AND excluded_reason IS NULL`, snapID); n != count(t, db, `SELECT COUNT(*) FROM file_blobs`) {
		t.Errorf("file_blobs must hold each stored hash once")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM file_blobs b JOIN files f ON f.content_hash = b.content_hash WHERE f.excluded_reason IS NOT NULL`); n != 0 {
		t.Errorf("%d excluded files have stored content", n)
	}
	var content string
	if err := db.QueryRow(`SELECT b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash WHERE f.path = 'src/config.ts'`).Scan(&content); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(content, "AKIA") || strings.Contains(content, "hunter2") || !strings.Contains(content, "«SECRET:aws_access_key»") {
		t.Errorf("config.ts not masked: %q", content)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM code_fts WHERE code_fts MATCH 'hunter2'`); n != 0 {
		t.Error("secret found in code_fts")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM code_fts WHERE code_fts MATCH '"function f"'`); n != 2 {
		t.Errorf("fts hits for a.ts+b.ts = %d, want 2", n)
	}
	var lang string
	var lines int
	if err := db.QueryRow(`SELECT lang, lines FROM files WHERE snapshot_id = ? AND path = 'src/a.ts'`, snapID).Scan(&lang, &lines); err != nil || lang != "typescript" || lines != 3 {
		t.Errorf("a.ts lang=%q lines=%d err=%v", lang, lines, err)
	}
}

func equalCounts(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// A new commit makes a new snapshot; code_fts then only has the newest one.
func TestNewCommitReplacesSearchIndex(t *testing.T) {
	ctx := context.Background()
	app, _ := fixture(t)
	db := openDB(t)
	src, _, err := git.Register(ctx, db, "ws", app)
	if err != nil {
		t.Fatal(err)
	}
	first, err := Take(ctx, db, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	write(t, app, "src/c.ts", "export const c = 3\n")
	gitRun(t, app, "add", "-A")
	gitRun(t, app, "commit", "-q", "-m", "c")
	second, err := Take(ctx, db, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if second.Skipped || second.SnapshotID == first.SnapshotID || second.Files != first.Files+1 {
		t.Fatalf("second = %+v", second)
	}
	stored := count(t, db, `SELECT COUNT(*) FROM files WHERE snapshot_id = ? AND excluded_reason IS NULL`, second.SnapshotID)
	if n := count(t, db, `SELECT COUNT(*) FROM code_fts`); n != stored {
		t.Errorf("code_fts rows = %d, want only the newest snapshot's %d", n, stored)
	}
}

// An unfinished snapshot (a crash mid-run) is deleted and redone.
func TestUnfinishedSnapshotIsRedone(t *testing.T) {
	ctx := context.Background()
	app, _ := fixture(t)
	db := openDB(t)
	src, _, err := git.Register(ctx, db, "ws", app)
	if err != nil {
		t.Fatal(err)
	}
	commit, _, err := git.Head(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('old', ?, ?, 'x', ?, 'running')`,
		src.ID, commit, AnalyzerVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO files (snapshot_id, path, content_hash) VALUES ('old', 'partial.ts', 'h')`); err != nil {
		t.Fatal(err)
	}
	res, err := Take(ctx, db, src.ID)
	if err != nil || res.Skipped || res.SnapshotID == "old" {
		t.Fatalf("take: %+v err=%v", res, err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM files WHERE path = 'partial.ts'`); n != 0 {
		t.Error("partial rows of the unfinished snapshot remain")
	}
}

// Sync through the job queue twice: the second sync reuses the done jobs.
func TestSyncJobsAreIdempotent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	app, lib := fixture(t)
	db := openDB(t)
	for _, p := range []string{app, lib} {
		if _, _, err := git.Register(ctx, db, "ws", p); err != nil {
			t.Fatal(err)
		}
	}
	runner := jobs.NewRunner(db, map[string]jobs.Handler{JobKind: JobHandler}, 2)
	if err := runner.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runner.Stop()
	var firstIDs []string
	for round := range 2 {
		js, err := Sync(ctx, db, runner, "ws")
		if err != nil || len(js) != 2 {
			t.Fatalf("sync: %d jobs err=%v", len(js), err)
		}
		ids := []string{js[0].ID, js[1].ID}
		done, err := runner.Wait(ctx, ids)
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range done {
			if j.State != jobs.Done {
				t.Fatalf("job %+v", j)
			}
		}
		if round == 0 {
			firstIDs = ids
		} else if ids[0] != firstIDs[0] || ids[1] != firstIDs[1] {
			t.Errorf("second sync made new jobs %v, want %v", ids, firstIDs)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM snapshots WHERE status = 'done'`); n != 2 {
		t.Errorf("snapshots = %d, want 2", n)
	}
	list, err := List(ctx, db)
	if err != nil || len(list) != 2 {
		t.Fatalf("list: %d err=%v", len(list), err)
	}
}

// After the extractor version moves, a sync of sources whose tips have not
// moved still runs their snapshot jobs again: they reuse the snapshots and
// queue extract jobs at the current version, so no source keeps an index
// of the old version (the HTTP links read only current-version indexes).
func TestSyncReextractsAfterExtractorUpgrade(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	app, lib := fixture(t)
	db := openDB(t)
	for _, p := range []string{app, lib} {
		if _, _, err := git.Register(ctx, db, "ws", p); err != nil {
			t.Fatal(err)
		}
	}
	runner := jobs.NewRunner(db, map[string]jobs.Handler{JobKind: JobHandler}, 2)
	if err := runner.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runner.Stop()
	syncAll := func() []string {
		t.Helper()
		js, err := Sync(ctx, db, runner, "ws")
		if err != nil || len(js) != 2 {
			t.Fatalf("sync: %d jobs err=%v", len(js), err)
		}
		ids := []string{js[0].ID, js[1].ID}
		if _, err := runner.Wait(ctx, ids); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	// the first sync and its extractions ran under an older extractor
	extractVersion = "older"
	first := syncAll()
	extractVersion = extract.Version
	if _, err := db.Exec(`UPDATE jobs SET input_hash = input_hash || '-older', state = ? WHERE kind = ?`,
		jobs.Done, extract.JobKind); err != nil {
		t.Fatal(err)
	}
	second := syncAll()
	if second[0] == first[0] || second[1] == first[1] {
		t.Fatalf("sync after the upgrade reused the old jobs %v", second)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM snapshots WHERE status = 'done'`); n != 2 {
		t.Errorf("snapshots = %d, want 2 (reused)", n)
	}
	rows, err := db.Query(`SELECT id FROM snapshots`)
	if err != nil {
		t.Fatal(err)
	}
	var snaps []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		snaps = append(snaps, id)
	}
	rows.Close()
	for _, id := range snaps {
		if n := count(t, db, `SELECT COUNT(*) FROM jobs WHERE kind = '`+extract.JobKind+`' AND input_hash = '`+extract.InputHash(id)+`' AND state = 'queued'`); n != 1 {
			t.Errorf("snapshot %s: %d current-version extract jobs queued, want 1", id, n)
		}
	}
}

// A blob stored under older masking rules is replaced by the current masking.
func TestStaleBlobIsRemasked(t *testing.T) {
	ctx := context.Background()
	app, _ := fixture(t)
	db := openDB(t)
	src, _, err := git.Register(ctx, db, "ws", app)
	if err != nil {
		t.Fatal(err)
	}
	oid := strings.TrimSpace(gitRun(t, app, "rev-parse", "HEAD:src/config.ts"))
	if _, err := db.Exec(`INSERT INTO file_blobs (content_hash, content) VALUES (?, 'old masking')`, oid); err != nil {
		t.Fatal(err)
	}
	if _, err := Take(ctx, db, src.ID); err != nil {
		t.Fatal(err)
	}
	var content string
	if err := db.QueryRow(`SELECT content FROM file_blobs WHERE content_hash = ?`, oid).Scan(&content); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "«SECRET:aws_access_key»") {
		t.Errorf("blob not re-masked: %q", content)
	}
}

// TestSyncSkipsMissingFolder: an enabled source whose folder is gone is
// skipped with last_error; the other repository is still snapshotted, and the
// error clears once the folder is back.
func TestSyncSkipsMissingFolder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	app, lib := fixture(t)
	db := openDB(t)
	for _, p := range []string{app, lib} {
		if _, _, err := git.Register(ctx, db, "ws", p); err != nil {
			t.Fatal(err)
		}
	}
	runner := jobs.NewRunner(db, map[string]jobs.Handler{JobKind: JobHandler}, 2)
	if err := runner.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runner.Stop()
	moved := lib + ".moved"
	if err := os.Rename(lib, moved); err != nil {
		t.Fatal(err)
	}
	js, err := Sync(ctx, db, runner, "ws")
	var skipped *SkippedError
	if !errors.As(err, &skipped) || len(skipped.Sources) != 1 || skipped.Sources[0] != "lib" || len(js) != 1 {
		t.Fatalf("sync: %d jobs err=%v", len(js), err)
	}
	if got := err.Error(); got != "Folder not found or not a git repository: lib" {
		t.Errorf("skipped line %q", got)
	}
	if done, err := runner.Wait(ctx, []string{js[0].ID}); err != nil || done[0].State != jobs.Done {
		t.Fatalf("app job %+v %v", done, err)
	}
	var lastErr sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT last_error FROM sources WHERE name = 'lib'`).Scan(&lastErr); err != nil || lastErr.String != "Folder not found or not a git repository" {
		t.Fatalf("lib last_error %q %v", lastErr.String, err)
	}
	if err := os.Rename(moved, lib); err != nil {
		t.Fatal(err)
	}
	if js, err := Sync(ctx, db, runner, "ws"); err != nil || len(js) != 2 {
		t.Fatalf("after the folder is back: %d %v", len(js), err)
	}
	if err := db.QueryRowContext(ctx, `SELECT last_error FROM sources WHERE name = 'lib'`).Scan(&lastErr); err != nil || lastErr.Valid {
		t.Fatalf("last_error not cleared: %q %v", lastErr.String, err)
	}
}
