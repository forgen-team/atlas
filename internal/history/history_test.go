package history

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

type author struct{ name, email string }

var (
	alice  = author{"Alice Kim", "a@example.com"}
	alice2 = author{"AK", "a@example.com"}          // same email, other name
	alice3 = author{"alice.kim", "ak@home.example"} // other email, same normalized name
	bob    = author{"Bob", "b@example.com"}
	carol  = author{"Carol", "c@example.com"}
)

type repo struct {
	t   *testing.T
	dir string
	now time.Time
}

func (r repo) git(env []string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...)
	cmd.Env = append(os.Environ(), append([]string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}, env...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r repo) env(a author, daysAgo int) []string {
	at := r.now.AddDate(0, 0, -daysAgo).Format(time.RFC3339)
	return []string{"GIT_AUTHOR_NAME=" + a.name, "GIT_AUTHOR_EMAIL=" + a.email, "GIT_AUTHOR_DATE=" + at,
		"GIT_COMMITTER_NAME=" + a.name, "GIT_COMMITTER_EMAIL=" + a.email, "GIT_COMMITTER_DATE=" + at}
}

// commit appends lines[i] new lines to each file and commits.
func (r repo) commit(a author, daysAgo int, msg string, lines map[string]int) {
	r.t.Helper()
	for name, n := range lines {
		p := filepath.Join(r.dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			r.t.Fatal(err)
		}
		f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			r.t.Fatal(err)
		}
		for i := range n {
			fmt.Fprintf(f, "// %s %d %d\n", msg, daysAgo, i)
		}
		if err := f.Close(); err != nil {
			r.t.Fatal(err)
		}
	}
	r.git(nil, "add", "-A")
	r.git(r.env(a, daysAgo), "commit", "-q", "-m", msg)
}

