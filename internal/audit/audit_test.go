package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/golden"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

var ctx = context.Background()

const ws = "WS1"

func newDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	return st.DB()
}

func run(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// fakeGit answers from fixed maps (any folder).
type fakeGit struct {
	changes map[string]Change
	commits map[string][]string // "base..head" → shas
}

func (g fakeGit) Changes(_ context.Context, _ string, shas []string) (map[string]Change, error) {
	out := map[string]Change{}
	for _, s := range shas {
		if c, ok := g.changes[s]; ok {
			out[s] = c
		}
	}
	return out, nil
}

func (g fakeGit) Commits(_ context.Context, _, base, head string) ([]string, error) {
	return g.commits[base+".."+head], nil
}

// fakeAnalyze: a fixed result per target.
func fakeAnalyze(results map[string]impact.Graph) func(context.Context, *sql.DB, impact.Input) (impact.Graph, error) {
	return func(_ context.Context, _ *sql.DB, in impact.Input) (impact.Graph, error) {
		g, ok := results[in.Targets[0]]
		if !ok {
			return g, fmt.Errorf("%w: unknown target %s", impact.ErrBadInput, in.Targets[0])
		}
		return g, nil
	}
}

func node(src, p string) impact.Node { return impact.Node{Source: src, Path: p} }

// fixture: a backend and a frontend repository, merged pull requests linked
// to merge commits, history owners, extractor routes, policy candidates and
// business areas — small enough to count every metric by hand.
func fixture(t *testing.T) (*sql.DB, Deps) {
	t.Helper()
	db := newDB(t)
	for _, s := range []struct{ id, name string }{{"SRC_BE", "backend"}, {"SRC_FE", "frontend"}} {
		run(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'git', ?, '{"path":"/nowhere"}')`, s.id, ws, s.name)
		run(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, 'abc', '2026-11-01T00:00:00Z', '1', 'done')`,
			"SNAP_"+s.id, s.id)
	}
	run(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('SRC_BB', ?, 'bitbucket', 'bb', '{}')`, ws)
	files := []struct{ src, path, lang, content string }{
		{"SRC_BE", "src/pay/service.ts", "typescript", "export function calcDiscount() {}\n"},
		{"SRC_BE", "src/pay/routes.ts", "typescript", "router.get('/pay', h)\nrouter.post(\n  '/pay', h)\n@Get('x')\naxios.get('/external')\n"},
		{"SRC_BE", "src/pay/repo.ts", "typescript", "export const x = 1\n"},
		{"SRC_BE", "src/pay/service.spec.ts", "typescript", "app.get('/not-counted', h)\n"},
		{"SRC_BE", "src/report/read.ts", "typescript", "export const y = 2\n"},
		{"SRC_BE", "src/report/panel-data.ts", "typescript", "\n"},
		{"SRC_BE", "src/billing/invoice.ts", "typescript", "\n"},
		{"SRC_BE", "package.json", "json", "{}\n"},
		{"SRC_FE", "src/pay/PayPage.vue", "vue", "\n"},
		{"SRC_FE", "src/pay/PayPanel.vue", "vue", "\n"},
		{"SRC_FE", "src/report/ReportPanel.vue", "vue", "\n"},
		{"SRC_FE", "src/panel/Base.vue", "vue", "\n"},
	}
	for i, f := range files {
		h := fmt.Sprint("h", i)
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, content_hash) VALUES (?, ?, ?, ?, ?)`, i+1, "SNAP_"+f.src, f.path, f.lang, h)
		run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, h, f.content)
	}
	// Extractor: four backend routes in routes.ts, one frontend page route (not a server route).
	for i, fw := range []string{"fastify", "fastify", "fastify", "fastify", "vue-router"} {
		file := 2
		if fw == "vue-router" {
			file = 9
		}
		run(t, db, `INSERT INTO routes (file_id, method, path_pattern, framework) VALUES (?, 'GET', ?, ?)`, file, fmt.Sprint("/r", i), fw)
	}

	// Pull requests: #1 and #2 qualify for the impact sample, #3 changes one
	// file, #4 was declined, #5/#6 are by someone whose PR name differs from git.
	prs := []struct {
		num            int
		state, created string
		author         string
		approvers      []string
		body           string
		sha            string
	}{
		{1, "MERGED", "2026-11-20T00:00:00Z", "Alice Kim", []string{"Bob"}, "DISCOUNT_LIMIT 를 올리고 InvalidParameterError 정리. 안내: 할인 상한을 넘으면 결제할 수 없습니다", "m1"},
		{2, "MERGED", "2026-11-19T00:00:00Z", "Bob", []string{"Alice Kim"}, "리포트 수정", "m2"},
		{3, "MERGED", "2026-11-18T00:00:00Z", "Alice Kim", nil, "", "m3"},
		{4, "DECLINED", "2026-11-17T00:00:00Z", "Bob", nil, "", ""},
		{5, "MERGED", "2026-11-16T00:00:00Z", "다나", nil, "", "m5"},
		{6, "MERGED", "2026-11-15T00:00:00Z", "다나", nil, "", "m6"},
		{7, "MERGED", "2026-11-14T00:00:00Z", "Bob", nil, "", "f7"}, // frontend: older than every backend PR
	}
	for _, p := range prs {
		meta, _ := json.Marshal(map[string]any{"state": p.state, "author": p.author, "approvers": p.approvers, "repo": "backend"})
		rid := fmt.Sprint("PR", p.num)
		run(t, db, `INSERT INTO raw_items (id, source_id, kind, external_id, created_at, title, body, meta_json, body_hash)
			VALUES (?, 'SRC_BB', 'pr', ?, ?, ?, ?, ?, 'x')`, rid, fmt.Sprint("backend#", p.num), p.created, fmt.Sprint("PR ", p.num), p.body, string(meta))
		run(t, db, `INSERT INTO raw_items_fts (rowid, title, body) SELECT rowid, title, body FROM raw_items WHERE id = ?`, rid)
		if p.sha != "" {
			run(t, db, `INSERT INTO links (workspace_id, from_kind, from_id, to_kind, to_id, rel, method) VALUES (?, 'pr', ?, 'commit', ?, 'merged_as', 'static')`,
				ws, rid, map[bool]string{true: "SRC_FE:", false: "SRC_BE:"}[p.sha[0] == 'f']+p.sha)
		}
	}
	g := fakeGit{
		changes: map[string]Change{
			"m1": {Parents: []string{"p1", "q1"}, Files: []FileChange{{"src/pay/service.ts", 30}, {"src/pay/repo.ts", 5}, {"src/pay/routes.ts", 3}, {"package.json", 2}}},
			"m2": {Parents: []string{"p2"}, Files: []FileChange{{"src/report/read.ts", 10}, {"src/pay/repo.ts", 4}}},
			"m3": {Parents: []string{"p3"}, Files: []FileChange{{"src/pay/service.ts", 1}}},
			"m5": {Parents: []string{"p5", "q5"}, Files: []FileChange{{"src/billing/invoice.ts", 9}}},
			"m6": {Parents: []string{"p6", "q6"}, Files: []FileChange{{"src/billing/invoice.ts", 2}}},
			"f7": {Parents: []string{"p7"}, Files: []FileChange{{"src/pay/PayPage.vue", 20}, {"src/pay/PayPanel.vue", 3}}},
		},
		commits: map[string][]string{"p5..q5": {"c1", "c2"}, "p6..q6": {"c3"}},
	}
	analyze := fakeAnalyze(map[string]impact.Graph{
		"SRC_BE:src/pay/service.ts": {Seeds: []impact.Node{node("backend", "src/pay/service.ts")}, Nodes: []impact.Node{node("backend", "src/pay/routes.ts")}},
		"SRC_FE:src/pay/PayPage.vue": {Seeds: []impact.Node{node("frontend", "src/pay/PayPage.vue")}, Nodes: []impact.Node{node("frontend", "src/pay/PayPanel.vue")},
			Related: []impact.Node{node("frontend", "src/report/ReportPanel.vue")}},
		"SRC_BE:src/report/read.ts": {Seeds: []impact.Node{node("backend", "src/report/read.ts")}, Coupled: []impact.Coupled{{Source: "backend", Path: "src/pay/repo.ts"}}},
	})

	// History: Alice (git name "alice.kim") owns src/pay; Dana (git "Dana Lee") owns src/billing.
	run(t, db, `INSERT INTO identities (id, workspace_id, display_name) VALUES ('I_ALICE', ?, 'alice.kim'), ('I_CAROL', ?, 'Carol'), ('I_DANA', ?, 'Dana Lee')`, ws, ws, ws)
	run(t, db, `INSERT INTO identity_aliases (identity_id, system, value) VALUES ('I_ALICE', 'git_name', 'alicekim'), ('I_DANA', 'git_name', 'danalee')`)
	for _, c := range []string{"c1", "c2", "c3"} {
		run(t, db, `INSERT INTO commits (sha, source_id, author_identity, authored_at, message, is_merge, files_changed) VALUES (?, 'SRC_BE', 'I_DANA', '2026-11-10T00:00:00Z', 'x', 0, 1)`, c)
	}
	own := func(subject, identity string, v float64) {
		run(t, db, `INSERT INTO metrics (workspace_id, subject_kind, subject_id, name, value, window, params_json, computed_at, snapshot_group)
			VALUES (?, 'path', ?, 'ownership', ?, '90d', ?, '2026-11-20T00:00:00Z', 'g')`, ws, subject, v, fmt.Sprintf(`{"identity":%q}`, identity))
	}
	own("SRC_BE:src/pay", "I_ALICE", 0.7)
	own("SRC_BE:src/pay", "I_CAROL", 0.3)
	own("SRC_BE:src/billing", "I_DANA", 1)

	// Policy candidates: #1's message is in PR 1; #3–#5 throw an error class
	// PR 1 also names (a name, not the rule); #2 matched a repo markdown file.
	cands := []struct{ key, symbol, name, message, docs string }{
		{"c1", "pay.calcDiscount", "DISCOUNT_LIMIT", "할인 상한을 넘으면 결제할 수 없습니다.", `{"matches":[],"conflicts":[]}`},
		{"c2", "pay.refundAll", "REFUND_DAYS", "", `{"matches":[{"probe":"REFUND_DAYS","where":"backend:docs/refund.md"}],"conflicts":[]}`},
		{"c3", "pay.a", "InvalidParameterError", "", `{"matches":[],"conflicts":[]}`},
		{"c4", "pay.b", "InvalidParameterError", "", `{"matches":[],"conflicts":[]}`},
		{"c5", "pay.c", "InvalidParameterError", "", `{"matches":[],"conflicts":[]}`},
	}
	for i, c := range cands {
		sig, _ := json.Marshal([]map[string]any{{"kind": "constant", "name": c.name, "message": c.message, "literals": []string{}}})
		run(t, db, `INSERT INTO policy_candidates (id, workspace_id, snapshot_group, signals_json, score, input_hash, state, kind, cand_key, title, symbol_path, docs_json)
			VALUES (?, ?, 'g', ?, ?, 'h', 'live', 'policy', ?, ?, ?, ?)`, c.key, ws, string(sig), float64(10-i), c.key, "후보 "+c.key, c.symbol, c.docs)
	}

	// Areas: payment and report are named by their own folders; "panel" is
	// a UI word whose files sit mostly in other areas.
	run(t, db, `INSERT INTO areas (id, workspace_id, name) VALUES ('A_PAY', ?, 'payment'), ('A_REP', ?, 'report'), ('A_PAN', ?, 'panel')`, ws, ws, ws)
	comps := []struct{ id, area, src, prefix string }{
		{"C1", "A_PAY", "SRC_BE", "src/pay"}, {"C2", "A_PAY", "SRC_FE", "src/pay"},
		{"C3", "A_REP", "SRC_BE", "src/report"}, {"C4", "A_REP", "SRC_FE", "src/report"},
		{"C5", "A_PAN", "SRC_FE", "src/panel"},
	}
	for _, c := range comps {
		run(t, db, `INSERT INTO components (id, workspace_id, area_id, name, rule, paths_json) VALUES (?, ?, ?, ?, 'dir', '[]')`, c.id, ws, c.area, c.prefix)
		run(t, db, `INSERT INTO component_files (component_id, source_id, path_prefix) VALUES (?, ?, ?)`, c.id, c.src, c.prefix)
	}
	return db, Deps{Git: g, Analyze: analyze}
}

