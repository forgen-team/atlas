// Package audit is the automatic self-check harness: it measures the
// deterministic outputs of atlas (impact, owners, routes, policy candidates,
// business areas) against independent sources every development team has —
// git history, pull requests with their authors and reviewers, issue
// assignees, documents and chat — and stores one row per run in audit_runs so
// that runs can be compared day by day and before/after a rule change.
//
// Every number is an estimate ([추정]): it replaces no human judgment, it
// only shows a trend. A metric whose evidence is missing in the workspace is
// recorded as "자료 없음" (no_data) and is not a failure. The same database
// and the same params give the same metrics (samples use a fixed seed).
package audit

import (
	"context"
	"database/sql"
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"time"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/impact"
)

// Metric keys, in display order.
const (
	MImpactRecall = "impactRecall"
	MImpactAt10   = "impactRecallAt10"
	MImpactAt20   = "impactRecallAt20"
	MAskRecall    = "askRecall"
	MOwners       = "owners"
	MRoutes       = "routes"
	MPolicy       = "policySupport"
	MAreas        = "areas"
	MGolden       = "golden"
)

// Metric statuses.
const (
	StatusOK     = "ok"
	StatusNoData = "no_data" // 자료 없음 — skipped, not a failure
	StatusError  = "error"
)

// Params are the run inputs (audit_runs.params_json). Zero values take the defaults.
type Params struct {
	Seed string `json:"seed"`
	// ImpactSample: merged PRs measured, newest first, with PRFilesMin..PRFilesMax changed files.
	ImpactSample int `json:"impactSample"`
	PRFilesMin   int `json:"prFilesMin"`
	PRFilesMax   int `json:"prFilesMax"`
	// AskSample: merged PRs whose title is asked as a question (askRecall).
	AskSample int `json:"askSample"`
	// OwnerSample: directories compared; each needs OwnerMinPRs pull requests touching it.
	OwnerSample int `json:"ownerSample"`
	OwnerMinPRs int `json:"ownerMinPrs"`
	// PolicyTop: the best policy candidates checked for outside mentions.
	PolicyTop int `json:"policyTop"`
}

// Defaults [추정 — 첫 실측 뒤 조정].
const (
	DefaultSeed         = "atlas-audit-v1"
	DefaultImpactSample = 20
	DefaultPRFilesMin   = 2
	DefaultPRFilesMax   = 40
	DefaultOwnerSample  = 20
	DefaultAskSample    = 30
	DefaultOwnerMinPRs  = 3
	DefaultPolicyTop    = 50
)

// WithDefaults fills zero fields.
func (p Params) WithDefaults() Params {
	if p.Seed == "" {
		p.Seed = DefaultSeed
	}
	def := func(v *int, d int) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&p.ImpactSample, DefaultImpactSample)
	def(&p.PRFilesMin, DefaultPRFilesMin)
	def(&p.PRFilesMax, DefaultPRFilesMax)
	def(&p.OwnerSample, DefaultOwnerSample)
	def(&p.AskSample, DefaultAskSample)
	def(&p.OwnerMinPRs, DefaultOwnerMinPRs)
	def(&p.PolicyTop, DefaultPolicyTop)
	return p
}

// Metric is one measured check. Value is a ratio 0..1 (nil when no data);
// Num/Den are its numerator and denominator. Condition is the one-line
// measurement condition shown next to the number.
type Metric struct {
	Key        string   `json:"key"`
	Label      string   `json:"label"`
	Definition string   `json:"definition"`
	Status     string   `json:"status"`
	Value      *float64 `json:"value"`
	Num        int      `json:"num"`
	Den        int      `json:"den"`
	Display    string   `json:"display"`
	Condition  string   `json:"condition"`
	// HigherIsBetter tells the screen which direction is an improvement.
	HigherIsBetter bool   `json:"higherIsBetter"`
	Reason         string `json:"reason,omitempty"` // why no_data / error
	// Version is the judging version of a metric whose rule changed
	// (0 = the first rule). Runs of different versions are not compared.
	Version int `json:"version,omitempty"`
	// Extra holds secondary numbers (another view of the same check).
	Extra map[string]any `json:"extra,omitempty"`
	// Sample lists what was measured, row by row.
	Sample any `json:"sample,omitempty"`
}

// Report is metrics_json.
type Report struct {
	Metrics []Metric `json:"metrics"`
	// TimingsMs is how long each check took (not part of the deterministic result).
	TimingsMs map[string]int64 `json:"timingsMs"`
}

// Deps are the parts tests replace: the git reader and the impact analysis.
type Deps struct {
	Git     Git
	Analyze func(ctx context.Context, db *sql.DB, in impact.Input) (impact.Graph, error)
}

// DefaultDeps reads git with the git binary and runs the real impact analysis.
func DefaultDeps() Deps { return Deps{Git: execGit{}, Analyze: impact.Analyze} }

type check struct {
	key string
	fn  func(ctx context.Context, e *env) Metric
}

