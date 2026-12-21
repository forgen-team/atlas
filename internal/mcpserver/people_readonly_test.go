package mcpserver

import (
	"database/sql"
	"strings"
	"testing"
	"time"
)

// A feature someone changed lately brings that person's latest commit into
// the pack. The pack only reads: saving that evidence broke ask and
// impact(task) here, where the workspace is opened query_only.
func TestRecentCommitsStayReadOnly(t *testing.T) {
	f := newFixture(t)
	f.write(t, func(db *sql.DB) {
		at := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02T15:04:05Z")
		mustExec(t, db, `INSERT INTO identities (id, workspace_id, display_name) VALUES ('IR', ?, 'Erin')`, wsID)
		mustExec(t, db, `INSERT INTO commits (sha, source_id, author_identity, authored_at, message, is_merge, files_changed)
			SELECT 'c-recent', id, 'IR', ?, 'fix', 0, 1 FROM sources`, at)
		mustExec(t, db, `INSERT INTO commit_files (source_id, sha, path, added, deleted)
			SELECT DISTINCT s.source_id, 'c-recent', sf.path, 1, 0 FROM files sf JOIN snapshots s ON s.id = sf.snapshot_id`)
	})
	cs := connect(t, Options{DataDir: f.dir})
	_, body := call(t, cs, "ask", map[string]any{"question": "결제는 어떻게 동작해?", "ai": false, "limit": 50})
	if got := items(t, body, "evidence"); !strings.Contains(got, "Erin") {
		t.Errorf("the pack has no recent committer, so this test checks nothing: %s", got)
	}
	call(t, cs, "impact", map[string]any{"task": "결제 금액 계산 바꾸기"})
}