var testParams = Params{OwnerMinPRs: 2}

func metricByKey(t *testing.T, rep Report, key string) Metric {
	t.Helper()
	for _, m := range rep.Metrics {
		if m.Key == key {
			return m
		}
	}
	t.Fatalf("no metric %s", key)
	return Metric{}
}

func wantRatio(t *testing.T, m Metric, num, den int) {
	t.Helper()
	if m.Status != StatusOK || m.Num != num || m.Den != den || m.Value == nil {
		t.Fatalf("%s = %s %d/%d (%s) %s, want %d/%d", m.Key, m.Status, m.Num, m.Den, m.Display, m.Reason, num, den)
	}
}

func TestMetricsOnFixture(t *testing.T) {
	db, deps := fixture(t)
	rep, err := Measure(ctx, db, ws, testParams, deps)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Metrics) != len(checks) {
		t.Fatalf("metrics = %d", len(rep.Metrics))
	}

	// Impact: PR 1 seeds service.ts (most lines, not a test), finds routes.ts
	// but not repo.ts; package.json is not code. PR 2 finds repo.ts through history coupling.
	im := metricByKey(t, rep, MImpactRecall)
	// The frontend PR is the oldest but comes second: sources take turns.
	// Precision: of the listed files other than the seed (1 + 1 + 2), 3 were changed by the PR.
	wantRatio(t, im, 3, 4)
	samples := im.Sample.([]impactSample)
	if len(samples) != 3 || samples[0].PR != "backend#1" || samples[1].PR != "backend#7" || samples[2].PR != "backend#2" ||
		samples[0].Seed != "src/pay/service.ts" || samples[0].Others != 2 || !reflect.DeepEqual(samples[0].Missed, []string{"src/pay/repo.ts"}) {
		t.Fatalf("impact samples = %+v", samples)
	}
	if p := im.Extra["precision"].(*float64); *p != 0.75 || im.Extra["medianResultFiles"] != 2.0 ||
		!reflect.DeepEqual(im.Extra["bySource"], map[string]int{"backend": 2, "frontend": 1}) {
		t.Fatalf("impact extra = %v", im.Extra)
	}

	// Ranked: every PR file the result lists is in the top 10 of this small
	// fixture; precision@k counts the ranked files shown (all of them here).
	shown := 0
	for _, s := range samples {
		shown += s.Ranked
	}
	for _, k := range []string{MImpactAt10, MImpactAt20} {
		m := metricByKey(t, rep, k)
		wantRatio(t, m, 3, 4)
		if m.Extra["precisionNum"] != 3 || m.Extra["precisionDen"] != shown || shown < 3 {
			t.Fatalf("%s precision = %v (ranked %d)", k, m.Extra, shown)
		}
	}

	// Owners: src/pay → PR people Alice 3 (author ×2, approver ×1), Bob 2 →
	// Alice matches git "alice.kim" by name. src/billing → 다나 matches Dana
	// only through the authors of 다나's own PR commits.
	ow := metricByKey(t, rep, MOwners)
	wantRatio(t, ow, 2, 2)
	by := map[string]string{}
	for _, s := range ow.Sample.([]ownerSample) {
		by[s.Path] = s.MatchBy
	}
	if by["src/pay"] != "name" || by["src/billing"] != "pr_commits" {
		t.Fatalf("owner matches = %v", by)
	}
	if ow.Extra["nameOnly"] != 0.5 || ow.Extra["window"] != "90d" {
		t.Fatalf("owner extra = %v", ow.Extra)
	}

	// Routes: the scan sees router.get, router.post (path on the next line)
	// and @Get — not axios (an HTTP client) or the spec file. Extractor: 4 server routes.
	rt := metricByKey(t, rep, MRoutes)
	wantRatio(t, rt, 1, 3)
	rows := rt.Sample.([]routeRow)
	if len(rows) != 1 || rows[0].Scan != 3 || rows[0].Extractor != 4 || *rows[0].DiffPct != 33.3 {
		t.Fatalf("route rows = %+v", rows)
	}

	// Policy: only c1 (its message in PR 1); names (DISCOUNT_LIMIT, the error class) do not count.
	pol := metricByKey(t, rep, MPolicy)
	wantRatio(t, pol, 1, 5)
	if pol.Extra["repoDocs"] != 0.2 || pol.Version != PolicyVersion {
		t.Fatalf("policy extra = %v, version %d", pol.Extra, pol.Version)
	}
	if s := pol.Sample.([]policySample)[0]; s.Outside != "pr: 할인 상한을 넘으면 결제할 수 없습니다" || s.Basis != basisPhrase {
		t.Fatalf("policy sample = %+v", s)
	}

	// Areas: "panel" files: PayPanel (payment), ReportPanel + panel-data (report), Base (panel) → own share 1/4.
	ar := metricByKey(t, rep, MAreas)
	wantRatio(t, ar, 1, 3)
	if !reflect.DeepEqual(ar.Extra["genericNames"], []string{"panel"}) || ar.Extra["largestArea"] != "payment" || ar.Extra["largestShare"] != 0.4 {
		t.Fatalf("area extra = %v", ar.Extra)
	}

	if g := metricByKey(t, rep, MGolden); g.Status != StatusNoData {
		t.Fatalf("golden = %+v", g)
	}
}

