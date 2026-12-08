package linkchain

import (
	"context"
	"database/sql"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/store"
	wsmig "github.com/forgen-team/atlas/migrations/workspace"
)

func openWS(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(context.Background(), wsmig.Files); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st.DB()
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestIssueKeys(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"SHOP-123 fix", []string{"SHOP-123"}},
		{"feature/SHOP-12-foo and SHOP-12 again", []string{"SHOP-12"}},
		{"SHOP-1,SHOP-2 (AB2-30)", []string{"SHOP-1", "SHOP-2", "AB2-30"}},
		{"UTF-8 and SHA-256 and xSHOP-5 and shop-5 and A-1", nil},
	}
	for _, tc := range cases {
		if got := IssueKeys(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("IssueKeys(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
	if got := prNumbers("Merged in feature/x (pull request #42)\n\nfix (#7)"); !slices.Equal(got, []string{"42", "7"}) {
		t.Errorf("prNumbers = %v", got)
	}
}

func rows(t *testing.T, db *sql.DB, q string) []string {
	t.Helper()
	r, err := db.Query(q)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var out []string
	for r.Next() {
		var s string
		if err := r.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return out
}

func TestRunLinksPRsToIssuesAndCommitsIdempotently(t *testing.T) {
	ctx := context.Background()
	db := openWS(t)

	repo := t.TempDir()
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "remote", "add", "origin", "git@bitbucket.org:acme/myrepo.git")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "first")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "Merged in feature/SHOP-10-x (pull request #1)\n\nSHOP-77 done")
	full := gitIn(t, repo, "rev-parse", "HEAD")
	gsrc, _, err := git.Register(ctx, db, "ws1", repo)
	if err != nil {
		t.Fatal(err)
	}

	bb, err := connector.AddSource(ctx, db, "ws1", "bitbucket", "bb", map[string]string{"workspace": "acme"}, "")
	if err != nil {
		t.Fatal(err)
	}
	pr := func(n, repoName, title, branch, merge string) connector.Item {
		return connector.Item{Kind: "pr", ExternalID: repoName + "#" + n, Title: title, Body: "state: MERGED\n\nsee ABC-5",
			Meta: map[string]any{"repo": repoName, "source_branch": branch, "merge_commit": merge}}
	}
	if _, err := connector.Upsert(ctx, db, bb.ID, []connector.Item{
		pr("1", "myrepo", "SHOP-9 fix payment", "feature/SHOP-10-x", full[:12]),
		pr("2", "myrepo", "no key", "hotfix", "deadbeef0000"),
		pr("3", "elsewhere", "SHOP-9 again", "x", full[:12]),
	}); err != nil {
		t.Fatal(err)
	}

	res, err := Run(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	want := Result{PRs: 3, IssueLinks: 6, MergeCommits: 3, MergeLinked: 1, MergeFromGit: 1, MergeMissing: 1, MergeNoSource: 1, New: 6 + 1}
	if res != want {
		t.Fatalf("result = %+v\nwant     %+v", res, want)
	}
	if got := rows(t, db, `SELECT to_id FROM links WHERE rel='merged_as' AND method='static'`); !slices.Equal(got, []string{gsrc.ID + ":" + full}) {
		t.Fatalf("merged_as = %v", got)
	}
	if got := rows(t, db, `SELECT DISTINCT to_id FROM links WHERE to_kind='issue_key' ORDER BY 1`); !slices.Equal(got, []string{"ABC-5", "SHOP-10", "SHOP-9"}) {
		t.Fatalf("issue keys = %v", got)
	}

	again, err := Run(ctx, db)
	if err != nil || again.New != 0 {
		t.Fatalf("second run: %+v, %v", again, err)
	}

	// The history pass fills commits: the lookup moves to the table and the
	// commit message links back to the PR and to its keys.
	if _, err := db.Exec(`INSERT INTO commits (sha, source_id, authored_at, message, is_merge, files_changed) VALUES (?, ?, '2026-09-01T00:00:00.000Z', ?, 1, 0)`,
		full, gsrc.ID, "Merged in feature/SHOP-10-x (pull request #1)\n\nSHOP-77 done"); err != nil {
		t.Fatal(err)
	}
	res, err = Run(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if res.MergeFromHistory != 1 || res.MergeFromGit != 0 || res.CommitLinks != 3 || res.New != 3 {
		t.Fatalf("after history: %+v", res)
	}
	if got := rows(t, db, `SELECT to_id FROM links WHERE from_kind='commit' AND to_kind='issue_key'`); !slices.Equal(got, []string{"SHOP-10", "SHOP-77"}) {
		t.Fatalf("commit issue keys = %v", got)
	}
	if n := rows(t, db, `SELECT count(*) FROM links WHERE from_kind='commit' AND to_kind='pr' AND method='text_ref'`); n[0] != "1" {
		t.Fatalf("commit → pr links = %v", n)
	}
}

func TestAfterPullRunsLinkChainOnlyAfterSuccess(t *testing.T) {
	ctx := context.Background()
	db := openWS(t)
	ok := AfterPull(func(context.Context, *sql.DB, jobs.Job) (any, error) { return map[string]int{"inserted": 2}, nil })
	out, err := ok(ctx, db, jobs.Job{})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	if !strings.Contains(string(raw), `"pull":{"inserted":2}`) || !strings.Contains(string(raw), `"links":`) {
		t.Fatalf("result = %s", raw)
	}
	failing := AfterPull(func(context.Context, *sql.DB, jobs.Job) (any, error) { return nil, context.Canceled })
	if _, err := failing(ctx, db, jobs.Job{}); err == nil {
		t.Fatal("pull error must pass through")
	}
}
