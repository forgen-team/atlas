package mcpserver

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func indexedOf(t *testing.T, body map[string]any) map[string]indexedSource {
	t.Helper()
	raw, err := json.Marshal(body["indexedSources"])
	if err != nil {
		t.Fatal(err)
	}
	var l []indexedSource
	if err := json.Unmarshal(raw, &l); err != nil {
		t.Fatalf("indexedSources: %v (%s)", err, raw)
	}
	out := map[string]indexedSource{}
	for _, x := range l {
		out[x.Source] = x
	}
	return out
}

func TestHeaderListsIndexedCommits(t *testing.T) {
	f := newFixture(t)
	cs := connect(t, Options{DataDir: f.dir})
	_, body := call(t, cs, "find_code", map[string]any{"query": "결제"})
	got := indexedOf(t, body)
	if len(got) != 3 {
		t.Fatalf("want the 3 git sources (no document source), got %v", got)
	}
	if a := got["auth"]; a.Commit != "a1b2c3d4e5f6" || a.IndexedAt != "2026-11-30T00:00:00Z" || a.SnapshotAt == "" {
		t.Errorf("auth = %+v", a)
	}
	if a := got["orbit-api"]; a.Commit != "c3d4e5f9a" || a.IndexedAt != "2026-11-26T00:00:00Z" || a.SnapshotAt != "2026-11-26T00:00:00Z" {
		t.Errorf("orbit-api = %+v", a)
	}
	if _, ok := got["wiki"]; ok {
		t.Error("a document source has no commit and must not be listed")
	}

	// The app pins a newer commit while the server runs; its index is not
	// done yet. The next answer shows the new commit without indexedAt.
	f.write(t, func(db *sql.DB) {
		mustExec(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, committed_at, taken_at, analyzer_version, status)
			SELECT 'SN_NEW', id, 'ffff0001', '2026-12-01T09:00:00Z', '2099-01-01T00:00:00Z', 't', 'done' FROM sources WHERE name = 'auth'`)
	})
	_, body = call(t, cs, "business_rules", map[string]any{})
	a := indexedOf(t, body)["auth"]
	if a.Commit != "ffff0001" || a.CommittedAt != "2026-12-01T09:00:00Z" || a.IndexedAt != "" {
		t.Errorf("after a new snapshot, auth = %+v", a)
	}
}

// emptyWorkspace is a migrated workspace database with two code sources and
// a document source, none of them collected yet.
func emptyWorkspace(t *testing.T) (*sql.DB, func(q string, args ...any)) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(bg, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) { mustExec(t, st.DB(), q, args...) }
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S_WEB', 'W', 'git', 'web', '{}')`)
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S_API', 'W', 'github', 'api', '{}')`)
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S_DOC', 'W', 'confluence', 'docs', '{}')`)
	return st.DB(), exec
}

// No source has a finished snapshot: the head has no indexedSources key and
// no note (nothing failed).
func TestHeaderWithoutSnapshots(t *testing.T) {
	db, exec := emptyWorkspace(t)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('P1', 'S_WEB', 'aaaa', '2026-12-01T00:00:00Z', 't', 'running')`)
	h := &wsHandle{info: workspaceInfo{Name: "w"}, db: db, notes: []string{"kept"}}
	hd := h.header(bg)
	if hd.IndexedSources != nil || len(hd.Notes) != 1 || hd.Notes[0] != "kept" {
		t.Fatalf("header = %+v", hd)
	}
	raw, err := json.Marshal(hd)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "indexedSources") {
		t.Errorf("an empty list must be left out: %s", raw)
	}
}

// Several sources: one entry each, sorted by name, from the latest finished
// snapshot (a newer running or failed one does not count), indexedAt only
// for an index of this extract version.
func TestHeaderSeveralSources(t *testing.T) {
	db, exec := emptyWorkspace(t)
	snap := func(id, src, sha, committed, taken, status string) {
		exec(`INSERT INTO snapshots (id, source_id, commit_sha, committed_at, taken_at, analyzer_version, status) VALUES (?, ?, ?, NULLIF(?, ''), ?, 't', ?)`,
			id, src, sha, committed, taken, status)
	}
	snap("W1", "S_WEB", "web1", "2026-11-01T00:00:00Z", "2026-11-02T00:00:00Z", "done")
	snap("W2", "S_WEB", "web2", "2026-11-03T00:00:00Z", "2026-11-04T00:00:00Z", "done")
	snap("W3", "S_WEB", "web3", "2026-11-05T00:00:00Z", "2026-11-06T00:00:00Z", "failed")
	snap("A1", "S_API", "api1", "", "2026-11-04T00:00:00Z", "done")
	exec(`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('W2', ?, '2026-11-04T01:00:00Z', '{}')`, extract.Version)
	exec(`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('A1', 'old', '2026-11-04T01:00:00Z', '{}')`)

	h := &wsHandle{info: workspaceInfo{Name: "w"}, db: db}
	got := h.header(bg).IndexedSources
	want := []indexedSource{
		{Source: "api", Commit: "api1", SnapshotAt: "2026-11-04T00:00:00Z"},
		{Source: "web", Commit: "web2", CommittedAt: "2026-11-03T00:00:00Z", SnapshotAt: "2026-11-04T00:00:00Z", IndexedAt: "2026-11-04T01:00:00Z"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("indexedSources\n got %+v\nwant %+v", got, want)
	}
}

// The list cannot be read: the answer still has its head, the other notes
// stay and one more note says why.
func TestHeaderIndexReadFails(t *testing.T) {
	db, _ := emptyWorkspace(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	h := &wsHandle{info: workspaceInfo{Name: "w"}, db: db, notes: []string{"kept"}}
	hd := h.header(bg, "extra")
	if hd.Workspace != "w" || hd.IndexedSources != nil || len(hd.Notes) != 3 || hd.Notes[0] != "kept" || hd.Notes[1] != "extra" ||
		!strings.HasPrefix(hd.Notes[2], "Could not read which commits are indexed: ") {
		t.Fatalf("header = %+v", hd)
	}
}
