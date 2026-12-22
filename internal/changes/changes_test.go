package changes

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

func releaseList(list []git.Release) string {
	var out []string
	for _, r := range list {
		out = append(out, r.Kind+" "+r.Name)
	}
	slices.Sort(out)
	return strings.Join(out, ",")
}

func partList(list []Part) string {
	var out []string
	for _, p := range list {
		out = append(out, p.Kind+" "+p.Name+" :"+itoa(p.Line)+" "+p.Text)
	}
	return strings.Join(out, "\n")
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
	write(t, repo, "package.json", `{"name": "shop-api", "dependencies": {"express": "^4"}}`)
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
	// what the range brought in: a release branch on the remote and a version tag (a deploy tag is not one)
	gitIn(t, repo, "update-ref", "refs/remotes/origin/release/2026.1", "HEAD")
	gitIn(t, repo, "tag", "v1.2.0")
	gitIn(t, repo, "tag", "dev-1")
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
	// what other code loses: the routes of the removed file
	if got := breakList(c.Features.Breaking); !strings.Contains(got, "route removed GET /users @shop-api:src/users.ts") ||
		!strings.Contains(got, "route removed POST /users @shop-api:src/users.ts") || list[0].Breaking != len(c.Features.Breaking) || c.Features.V != diffVersion {
		t.Fatalf("breaking (%d): %s", list[0].Breaking, got)
	}
	// a changed feature says what changed in it, line by line
	var plus []string
	for _, s := range c.Features.Changed[0].Symbols {
		for _, l := range s.Lines {
			if l.Op == "+" {
				plus = append(plus, l.Text)
			}
		}
	}
	if !slices.Contains(plus, "export const pageSize = 50") {
		t.Fatalf("changed lines: %+v", c.Features.Changed[0].Symbols)
	}
	if c.Features.Added[0].Files[0] != key("src/coupons.ts") || c.Features.Removed[0].Files[0] != key("src/users.ts") {
		t.Fatalf("files of added and removed: %+v %+v", c.Features.Added, c.Features.Removed)
	}
	if got := releaseList(list[0].Releases); got != "branch release/2026.1,tag v1.2.0" || !c.Features.ReleasesRead {
		t.Fatalf("releases: %s", got)
	}
	// an added feature lists its parts now, a removed one its parts before — each with its line of code
	if got := partList(c.Features.Added[0].Parts); !strings.Contains(got, "route GET /coupons :3 router.get('/coupons'") {
		t.Fatalf("added parts: %s", got)
	}
	if got := partList(c.Features.Removed[0].Parts); !strings.Contains(got, "route POST /users :4 router.post('/users'") {
		t.Fatalf("removed parts: %s", got)
	}
	// a breaking change shows its code before
	for _, b := range c.Features.Breaking {
		if b.Name == "GET /users" && (len(b.Was) != 1 || b.Was[0].Old != 3 || !strings.Contains(b.Was[0].Text, "router.get('/users'")) {
			t.Fatalf("code before: %+v", b.Was)
		}
	}
	if c.Files != 3 {
		t.Fatalf("files changed: %d", c.Files)
	}
	// a row recorded before releases were kept gets them from the repository: when opened (not in the list), and stored by the next Record
	if _, err := d.ExecContext(ctx, `UPDATE base_changes SET diff_json = json_remove(json_remove(diff_json, '$.releases'), '$.releasesRead') WHERE id = ?`, c.ID); err != nil {
		t.Fatal(err)
	}
	if again, err := List(ctx, d); err != nil || len(again[0].Releases) != 0 {
		t.Fatalf("list reads stored releases only: %+v %v", again, err)
	}
	if one, err := Get(ctx, d, c.ID); err != nil || releaseList(one.Releases) != "branch release/2026.1,tag v1.2.0" {
		t.Fatalf("releases when opened: %+v %v", one.Releases, err)
	}
	if _, err := Record(ctx, d, "ws", features); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := d.QueryRowContext(ctx, `SELECT json_extract(diff_json, '$.releases') FROM base_changes WHERE id = ?`, c.ID).Scan(&stored); err != nil || !strings.Contains(stored, "v1.2.0") {
		t.Fatalf("releases stored: %q %v", stored, err)
	}
	// a row recorded before renames and breaking changes were kept gets them when read
	if _, err := d.ExecContext(ctx, `UPDATE base_changes SET diff_json = json_remove(json_remove(json_remove(diff_json, '$.v'), '$.breaking'), '$.renamed') WHERE id = ?`, c.ID); err != nil {
		t.Fatal(err)
	}
	old, err := Get(ctx, d, c.ID)
	if err != nil || old.Features.V != diffVersion || breakList(old.Features.Breaking) != breakList(c.Features.Breaking) || names(old.Features.Added) != "coupon" {
		t.Fatalf("old row: %+v %v", old.Features, err)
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

// TestQuietChanges: a file whose commit changed only comments is not a
// changed feature and starts no impact (also for a row recorded before),
// and a class whose changed lines are all in its changed method is not
// shown again beside it.
func TestQuietChanges(t *testing.T) {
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
	config := func(note string) string {
		return "// " + note + "\nexport const limits = {\n  /* per page */\n  page: 20,\n}\n"
	}
	service := func(total string) string {
		return "export class Cart {\n  add(n: number) {\n    return n + 1\n  }\n\n  total(items: number[]) {\n    return " + total + "\n  }\n}\n"
	}
	write(t, repo, "src/config.ts", config("limits"))
	write(t, repo, "src/cart.ts", service("items.length"))
	write(t, repo, "src/page.ts", "import { limits } from './config'\nimport { Cart } from './cart'\nexport const size = limits.page\nexport const cart = new Cart()\n")
	write(t, repo, "package.json", `{"name": "shop-api"}`)
	gitIn(t, repo, "init", "-q", "-b", "main")
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "first")
	src, _, err := git.Register(ctx, d, "ws", repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := git.SetBase(ctx, d, src.ID, "main"); err != nil {
		t.Fatal(err)
	}
	key := func(p string) string { return src.Name + ":" + p }
	current := []flow.Feature{
		{ID: "config", Name: "설정", Files: []string{key("src/config.ts")}},
		{ID: "cart", Name: "장바구니", Files: []string{key("src/cart.ts")}},
	}
	features := func(context.Context) ([]flow.Feature, error) { return current, nil }
	collect(t, ctx, d, src.ID)
	if _, err := Record(ctx, d, "ws", features); err != nil {
		t.Fatal(err)
	}

	write(t, repo, "src/config.ts", config("limits of a page"))
	write(t, repo, "src/cart.ts", service("items.reduce((a, b) => a + b, 0)"))
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-q", "-m", "sum the cart")
	collect(t, ctx, d, src.ID)
	if _, err := Record(ctx, d, "ws", features); err != nil {
		t.Fatal(err)
	}
	list, err := List(ctx, d)
	if err != nil || len(list) != 2 || list[0].Kind != "change" {
		t.Fatalf("list: %+v %v", list, err)
	}
	c, err := Get(ctx, d, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if names(c.Features.Changed) != "cart" || list[0].Changed != 1 || list[0].Affected != 1 || c.Error != "" {
		t.Fatalf("changed: %s (%d, affected %d) %q", names(c.Features.Changed), list[0].Changed, list[0].Affected, c.Error)
	}
	var shown []string
	for _, s := range c.Features.Changed[0].Symbols {
		shown = append(shown, s.Name)
		for _, l := range s.Lines {
			if s.Name == "Cart" && strings.Contains(l.Text, "items") {
				t.Fatalf("the class repeats its method's lines: %+v", s.Lines)
			}
		}
	}
	if !slices.Contains(shown, "Cart.total") || slices.Contains(shown, "Cart") {
		t.Fatalf("symbols: %v", shown)
	}
	// the class and the comment-only file are seeds of the impact run all the same
	g, err := runGraph(ctx, d, c.ImpactRunID)
	if err != nil || g == nil {
		t.Fatalf("graph: %v", err)
	}
	var seeds []string
	for _, n := range g.Seeds {
		seeds = append(seeds, n.Path+"#"+shortName(n.Symbol))
	}
	if !slices.Contains(seeds, "src/cart.ts#Cart") || !slices.ContainsFunc(seeds, func(s string) bool { return strings.HasPrefix(s, "src/config.ts#") }) {
		t.Fatalf("seeds: %v", seeds)
	}
	for _, r := range c.Features.Changed[0].Reaches {
		if r.From == "config.ts" || r.From == "limits" {
			t.Fatalf("a comment starts a reach: %+v", r)
		}
	}

	// a row recorded before kept the comment-only feature: read, it leaves
	if _, err := d.ExecContext(ctx, `UPDATE base_changes SET diff_json = json_set(diff_json, '$.v', 1,
		'$.changed', json_array(json('{"id":"config","name":"설정","files":["`+key("src/config.ts")+`"]}'), json_extract(diff_json, '$.changed[0]')))
		WHERE id = ?`, c.ID); err != nil {
		t.Fatal(err)
	}
	old, err := Get(ctx, d, c.ID)
	if err != nil || names(old.Features.Changed) != "cart" || old.Changed != 1 || old.Features.V != diffVersion {
		t.Fatalf("old row: %s %d %v", names(old.Features.Changed), old.Changed, err)
	}
	weeks, _, err := Weeks(ctx, d, time.UTC, "")
	if err != nil || len(weeks) != 1 || weeks[0].Changed != 1 {
		t.Fatalf("weeks: %+v %v", weeks, err)
	}
}

// TestBreakUsers: a breaking change lists the places that used what it took
// away — API calls of another repository, importers — and which of them
// still use it after the change.
func TestBreakUsers(t *testing.T) {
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
	api := filepath.Join(t.TempDir(), "shop-api")
	write(t, api, "package.json", `{"name": "shop-api", "dependencies": {"express": "^4"}}`)
	write(t, api, "src/users.ts", route("users"))
	write(t, api, "src/util.ts", "export function helper(n: number) {\n  return n * 2\n}\nexport function other() {\n  return 1\n}\n")
	write(t, api, "src/a.ts", "import { helper } from './util'\nexport const a = helper(1)\n")
	write(t, api, "src/b.ts", "import { helper } from './util'\nexport const b = helper(2)\n")
	gitIn(t, api, "init", "-q", "-b", "main")
	gitIn(t, api, "add", "-A")
	gitIn(t, api, "commit", "-q", "-m", "first")
	web := filepath.Join(t.TempDir(), "shop-web")
	write(t, web, "package.json", `{"name": "shop-web"}`)
	write(t, web, "src/users.ts", "export async function loadUsers() {\n  return fetch('/users').then((r) => r.json())\n}\n")
	gitIn(t, web, "init", "-q", "-b", "main")
	gitIn(t, web, "add", "-A")
	gitIn(t, web, "commit", "-q", "-m", "first")
	var srcs []git.Source
	for _, dir := range []string{web, api} {
		s, _, err := git.Register(ctx, d, "ws", dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := git.SetBase(ctx, d, s.ID, "main"); err != nil {
			t.Fatal(err)
		}
		srcs = append(srcs, s)
	}
	features := func(context.Context) ([]flow.Feature, error) { return nil, nil }
	for _, s := range srcs {
		collect(t, ctx, d, s.ID)
	}
	if _, err := Record(ctx, d, "ws", features); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(filepath.Join(api, "src/users.ts")); err != nil {
		t.Fatal(err)
	}
	write(t, api, "src/util.ts", "export function other() {\n  return 1\n}\n")
	write(t, api, "src/b.ts", "export const b = 4\n")
	gitIn(t, api, "add", "-A")
	gitIn(t, api, "commit", "-q", "-m", "drop users and helper")
	collect(t, ctx, d, srcs[1].ID)
	if _, err := Record(ctx, d, "ws", features); err != nil {
		t.Fatal(err)
	}
	list, err := List(ctx, d)
	if err != nil || len(list) == 0 || list[0].Kind != "change" {
		t.Fatalf("list: %+v %v", list, err)
	}
	c, err := Get(ctx, d, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	users := map[string]string{}
	for _, b := range c.Features.Breaking {
		if !b.Checked {
			t.Fatalf("not checked: %+v", b)
		}
		var u []string
		for _, x := range b.Users {
			s := x.File + " " + x.Via
			if x.Still {
				s += " still"
			}
			s += " [" + x.Text + "]"
			u = append(u, s)
		}
		users[b.Kind+" "+b.Name] = strings.Join(u, ",") + " / " + itoa(b.Still)
	}
	if got := users["route GET /users"]; got != "shop-web:src/users.ts http still [return fetch('/users').then((r) => r.json())] / 1" {
		t.Fatalf("route users %q (all %v)", got, users)
	}
	if got := users["export helper"]; got != "shop-api:src/a.ts import still [import { helper } from './util'],shop-api:src/b.ts import [import { helper } from './util'] / 1" {
		t.Fatalf("export users %q (all %v)", got, users)
	}
	// the list carries the same verdicts, stored when the row was recorded
	// and given again to a row recorded before them
	fix := 0
	for _, b := range c.Features.Breaking {
		if b.Still > 0 {
			fix++
		}
	}
	judged := func(what string) {
		t.Helper()
		l, err := List(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		if s := l[0]; !s.Judged || s.BreakingFix != fix || s.BreakingChecked != len(c.Features.Breaking) || fix != 2 {
			t.Fatalf("%s: judged %v fix %d checked %d, want fix %d of %d", what, s.Judged, s.BreakingFix, s.BreakingChecked, fix, len(c.Features.Breaking))
		}
	}
	judged("recorded")
	if _, err := d.ExecContext(ctx, `UPDATE base_changes SET diff_json = json_remove(diff_json, '$.breaksFix', '$.breaksChecked', '$.verdictsRead')`); err != nil {
		t.Fatal(err)
	}
	if _, err := Record(ctx, d, "ws", features); err != nil {
		t.Fatal(err)
	}
	judged("backfilled")
	for _, b := range c.Features.Breaking {
		if b.Name == "helper" && (len(b.Was) != 3 || b.Was[0].Text != "export function helper(n: number) {" || b.Was[0].Old != 1) {
			t.Fatalf("helper before: %+v", b.Was)
		}
	}
	// the stored row keeps no users: they are read with the row
	again, err := List(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	weeks, _, err := Weeks(ctx, d, time.UTC, "")
	if err != nil || len(again) == 0 || len(weeks) == 0 {
		t.Fatalf("weeks: %v", err)
	}
	for _, b := range weeks[0].Highlights.Breaking {
		if len(b.Users) > 0 {
			t.Fatalf("users leak into the week: %+v", b)
		}
	}
}
