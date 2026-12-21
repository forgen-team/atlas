package coverage

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(context.Background(), wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	return st.DB()
}

func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func source(t *testing.T, db *sql.DB, id, name string) {
	exec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, 'ws', 'git', ?, '{}')`, id, name)
}

func synced(t *testing.T, db *sql.DB, id, at string) {
	exec(t, db, `UPDATE sources SET last_ok_at = ? WHERE id = ?`, at, id)
}

func snapshot(t *testing.T, db *sql.DB, id, sourceID, commit, committedAt, takenAt, subs string, extracted bool) {
	exec(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, committed_at, taken_at, analyzer_version, submodules_json, status)
		VALUES (?, ?, ?, ?, ?, 'v', ?, 'done')`, id, sourceID, commit, committedAt, takenAt, subs)
	if extracted {
		exec(t, db, `INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES (?, 'v', ?, '{}')`, id, takenAt)
	}
}

var now = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

// TestForSnapshots: a linked submodule and an embedded one were read; a
// submodule with neither is unseen, named by its URL, once per name and not
// when another read snapshot embeds it or it is a read repository. Repos run
// least lately synced first; an old commit synced lately is not stale.
func TestForSnapshots(t *testing.T) {
	db := openDB(t)
	source(t, db, "s-be", "internal-erp-backend")
	source(t, db, "s-fe", "internal-erp-frontend")
	source(t, db, "s-ut", "internal-erp-utilities")
	source(t, db, "s-app", "desktop-app")
	source(t, db, "s-spec", "specs")
	synced(t, db, "s-be", "2026-12-10T01:00:00.000Z")
	synced(t, db, "s-fe", "2026-12-09T01:00:00.000Z")
	synced(t, db, "s-app", "2026-12-10T02:00:00.000Z")
	synced(t, db, "s-spec", "2026-12-10T03:00:00.000Z")
	snapshot(t, db, "sn-be", "s-be", "c2e4bcc0123456789abcdef0123456789abcdef0", "2026-04-08T10:00:00+09:00", "2026-12-01T00:00:00.000Z",
		`[{"path":"utilities","commit":"aaa","url":"git@bitbucket.org:medi/internal-erp-utilities.git"},`+
			`{"path":"libs/shared","commit":"bbb","url":"https://bitbucket.org/medi/shared.git","linkedSourceId":"s-ut"},`+
			`{"path":"vendor/emb","commit":"ccc","url":"https://bitbucket.org/medi/emb.git","embedded":true}]`, true)
	snapshot(t, db, "sn-fe", "s-fe", "1234567890", "2026-12-09T10:00:00+09:00", "2026-12-09T02:00:00.000Z",
		`[{"path":"utils","commit":"ddd"},{"path":"apps/web/utilities","commit":"aaa","url":"git@bitbucket.org:medi/internal-erp-utilities.git"},`+
			`{"path":"vendor/emb2","commit":"eee","url":"git@bitbucket.org:medi/emb.git"}]`, true)
	snapshot(t, db, "sn-app", "s-app", "5555555eee", "2026-07-27T10:00:00+09:00", "2026-07-28T00:00:00.000Z",
		`[{"path":"lib/utilities","commit":"fff","url":"git@bitbucket.org:medi/internal-erp-utilities.git","embedded":true}]`, true)
	snapshot(t, db, "sn-spec", "s-spec", "6666666fff", "2026-05-13T10:00:00+09:00", "2026-05-14T00:00:00.000Z",
		`[{"path":"repos/internal-erp-frontend","commit":"ggg","url":"git@bitbucket.org:medi/internal-erp-frontend.git"},`+
			`{"path":"repos/chat","commit":"hhh","url":"git@bitbucket.org:medi/chat.git"}]`, true)
	c, err := ForSnapshots(context.Background(), db, []string{"sn-fe", "sn-be", "", "sn-be", "missing", "sn-app", "sn-spec"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if c == nil || len(c.Repos) != 4 {
		t.Fatalf("coverage %+v", c)
	}
	order := []string{"internal-erp-frontend", "internal-erp-backend", "desktop-app", "specs"}
	for i, name := range order {
		if c.Repos[i].Name != name {
			t.Errorf("repos[%d] = %s, want %s (least lately synced first)", i, c.Repos[i].Name, name)
		}
	}
	if r := c.Repos[1]; r.Commit != "c2e4bcc" || r.CommittedAt != "2026-04-08T10:00:00+09:00" || r.SyncedAt != "2026-12-10T01:00:00.000Z" {
		t.Errorf("backend %+v", r)
	}
	if r := c.Repos[0]; r.Commit != "1234567" {
		t.Errorf("frontend %+v", r)
	}
	// utilities: embedded in desktop-app. emb: embedded in backend.
	// repos/internal-erp-frontend: a read repository.
	want := []Submodule{
		{Repo: "internal-erp-frontend", Path: "utils", Name: "utils"},
		{Repo: "specs", Path: "repos/chat", Name: "chat"},
	}
	if len(c.Unseen) != len(want) {
		t.Fatalf("unseen %+v", c.Unseen)
	}
	for i := range want {
		if c.Unseen[i] != want[i] {
			t.Errorf("unseen[%d] = %+v, want %+v", i, c.Unseen[i], want[i])
		}
	}
	if c.Oldest != "2026-12-09T01:00:00.000Z" || c.Stale {
		t.Errorf("oldest %q stale %v: every read repository was synced this week", c.Oldest, c.Stale)
	}
	synced(t, db, "s-app", "2026-11-01T00:00:00.000Z")
	c, err = ForSnapshots(context.Background(), db, []string{"sn-fe", "sn-be", "sn-app"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if c.Repos[0].Name != "desktop-app" || c.Oldest != "2026-11-01T00:00:00.000Z" || !c.Stale {
		t.Errorf("not synced for weeks: %+v", c)
	}
	// Without the specs snapshot, utilities is still embedded in desktop-app.
	for _, u := range c.Unseen {
		if u.Name == "internal-erp-utilities" {
			t.Errorf("utilities unseen: %+v", c.Unseen)
		}
	}
}

// TestForSnapshotsNone: no known snapshot → nil (the screen shows nothing).
func TestForSnapshotsNone(t *testing.T) {
	db := openDB(t)
	for _, ids := range [][]string{nil, {""}, {"missing"}} {
		c, err := ForSnapshots(context.Background(), db, ids, now)
		if err != nil || c != nil {
			t.Errorf("%v: %+v %v", ids, c, err)
		}
	}
}

// TestStaleBoundary: synced exactly StaleAfter ago is not stale, a second
// more is; a repository never checked against origin is stale.
func TestStaleBoundary(t *testing.T) {
	at := now.Add(-StaleAfter)
	for _, tc := range []struct {
		synced string
		stale  bool
		oldest bool
	}{
		{at.Format(time.RFC3339), false, true},
		{at.Add(-time.Second).Format(time.RFC3339), true, true},
		{now.Format(time.RFC3339), false, true},
		{"", true, false},
	} {
		c := &Coverage{Repos: []Repo{{Name: "a", SyncedAt: tc.synced, CommittedAt: "2020-01-01T00:00:00Z"}}}
		finish(c, now)
		if c.Stale != tc.stale || (c.Oldest != "") != tc.oldest {
			t.Errorf("%q: stale %v oldest %q", tc.synced, c.Stale, c.Oldest)
		}
	}
	// A never checked repo comes first (oldest commit first) and makes it stale.
	c := &Coverage{Repos: []Repo{
		{Name: "b", SyncedAt: now.Format(time.RFC3339)},
		{Name: "c", CommittedAt: "2026-12-01T00:00:00Z"},
		{Name: "a", CommittedAt: "2026-04-08T00:00:00Z"},
	}}
	finish(c, now)
	if c.Repos[0].Name != "a" || c.Repos[1].Name != "c" || c.Repos[2].Name != "b" || !c.Stale || c.Oldest != "" {
		t.Errorf("never checked first: %+v", c)
	}
}

// TestAsOf: an impact run's coverage is the newest extracted snapshot of
// each enabled source taken at or before the run — not a later one, not an
// unextracted one, not a disabled source's.
func TestAsOf(t *testing.T) {
	db := openDB(t)
	source(t, db, "s-be", "be")
	synced(t, db, "s-be", "2026-12-09T00:00:00.000Z")
	source(t, db, "s-off", "off")
	exec(t, db, `UPDATE sources SET enabled = 0 WHERE id = 's-off'`)
	snapshot(t, db, "old", "s-be", "1111111aaa", "2026-11-01T00:00:00Z", "2026-11-02T00:00:00.000Z", `[]`, true)
	snapshot(t, db, "new", "s-be", "2222222bbb", "2026-12-08T00:00:00Z", "2026-12-09T00:00:00.000Z", `[]`, true)
	snapshot(t, db, "off", "s-off", "3333333ccc", "2026-11-01T00:00:00Z", "2026-11-02T00:00:00.000Z", `[]`, true)
	c, err := AsOf(context.Background(), db, "2026-12-01T00:00:00.000Z", now)
	if err != nil {
		t.Fatal(err)
	}
	// The run read an older snapshot than the newest: when it was checked
	// against origin is unknown, so it is not given today's sync.
	if c == nil || len(c.Repos) != 1 || c.Repos[0].Commit != "1111111" || c.Repos[0].SyncedAt != "" || !c.Stale {
		t.Fatalf("as of 12-01: %+v", c)
	}
	c, err = AsOf(context.Background(), db, "2026-12-10T00:00:00.000Z", now)
	if err != nil {
		t.Fatal(err)
	}
	if c == nil || len(c.Repos) != 1 || c.Repos[0].Commit != "2222222" || c.Stale {
		t.Fatalf("as of 12-10: %+v", c)
	}
	// Before any snapshot, or with no time: nothing.
	for _, at := range []string{"2026-10-01T00:00:00.000Z", ""} {
		if c, err := AsOf(context.Background(), db, at, now); err != nil || c != nil {
			t.Errorf("as of %q: %+v %v", at, c, err)
		}
	}
	// The newest snapshot not extracted yet: the run walked none of that source.
	snapshot(t, db, "raw", "s-be", "4444444ddd", "2026-12-09T00:00:00Z", "2026-12-09T12:00:00.000Z", `[]`, false)
	if c, err := AsOf(context.Background(), db, "2026-12-10T00:00:00.000Z", now); err != nil || c != nil {
		t.Errorf("unextracted newest: %+v %v", c, err)
	}
}