func TestDeterministic(t *testing.T) {
	db, deps := fixture(t)
	a, err := Measure(ctx, db, ws, testParams, deps)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Measure(ctx, db, ws, testParams, deps)
	if err != nil {
		t.Fatal(err)
	}
	ja, _ := json.Marshal(a.Metrics)
	jb, _ := json.Marshal(b.Metrics)
	if string(ja) != string(jb) {
		t.Fatalf("two runs differ:\n%s\n%s", ja, jb)
	}
}

func TestEmptyWorkspaceIsNoData(t *testing.T) {
	db := newDB(t)
	rep, err := Measure(ctx, db, ws, Params{}, Deps{Git: fakeGit{}, Analyze: fakeAnalyze(nil)})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range rep.Metrics {
		if m.Status != StatusNoData || m.Value != nil || m.Reason == "" || m.Display != "자료 없음" {
			t.Errorf("%s = %s %q (%s)", m.Key, m.Status, m.Display, m.Reason)
		}
	}
}

func TestGoldenFromHumanJudgments(t *testing.T) {
	db, deps := fixture(t)
	run(t, db, `INSERT INTO eval_runs (id, workspace_id, config_json, started_at, state) VALUES ('E1', ?, '{}', '2026-11-20T00:00:00.000Z', 'done')`, ws)
	// Fake judgments (no person judged anything): policy 2 승인 · 1 버림, impact 1 버림, answer 1 모르겠음.
	for _, j := range []golden.Judgment{
		{Kind: golden.KindPolicy, Key: "c1", Verdict: golden.Confirmed},
		{Kind: golden.KindPolicy, Key: "c2", Verdict: golden.Confirmed},
		{Kind: golden.KindPolicy, Key: "c3", Verdict: golden.Rejected},
		{Kind: golden.KindImpact, Key: "a → b", Verdict: golden.Rejected},
		{Kind: golden.KindAnswer, Key: "E1:i1", Verdict: golden.Unsure},
	} {
		if _, err := golden.Judge(ctx, db, ws, j); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := Measure(ctx, db, ws, testParams, deps)
	if err != nil {
		t.Fatal(err)
	}
	g := metricByKey(t, rep, MGolden)
	wantRatio(t, g, 2, 4)
	rows := g.Sample.([]goldenRow)
	if len(rows) != 3 || rows[0].Confirmed != 2 || rows[0].Rejected != 1 || *rows[0].Value != 2.0/3 || rows[1].Value == nil || *rows[1].Value != 0 ||
		rows[2].Value != nil || rows[2].Unsure != 1 || g.Extra["unsure"] != 1 || g.Extra["evalRunId"] != "E1" {
		t.Fatalf("golden = %+v rows %+v", g, rows)
	}
}

type fakeQueue struct{ n int }

func (q *fakeQueue) Enqueue(_ context.Context, kind, _ string, _ any, _ string) (jobs.Job, bool, error) {
	q.n++
	return jobs.Job{Kind: kind}, true, nil
}

func TestRunLifecycleAndDaily(t *testing.T) {
	db, deps := fixture(t)
	now := time.Date(2026, 11, 26, 9, 0, 0, 0, time.UTC)
	if due, err := Due(ctx, db, ws, now); err != nil || !due {
		t.Fatalf("first run due = %v %v", due, err)
	}
	q := &fakeQueue{}
	r, err := Start(ctx, db, q, ws, testParams, TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Start(ctx, db, q, ws, testParams, TriggerDaily)
	if err != nil || again.ID != r.ID || q.n != 1 {
		t.Fatalf("second start while queued = %s (%v), enqueued %d", again.ID, err, q.n)
	}
	if due, _ := Due(ctx, db, ws, now); due {
		t.Fatal("not due while a run is queued")
	}
	done, err := Execute(ctx, db, deps, r.ID)
	if err != nil || done.State != StateDone || done.Report == nil || len(done.Report.Metrics) != len(checks) || done.Params.ImpactSample != DefaultImpactSample {
		t.Fatalf("executed = %+v %v", done, err)
	}
	list, err := List(ctx, db, ws, 0)
	if err != nil || len(list) != 1 || list[0].Report == nil {
		t.Fatalf("list = %+v %v", list, err)
	}
	started, _ := time.Parse("2006-01-02T15:04:05.000Z", done.StartedAt)
	if due, _ := Due(ctx, db, ws, started.Add(time.Hour)); due {
		t.Fatal("due again an hour later")
	}
	if due, _ := Due(ctx, db, ws, started.Add(DailyEvery)); !due {
		t.Fatal("not due a day later")
	}
	if err := SetDaily(ctx, db, false); err != nil {
		t.Fatal(err)
	}
	if due, _ := Due(ctx, db, ws, started.Add(48*time.Hour)); due {
		t.Fatal("due with the daily switch off")
	}
}

func TestCountRoutes(t *testing.T) {
	cases := map[string]int{
		"router.get('/a', h)":                           1,
		"instance.post<{ Body: B }>(\n  '/b', h)":       1,
		"app.delete(`/c/${id}`, h)":                     1,
		"@Patch(':id')":                                 1,
		"fastify.route({ method: 'GET', url: '/' })":    1,
		"axios.get('/x'); api.post('/y'); map.get('k')": 0,
		"apiRouter.put('/z', h)":                        1,
	}
	for text, want := range cases {
		if got := countRoutes(text); got != want {
			t.Errorf("countRoutes(%q) = %d, want %d", text, got, want)
		}
	}
}

func TestPathWordsAndPick(t *testing.T) {
	if got := pathWords("src/customerCart/year-end_reports/YearPanel.vue"); !reflect.DeepEqual(got,
		[]string{"src", "customer", "cart", "year", "end", "report", "year", "panel", "vue"}) {
		t.Fatalf("pathWords = %v", got)
	}
	keys := []string{"a", "b", "c", "d", "e"}
	if a, b := pick(keys, 3, "s"), pick([]string{"e", "d", "c", "b", "a"}, 3, "s"); !reflect.DeepEqual(a, b) || len(a) != 3 {
		t.Fatalf("pick not stable: %v %v", a, b)
	}
}

func TestImpactSampleTakesTurns(t *testing.T) {
	db, deps := fixture(t)
	rep, err := Measure(ctx, db, ws, Params{ImpactSample: 2, OwnerMinPRs: 2}, deps)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range metricByKey(t, rep, MImpactRecall).Sample.([]impactSample) {
		got = append(got, s.Source)
	}
	if !reflect.DeepEqual(got, []string{"backend", "frontend"}) {
		t.Fatalf("sources = %v", got)
	}
}

func TestPickEvenly(t *testing.T) {
	keys := []string{"a:1", "a:2", "a:3", "a:4", "b:1", "c:1", "c:2"}
	group := func(k string) string { return k[:1] }
	got := pickEvenly(keys, group, 5, "s")
	count := map[string]int{}
	for _, k := range got {
		count[group(k)]++
	}
	if len(got) != 5 || count["a"] != 2 || count["b"] != 1 || count["c"] != 2 {
		t.Fatalf("picked %v", got)
	}
	if again := pickEvenly([]string{"c:2", "b:1", "a:4", "c:1", "a:3", "a:2", "a:1"}, group, 5, "s"); !reflect.DeepEqual(got, again) {
		t.Fatalf("not stable: %v vs %v", got, again)
	}
}

func TestParseDiffTree(t *testing.T) {
	into := map[string]Change{"aaa": {Parents: []string{"p"}}, "bbb": {Parents: []string{"q"}}}
	parseDiffTree([]byte("aaa\n3\t1\tsrc/a.ts\n-\t-\tlogo.png\nbbb\n1\t0\t\"src/\\354\\225\\204.ts\"\n"), into)
	if !reflect.DeepEqual(into["aaa"].Files, []FileChange{{"src/a.ts", 4}, {"logo.png", 0}}) || into["bbb"].Files[0].Path != "src/아.ts" {
		t.Fatalf("parsed = %+v", into)
	}
}

// The policy support check gives the same number and sample on the same input.
func TestPolicySupportIsDeterministic(t *testing.T) {
	db, _ := fixture(t)
	e := &env{db: db, workspaceID: ws, p: testParams.WithDefaults()}
	first := policySupport(ctx, e)
	for range 3 {
		if again := policySupport(ctx, e); !reflect.DeepEqual(again, first) {
			t.Fatalf("policy support changed: %+v / %+v", again, first)
		}
	}
}
