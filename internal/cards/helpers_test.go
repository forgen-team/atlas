package cards

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

const ws = "ws1"

var ctx = context.Background()

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	return st.DB()
}

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) sql.Result {
	t.Helper()
	res, err := db.Exec(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return res
}

func addSource(t *testing.T, db *sql.DB, kind, name string) string {
	t.Helper()
	sid := id.New()
	mustExec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, ?, ?, '{}')`, sid, ws, kind, name)
	return sid
}

// sym is a symbols row of a test snapshot.
type sym struct {
	path, name string
	start, end int
}

// putSnapshot stores a done snapshot with files and symbols, as S3/S4 would.
func putSnapshot(t *testing.T, db *sql.DB, sourceID, commit string, files map[string]string, syms []sym) string {
	t.Helper()
	time.Sleep(2 * time.Millisecond) // distinct taken_at
	snapID := id.New()
	mustExec(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, ?, ?, 't', 'done')`,
		snapID, sourceID, commit, id.Now())
	fileIDs := map[string]int64{}
	for path, content := range files {
		sum := sha256.Sum256([]byte(content))
		hash := hex.EncodeToString(sum[:])
		mustExec(t, db, `INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, content)
		res := mustExec(t, db, `INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, 'typescript', ?, ?)`,
			snapID, path, strings.Count(content, "\n"), hash)
		fileIDs[path], _ = res.LastInsertId()
	}
	for _, s := range syms {
		mustExec(t, db, `INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (?, 'function', ?, ?, ?, ?, '')`,
			fileIDs[s.path], s.name, s.path+"#"+s.name, s.start, s.end)
	}
	return snapID
}

func codeEvidence(t *testing.T, db *sql.DB, snapID, path string, start, end int, symbolPath string) evidence.Evidence {
	t.Helper()
	ev, err := evidence.CodeSpan(ctx, db, ws, snapID, path, start, end, symbolPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := evidence.Save(ctx, db, &ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

func createCard(t *testing.T, db *sql.DB, kind, title string, claims ...NewClaim) Created {
	t.Helper()
	c, err := Create(ctx, db, NewCard{WorkspaceID: ws, Kind: kind, Title: title, Origin: "extracted", Claims: claims})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func review(t *testing.T, db *sql.DB, claimID, verdict string) Claim {
	t.Helper()
	c, err := Review(ctx, db, claimID, verdict, "")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func claim(t *testing.T, db *sql.DB, claimID string) Claim {
	t.Helper()
	c, err := GetClaim(ctx, db, claimID)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func getEvidence(t *testing.T, db *sql.DB, evID string) evidence.Evidence {
	t.Helper()
	ev, err := evidence.Get(ctx, db, evID)
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

type event struct{ reason, before, after, diff string }

func events(t *testing.T, db *sql.DB, claimID string) []event {
	t.Helper()
	rows, err := db.Query(`SELECT reason, COALESCE(before_ref,''), COALESCE(after_ref,''), COALESCE(diff,'') FROM recheck_events WHERE claim_id = ? ORDER BY id`, claimID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []event
	for rows.Next() {
		var e event
		if err := rows.Scan(&e.reason, &e.before, &e.after, &e.diff); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}
