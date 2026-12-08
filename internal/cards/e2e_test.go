package cards_test

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

const e2eFile = "src/session.ts"

const e2eV1 = `// 세션 설정
export const SESSION_TIMEOUT_MIN = 30

export function isExpired(minutes: number): boolean {
  return minutes > SESSION_TIMEOUT_MIN
}
`

func gitCommit(t *testing.T, dir, content string) {
	t.Helper()
	p := filepath.Join(dir, e2eFile)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

// syncAndWait runs a sync through the real job queue and waits until no job
// of a handled kind (snapshot → extract → reanchor) is left to run.
func syncAndWait(ctx context.Context, t *testing.T, db *sql.DB, runner *jobs.Runner) {
	t.Helper()
	if _, err := snapshot.Sync(ctx, db, runner, "ws1"); err != nil {
		t.Fatal(err)
	}
	kinds := `('` + snapshot.JobKind + `','` + extract.JobKind + `','` + cards.ReanchorJobKind + `')`
	for {
		var pending, failed int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE state IN ('queued','running')), COUNT(*) FILTER (WHERE state = 'failed')
			FROM jobs WHERE kind IN `+kinds).Scan(&pending, &failed); err != nil {
			t.Fatal(err)
		}
		if failed > 0 {
			list, _ := jobs.List(ctx, db, 20)
			t.Fatalf("a job failed: %+v", list)
		}
		if pending == 0 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("jobs did not finish")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// S18 (DESIGN §10): a confirmed code-backed claim comes back to the review
// queue as needs_recheck with the diff once the code changes — all through
// the real pipeline: git → sync → snapshot → extract → reanchor → review queue.
func TestRecheckLoopEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	runner := jobs.NewRunner(db, map[string]jobs.Handler{
		snapshot.JobKind: snapshot.JobHandler, extract.JobKind: extract.JobHandler, cards.ReanchorJobKind: cards.ReanchorJob,
	}, 2)
	if err := runner.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runner.Stop()

	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	gitCommit(t, repo, e2eV1)
	if _, _, err := git.Register(ctx, db, "ws1", repo); err != nil {
		t.Fatal(err)
	}
	syncAndWait(ctx, t, db, runner)

	// The extractor found the constant: cite it as code evidence.
	var snap, symbolPath string
	var line int
	if err := db.QueryRowContext(ctx, `SELECT f.snapshot_id, y.symbol_path, y.start_line FROM symbols y JOIN files f ON f.id = y.file_id
		WHERE f.path = ? AND y.name = 'SESSION_TIMEOUT_MIN'`, e2eFile).Scan(&snap, &symbolPath, &line); err != nil {
		t.Fatalf("extracted symbol: %v", err)
	}
	ev, err := evidence.CodeSpan(ctx, db, "ws1", snap, e2eFile, line, line, symbolPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := evidence.Save(ctx, db, &ev); err != nil {
		t.Fatal(err)
	}
	created, err := cards.Create(ctx, db, cards.NewCard{WorkspaceID: "ws1", Kind: "policy", Title: "세션 만료", Origin: "extracted",
		Claims: []cards.NewClaim{{Text: "세션은 30분 뒤 만료된다(`SESSION_TIMEOUT_MIN`).", EvidenceIDs: []string{ev.ID}}}})
	if err != nil {
		t.Fatal(err)
	}
	claim := created.Card.Claims[0]
	if claim.Grade != evidence.GradeCode {
		t.Fatalf("claim grade %s, want code", claim.Grade)
	}
	if _, err := cards.Review(ctx, db, claim.ID, cards.VerdictConfirmed, "코드 봄"); err != nil {
		t.Fatal(err)
	}

	// Change the constant (and push it down a line) in a new commit, sync again.
	gitCommit(t, repo, "import x from 'x'\n"+strings.Replace(e2eV1, "= 30", "= 60", 1))
	syncAndWait(ctx, t, db, runner)

	items, err := review.Queue(ctx, db, review.TabRecheck)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Claim == nil || items[0].Claim.ID != claim.ID || items[0].Recheck == nil {
		t.Fatalf("recheck queue %+v, want the confirmed claim", items)
	}
	it := items[0]
	if it.Claim.Status != cards.NeedsRecheck || it.Recheck.Reason != cards.ReasonSpanChanged {
		t.Errorf("item status %s reason %s", it.Claim.Status, it.Recheck.Reason)
	}
	for _, want := range []string{"- export const SESSION_TIMEOUT_MIN = 30", "+ export const SESSION_TIMEOUT_MIN = 60"} {
		if !strings.Contains(it.Recheck.Diff, want) {
			t.Errorf("diff %q lacks %q", it.Recheck.Diff, want)
		}
	}
	moved, err := evidence.Get(ctx, db, ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if moved.Locator.StartLine != line+1 || moved.Anchor.SymbolPath != symbolPath || moved.State != evidence.StateChanged {
		t.Errorf("evidence after reanchor: line %d symbol %s state %s", moved.Locator.StartLine, moved.Anchor.SymbolPath, moved.State)
	}
}
