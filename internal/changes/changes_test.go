package changes

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/impact"
	snap "github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func route(resource string) string {
	return `import express from 'express'
const router = express.Router()
router.get('/` + resource + `', async (req, res) => { res.json(await db.query('select * from ` + resource + `')) })
router.post('/` + resource + `', async (req, res) => { res.json(await db.query('insert into ` + resource + ` values (?)', [req.body])) })
export default router
`
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func collect(t *testing.T, ctx context.Context, d *sql.DB, sourceID string) {
	t.Helper()
	s, err := snap.Take(ctx, d, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Skipped {
		if _, err := extract.Run(ctx, d, s.SnapshotID); err != nil {
			t.Fatal(err)
		}
	}
}

func names(list []Feature) string {
	var out []string
	for _, f := range list {
		out = append(out, f.ID)
	}
	return strings.Join(out, ",")
}

// TestRecord: the first collection of a repository is a start; the same
// commit again adds nothing; the next commit of the base branch is a change
// with its commits, the features it added, removed and touched, and an
// impact run — and List and Get give it back.
func TestRecord(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	d := st.DB()
	repo := filepath.Join(t.TempDir(), "shop-api")
	write(t, repo, "src/orders.ts", route("orders"))
	write(t, repo, "src/users.ts", route("users"))
	gitIn(t, repo, "init", "-q", "-b", "main")
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "first")
	src, _, err := git.Register(ctx, d, "ws", repo)
	if err != nil {
		t.Fatal(err)
	}
	// Which routes make a feature is the flow package's business: here the
	// list is given, as the features of each commit would be.
	key := func(p string) string { return src.Name + ":" + p }
	current := []flow.Feature{
		{ID: "order", Name: "주문", Files: []string{key("src/orders.ts")}},
		{ID: "user", Name: "회원", Files: []string{key("src/users.ts")}},
		{ID: "other", Name: "다른 저장소", Files: []string{"web:src/a.ts"}},
	}
	features := func(context.Context) ([]flow.Feature, error) { return current, nil }

	collect(t, ctx, d, src.ID)
	if n, err := Record(ctx, d, "ws", features); err != nil || n != 0 {
		t.Fatalf("no base branch: %d %v", n, err)
	}
	if _, err := git.SetBase(ctx, d, src.ID, "main"); err != nil {
		t.Fatal(err)
	}
	collect(t, ctx, d, src.ID)
	if n, err := Record(ctx, d, "ws", features); err != nil || n != 1 {
		t.Fatalf("first record: %d %v", n, err)
	}
	if n, err := Record(ctx, d, "ws", features); err != nil || n != 0 {
		t.Fatalf("same commit again: %d %v", n, err)
	}
	list, err := List(ctx, d)
	if err != nil || len(list) != 1 || list[0].Kind != "start" || list[0].Branch != "main" || list[0].Repo != "shop-api" {
		t.Fatalf("start row: %+v %v", list, err)
	}
	// The time shown is the commit's own time (from its snapshot), not when it was recorded.
	committedAt := func(sha string) string {
		var at string
		if err := d.QueryRowContext(ctx, `SELECT committed_at FROM snapshots WHERE commit_sha = ? LIMIT 1`, sha).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	if at := committedAt(list[0].Commit); at == "" || list[0].CommittedAt != at {
		t.Fatalf("start committedAt %q, snapshot %q", list[0].CommittedAt, at)
	}

	write(t, repo, "src/orders.ts", route("orders")+"export const pageSize = 50\n")
	write(t, repo, "src/coupons.ts", route("coupons"))
	if err := os.Remove(filepath.Join(repo, "src/users.ts")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "coupons in, users out")
	current = []flow.Feature{
		{ID: "order", Name: "주문", Files: []string{key("src/orders.ts")}},
		{ID: "coupon", Name: "쿠폰", Files: []string{key("src/coupons.ts")}},
		{ID: "other", Name: "다른 저장소", Files: []string{"web:src/a.ts"}},
	}
	collect(t, ctx, d, src.ID)
	if n, err := Record(ctx, d, "ws", features); err != nil || n != 1 {
		t.Fatalf("change record: %d %v", n, err)
	}
	list, err = List(ctx, d)
	if err != nil || len(list) != 2 || list[0].Kind != "change" {
		t.Fatalf("list: %+v %v", list, err)
	}
	if list[0].CommittedAt != committedAt(list[0].Commit) || list[1].CommittedAt != committedAt(list[1].Commit) {
		t.Fatalf("committedAt: %+v", list)
	}
	c, err := Get(ctx, d, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if c.CommitCount != 1 || len(c.Commits) != 1 || c.Commits[0].Subject != "coupons in, users out" || c.PrevCommit != list[1].Commit {
		t.Fatalf("commits: %+v", c.Summary)
	}
	if names(c.Features.Added) != "coupon" || names(c.Features.Removed) != "user" ||
		names(c.Features.Changed) != "order" || c.ImpactRunID == "" || c.Error != "" {
		t.Fatalf("features: added %s removed %s changed %s run %q err %q",
			names(c.Features.Added), names(c.Features.Removed), names(c.Features.Changed), c.ImpactRunID, c.Error)
	}
	if c.Features.Changed[0].Files[0] != key("src/orders.ts") || list[0].Added != 1 || list[0].Removed != 1 || list[0].Changed != 1 {
		t.Fatalf("changed files: %v", c.Features.Changed[0].Files)
	}
	if _, err := Get(ctx, d, "nope"); err != ErrNotFound {
		t.Fatalf("unknown id: %v", err)
	}
}

// TestCompare: a feature of both sides is changed only when the touched
// files include one of its files (before or now).
func TestCompare(t *testing.T) {
	before := []Feature{{ID: "a", Files: []string{"r:a.ts"}}, {ID: "b", Files: []string{"r:b.ts"}}, {ID: "gone", Files: []string{"r:g.ts"}}}
	now := []Feature{{ID: "a", Files: []string{"r:a.ts"}}, {ID: "b", Files: []string{"r:b2.ts"}}, {ID: "new", Files: []string{"r:n.ts"}}}
	d := Compare(before, now, map[string]bool{"r:b.ts": true, "r:n.ts": true})
	if names(d.Added) != "new" || names(d.Removed) != "gone" || names(d.Changed) != "b" || d.Changed[0].Files[0] != "r:b.ts" {
		t.Fatalf("%+v", d)
	}
}

// TestAffected: a place goes to one feature — the one whose main route is in
// its file first — so a file shared by many features counts once.
func TestAffected(t *testing.T) {
	all := []flow.Feature{
		{ID: "memo", Main: "be:GET /memos", Files: []string{"be:src/index.ts"}},
		{ID: "patient", Main: "be:GET /patients", Routes: []flow.FeatureRoute{{Key: "be:GET /patients", Target: "be:src/patients.ts#list"}}, Files: []string{"be:src/index.ts", "be:src/patients.ts"}},
		{ID: "photo", Files: []string{"be:src/index.ts"}},
		{ID: "far", Files: []string{"be:src/far.ts"}},
	}
	g := &impact.Graph{
		Seeds: []impact.Node{{Source: "be", Path: "src/patients.ts"}},
		Nodes: []impact.Node{{Source: "be", Path: "src/index.ts"}, {Source: "be", Path: "src/none.ts"}},
		More:  []impact.Node{{Source: "be", Path: "src/far.ts"}},
	}
	if got := affected(all, g); got != 2 {
		t.Fatalf("affected = %d, want 2 (patient, memo)", got)
	}
	if affected(all, nil) != 0 {
		t.Fatal("no graph")
	}
	// a named screen's file goes to its feature; a place reached over http to
	// the feature of the API it calls
	all = append(all,
		flow.Feature{ID: "screen", Journeys: []flow.FeatureJourney{{Named: true, File: "web:src/Far.vue"}}, Files: []string{"web:src/Far.vue"}},
		flow.Feature{ID: "orders", Routes: []flow.FeatureRoute{{Key: "be:POST /orders", Label: "POST /orders", Target: "be:src/orders.ts#create"}}})
	g = &impact.Graph{Nodes: []impact.Node{
		{Source: "web", Path: "src/Far.vue"},
		{Source: "web", Path: "src/api.ts", Via: &impact.Via{Kind: "http", Detail: "POST /api/orders → /orders"}},
	}}
	if got := affected(all, g); got != 2 {
		t.Fatalf("screen and called API: %d, want 2", got)
	}
}