// fixture builds the test repository (see the expectations in TestRun).
func fixture(t *testing.T, now time.Time) repo {
	r := repo{t: t, dir: t.TempDir(), now: now}
	r.git(nil, "init", "-q", "-b", "main")
	r.commit(carol, 30*30, "old", map[string]int{"src/core/engine.ts": 3, "old.txt": 1}) // before the 24-month period
	for i := range 10 {
		a := alice
		if i%2 == 1 {
			a = alice2
		}
		r.commit(a, 200-i*10, "engine "+strconv.Itoa(i), map[string]int{"src/core/engine.ts": 5})
	}
	r.commit(carol, 30, "engine tweak", map[string]int{"src/core/engine.ts": 1})
	r.commit(bob, 60, "pay start", map[string]int{"src/pay/a.ts": 1, "src/pay/b.ts": 1, "src/pay/a.spec.ts": 1})
	r.commit(bob, 55, "hotfix: pay rounding", map[string]int{"src/pay/a.ts": 1, "src/pay/b.ts": 1})
	r.commit(bob, 50, "pay 3", map[string]int{"src/pay/a.ts": 1, "src/pay/b.ts": 1})
	r.commit(bob, 45, "pay 4", map[string]int{"src/pay/a.ts": 1, "src/pay/b.ts": 1})
	r.commit(bob, 40, "a alone", map[string]int{"src/pay/a.ts": 1})
	r.commit(bob, 39, "b alone", map[string]int{"src/pay/b.ts": 1})
	r.commit(bob, 38, "b alone again", map[string]int{"src/pay/b.ts": 1})
	for i := range 3 { // bulk commits: 51 files each, left out of couplings
		bulk := map[string]int{}
		for f := range 51 {
			bulk[fmt.Sprintf("gen/f%02d.ts", f)] = 1
		}
		r.commit(carol, 35-i, "format "+strconv.Itoa(i), bulk)
	}
	r.git(nil, "checkout", "-q", "-b", "feature")
	r.commit(bob, 12, "feature c", map[string]int{"src/pay/c.ts": 1})
	r.git(nil, "checkout", "-q", "main")
	r.git(r.env(bob, 10), "merge", "-q", "--no-ff", "-m", "Merge feature", "feature")
	r.commit(alice3, 5, "docs", map[string]int{"docs/x.md": 1})
	return r
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(context.Background(), wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	return st.DB()
}

// addSnapshot records a done snapshot with the given line counts.
func addSnapshot(t *testing.T, db *sql.DB, sourceID string, lines map[string]int) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('snap1', ?, 'x', '2026-01-01T00:00:00.000Z', 'test', 'done')`, sourceID); err != nil {
		t.Fatal(err)
	}
	for p, n := range lines {
		if _, err := db.Exec(`INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES ('snap1', ?, 'typescript', ?, ?)`, p, n, p); err != nil {
			t.Fatal(err)
		}
	}
}

func metric(t *testing.T, db *sql.DB, sourceID, p, name, window string) (float64, bool) {
	t.Helper()
	var v float64
	err := db.QueryRow(`SELECT value FROM metrics WHERE subject_id = ? AND name = ? AND window = ? ORDER BY value DESC LIMIT 1`,
		subjectID(sourceID, p), name, window).Scan(&v)
	if err == sql.ErrNoRows {
		return 0, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return v, true
}

func setup(t *testing.T) (context.Context, *sql.DB, repo, git.Source) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	r := fixture(t, now)
	db := openDB(t)
	src, _, err := git.Register(ctx, db, "ws", r.dir)
	if err != nil {
		t.Fatal(err)
	}
	addSnapshot(t, db, src.ID, map[string]int{"src/core/engine.ts": 51, "src/pay/a.ts": 20, "src/pay/a.spec.ts": 5, "src/pay/b.ts": 10})
	return ctx, db, r, src
}

// looseThresholds fits the small fixture (pairs change together 4 times,
// islands at 80%); the design defaults are checked in TestDesignThresholds.
func looseThresholds(t *testing.T) {
	share, support, conf := IslandShare, CouplingSupport, CouplingConfidence
	IslandShare, CouplingSupport, CouplingConfidence = 0.8, 3, 0
	t.Cleanup(func() { IslandShare, CouplingSupport, CouplingConfidence = share, support, conf })
}

func TestDesignThresholds(t *testing.T) {
	if IslandShare != 0.95 || CouplingSupport != 5 || CouplingConfidence != 0.5 {
		t.Fatalf("defaults drifted from DESIGN §5.4: %v %v %v", IslandShare, CouplingSupport, CouplingConfidence)
	}
}

func TestRun(t *testing.T) {
	looseThresholds(t)
	ctx, db, r, src := setup(t)
	res, err := Run(ctx, db, src.ID, r.now)
	if err != nil {
		t.Fatal(err)
	}
	want, err := strconv.Atoi(r.git(nil, "rev-list", "--count", "--since="+res.Since, "HEAD"))
	if err != nil {
		t.Fatal(err)
	}
	if want != 24 || res.Commits != want || res.RevList != want || res.NewCommits != want {
		t.Errorf("commits = %d new = %d revlist = %d, git rev-list = %d (want 24)", res.Commits, res.NewCommits, res.RevList, want)
	}
	if res.Identities != 3 || res.NameMerges != 1 {
		t.Errorf("identities = %d nameMerges = %d, want 3 and 1", res.Identities, res.NameMerges)
	}
	var merges, mergeFiles int
	if err := db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(files_changed), 0) FROM commits WHERE is_merge = 1`).Scan(&merges, &mergeFiles); err != nil || merges != 1 || mergeFiles != 0 {
		t.Errorf("merges = %d files = %d err=%v", merges, mergeFiles, err)
	}
	var aliceIDs int
	if err := db.QueryRow(`SELECT COUNT(DISTINCT identity_id) FROM identity_aliases WHERE value IN ('a@example.com', 'ak@home.example', 'alicekim', 'ak')`).Scan(&aliceIDs); err != nil || aliceIDs != 1 {
		t.Errorf("alice aliases belong to %d identities, err=%v", aliceIDs, err)
	}
	if res.Couplings != 3 || res.KnowledgeIslands != 2 || res.Untested != 1 || res.Hotspots != 4 {
		t.Errorf("couplings=%d islands=%d untested=%d hotspots=%d, want 3 2 1 4", res.Couplings, res.KnowledgeIslands, res.Untested, res.Hotspots)
	}
	checkMetrics(t, db, src.ID)
	checkQueries(t, ctx, db)
}