var checks = []check{
	{MImpactRecall, impactRecall},
	{MImpactAt10, impactTopK(10)},
	{MImpactAt20, impactTopK(20)},
	{MAskRecall, askRecall},
	{MOwners, ownerMatch},
	{MRoutes, routeCount},
	{MPolicy, policySupport},
	{MAreas, areaQuality},
	{MGolden, goldenCheck},
}

// env is what the checks share during one run.
type env struct {
	db          *sql.DB
	workspaceID string
	p           Params
	deps        Deps
	prs         *prIndex // loaded once, lazily
	prErr       error
	impact      *impactResult
	cochange    *cochange // co-change as of each measured PR (impact checks)
}

func (e *env) pullRequests(ctx context.Context) (*prIndex, error) {
	if e.prs == nil && e.prErr == nil {
		e.prs, e.prErr = loadPRs(ctx, e.db, e.deps.Git)
	}
	return e.prs, e.prErr
}

// Measure runs every check. A check that fails records status error and the
// run goes on; only a cancelled context stops it.
func Measure(ctx context.Context, db *sql.DB, workspaceID string, p Params, deps Deps) (Report, error) {
	e := &env{db: db, workspaceID: workspaceID, p: p.WithDefaults(), deps: deps, cochange: newCochange(db)}
	rep := Report{Metrics: make([]Metric, 0, len(checks)), TimingsMs: map[string]int64{}}
	for _, c := range checks {
		start := time.Now()
		m := c.fn(ctx, e)
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		rep.TimingsMs[c.key] = time.Since(start).Milliseconds()
		rep.Metrics = append(rep.Metrics, m)
	}
	return rep, nil
}

// --- small helpers shared by the checks ---

func ratio(num, den int) *float64 {
	if den == 0 {
		return nil
	}
	v := float64(num) / float64(den)
	return &v
}

func pct(v float64) string { return fmt.Sprintf("%.1f%%", math.Round(v*1000)/10) }

// okMetric fills value and display from num/den.
func okMetric(m Metric, num, den int) Metric {
	m.Status, m.Num, m.Den, m.Value = StatusOK, num, den, ratio(num, den)
	if m.Value == nil {
		m.Status, m.Display = StatusNoData, i18n.T("srv.audit.no_data")
		return m
	}
	m.Display = fmt.Sprintf("%s (%d/%d)", pct(*m.Value), num, den)
	return m
}

func noData(m Metric, reason string) Metric {
	m.Status, m.Display, m.Reason, m.Value = StatusNoData, i18n.T("srv.audit.no_data"), reason, nil
	return m
}

func failed(m Metric, err error) Metric {
	m.Status, m.Display, m.Reason, m.Value = StatusError, i18n.T("srv.audit.error"), err.Error(), nil
	return m
}

// pick returns n items of keys chosen by a seeded hash: the same seed and
// keys give the same sample in the same order.
func pick(keys []string, n int, seed string) []string {
	type kh struct {
		k string
		h uint64
	}
	hs := make([]kh, len(keys))
	for i, k := range keys {
		f := fnv.New64a()
		f.Write([]byte(seed + "\x00" + k))
		hs[i] = kh{k, f.Sum64()}
	}
	sort.Slice(hs, func(i, j int) bool {
		if hs[i].h != hs[j].h {
			return hs[i].h < hs[j].h
		}
		return hs[i].k < hs[j].k
	})
	out := make([]string, 0, min(n, len(hs)))
	for i := 0; i < len(hs) && i < n; i++ {
		out = append(out, hs[i].k)
	}
	return out
}

// pickEvenly is pick within each group (groups in name order), taking one
// item from each group in turn until n are taken.
func pickEvenly(keys []string, group func(string) string, n int, seed string) []string {
	groups := map[string][]string{}
	for _, k := range keys {
		groups[group(k)] = append(groups[group(k)], k)
	}
	names := sortedKeys(groups)
	for _, g := range names {
		groups[g] = pick(groups[g], len(groups[g]), seed)
	}
	var out []string
	for i := 0; len(out) < n; i++ {
		took := false
		for _, g := range names {
			if i < len(groups[g]) && len(out) < n {
				out = append(out, groups[g][i])
				took = true
			}
		}
		if !took {
			break
		}
	}
	return out
}

// latestSnapshots are the newest done snapshot of each enabled source.
type snap struct{ id, sourceID, source string }

func latestSnapshots(ctx context.Context, db *sql.DB) ([]snap, error) {
	rows, err := db.QueryContext(ctx, `SELECT s.id, s.source_id, src.name FROM snapshots s JOIN sources src ON src.id = s.source_id
		WHERE src.enabled = 1 AND s.status = 'done' AND s.id = (SELECT s2.id FROM snapshots s2
		WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1)
		ORDER BY src.name`)
	if err != nil {
		return nil, fmt.Errorf("latest snapshots: %w", err)
	}
	defer rows.Close()
	var out []snap
	for rows.Next() {
		var s snap
		if err := rows.Scan(&s.id, &s.sourceID, &s.source); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