func checkMetrics(t *testing.T, db *sql.DB, sid string) {
	t.Helper()
	for _, c := range []struct {
		path, name, window string
		want               float64
	}{
		{"src/core/engine.ts", "churn", "365d", 11},
		{"src/core/engine.ts", "churn", "90d", 1},
		{"src/core/engine.ts", "hotspot", "365d", 11 * 51},
		{"src/core/engine.ts", "knowledge_island", "365d", 50.0 / 51},
		{"src/core", "knowledge_island", "365d", 50.0 / 51},
		{"src/core/engine.ts", "ownership", "90d", 1},
		{"src/core/engine.ts", "untested", "all", 1},
		{"src/pay/a.ts", "hotfix", "all", 1},
		{"src/pay", "churn", "all", 8},
		{"gen/f00.ts", "churn", "all", 3},
	} {
		if got, ok := metric(t, db, sid, c.path, c.name, c.window); !ok || got != c.want {
			t.Errorf("%s %s %s = %v (found %v), want %v", c.path, c.name, c.window, got, ok, c.want)
		}
	}
	for _, c := range [][3]string{{"src", "knowledge_island", "365d"}, {"src/pay/a.ts", "untested", "all"}, {"src/core/engine.ts", "knowledge_island", "90d"}} {
		if _, ok := metric(t, db, sid, c[0], c[1], c[2]); ok {
			t.Errorf("unexpected %v", c)
		}
	}
	var support int
	var conf float64
	if err := db.QueryRow(`SELECT support, confidence FROM couplings WHERE a_path = ? AND b_path = ? AND window = 'all'`,
		subjectID(sid, "src/pay/a.ts"), subjectID(sid, "src/pay/b.ts")).Scan(&support, &conf); err != nil || support != 4 || conf != 0.8 {
		t.Errorf("coupling a/b = %d %v err=%v, want 4 0.8", support, conf, err)
	}
	var bulk int
	if err := db.QueryRow(`SELECT COUNT(*) FROM couplings WHERE a_path LIKE '%gen/%'`).Scan(&bulk); err != nil || bulk != 0 {
		t.Errorf("bulk commit couplings = %d err=%v", bulk, err)
	}
}

func checkQueries(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()
	owners, err := Owners(ctx, db, "", "src/core/engine.ts")
	if err != nil || len(owners) != 1 {
		t.Fatalf("owners: %+v err=%v", owners, err)
	}
	o := owners[0]
	if top := o.Owners["365d"][0]; top.DisplayName != "Alice Kim" || top.Commits != 10 || len(o.Islands) != 1 || o.Churn["90d"] != 1 {
		t.Errorf("owners: %+v", o)
	}
	if top := o.Owners["90d"][0]; top.DisplayName != "Carol" {
		t.Errorf("90d owner: %+v", top)
	}
	cs, err := Coupled(ctx, db, "", "src/pay/b.ts", "all")
	if err != nil || len(cs) != 1 || cs[0].Path != "src/pay/b.ts" || cs[0].With != "src/pay/a.ts" || cs[0].Support != 4 {
		t.Errorf("coupled: %+v err=%v", cs, err)
	}
	hs, err := Hotspots(ctx, db, "365d", 2)
	if err != nil || len(hs) != 2 || hs[0].Path != "src/core/engine.ts" || hs[0].Score != 561 || hs[0].Churn != 11 || hs[0].Lines != 51 {
		t.Errorf("hotspots: %+v err=%v", hs, err)
	}
	people, err := People(ctx, db, "365d")
	if err != nil || len(people) != 3 {
		t.Fatalf("people: %+v err=%v", people, err)
	}
	if p := people[0]; p.DisplayName != "Alice Kim" || p.Commits != 11 || p.Aliases != 4 || len(p.Areas) != 3 || p.Areas[0].Path != "src" {
		t.Errorf("people[0]: %+v", p)
	}
	if p := people[1]; p.DisplayName != "Bob" || p.Commits != 9 || len(p.Areas) != 1 || p.Areas[0].Path != "src/pay" {
		t.Errorf("people[1]: %+v", p)
	}
	if _, err := Owners(ctx, db, "", "/"); err != ErrNoPath {
		t.Errorf("empty path: %v", err)
	}
}

// Re-running adds nothing; a new commit is read incrementally; changing the
// period to all history re-reads everything.
func TestRunIncremental(t *testing.T) {
	ctx, db, r, src := setup(t)
	if _, err := Run(ctx, db, src.ID, r.now); err != nil {
		t.Fatal(err)
	}
	again, err := Run(ctx, db, src.ID, r.now)
	if err != nil || again.NewCommits != 0 || !again.Incremental || again.Commits != 24 {
		t.Fatalf("second run: %+v err=%v", again, err)
	}
	r.commit(bob, 0, "more", map[string]int{"src/pay/a.ts": 1})
	next, err := Run(ctx, db, src.ID, r.now)
	if err != nil || next.NewCommits != 1 || !next.Incremental || next.Commits != 25 || next.RevList != 25 {
		t.Fatalf("after a new commit: %+v err=%v", next, err)
	}
	if err := SetMonths(ctx, db, 0); err != nil {
		t.Fatal(err)
	}
	full, err := Run(ctx, db, src.ID, r.now)
	total, _ := strconv.Atoi(r.git(nil, "rev-list", "--count", "HEAD"))
	if err != nil || full.Incremental || full.Since != "" || full.Commits != total || full.Commits != 26 {
		t.Fatalf("all history: %+v (rev-list %d) err=%v", full, total, err)
	}
}

// The job handler waits for the snapshot job named in its input.
func TestJobHandler(t *testing.T) {
	ctx, db, r, src := setup(t)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	runner := jobs.NewRunner(db, map[string]jobs.Handler{JobKind: JobHandler, "noop": func(context.Context, *sql.DB, jobs.Job) (any, error) {
		return nil, nil
	}}, 2)
	if err := runner.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runner.Stop()
	before, _, err := runner.Enqueue(ctx, "noop", "ws", map[string]string{}, "")
	if err != nil {
		t.Fatal(err)
	}
	j, err := Enqueue(ctx, db, runner, src, r.git(nil, "rev-parse", "HEAD"), before.ID)
	if err != nil {
		t.Fatal(err)
	}
	done, err := runner.Wait(ctx, []string{j.ID})
	if err != nil || done[0].State != jobs.Done || !strings.Contains(string(done[0].Result), `"commits":24`) {
		t.Fatalf("job: %+v err=%v", done, err)
	}
	again, err := Enqueue(ctx, db, runner, src, r.git(nil, "rev-parse", "HEAD"), "")
	if err != nil || again.ID != j.ID {
		t.Errorf("same HEAD must reuse the job: %s vs %s err=%v", again.ID, j.ID, err)
	}
}

func TestParseRecord(t *testing.T) {
	rec := "0123456789abcdef\x00p1 p2\x00X@Y.com\x00 N \x002026-01-02T03:04:05+09:00\x00msg\n\nbody\n\x00\x00\n1\t2\ta.ts\x00-\t-\tbin.png\x00"
	c, err := parseRecord([]byte(rec))
	if err != nil || !c.merge || len(c.files) != 0 || c.email != "x@y.com" || c.name != "N" || c.authoredAt.Hour() != 18 {
		t.Errorf("merge: %+v err=%v", c, err)
	}
	c, err = parseRecord([]byte(strings.Replace(rec, "p1 p2", "p1", 1)))
	if err != nil || c.merge || len(c.files) != 2 || c.files[0].added.Int64 != 1 || c.files[1].added.Valid || c.files[1].path != "bin.png" {
		t.Errorf("commit: %+v err=%v", c, err)
	}
	if got := dirsOf("a/b/c/d.ts"); strings.Join(got, ",") != "a,a/b" {
		t.Errorf("dirsOf = %v", got)
	}
	if normName("Alice  Kim") != normName("alice.kim") || normName("홍 길동") != "홍길동" {
		t.Error("normName")
	}
}
