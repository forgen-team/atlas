package audit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"

	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/impact"
)

// impactSample is one measured pull request.
type impactSample struct {
	PR          string   `json:"pr"`
	Source      string   `json:"source"`
	Seed        string   `json:"seed"`
	Others      int      `json:"others"`
	Found       int      `json:"found"`
	ResultFiles int      `json:"resultFiles"`
	Listed      int      `json:"listed"`           // result files other than the seed (precision denominator)
	Missed      []string `json:"missed,omitempty"` // first few not found
	// FoundAt: k → PR files among the first k ranked files.
	FoundAt map[int]int `json:"foundAt"`
	// Ranked: files in the ranked result (precision@k denominator: min(k, Ranked)).
	Ranked int `json:"ranked"`
}

const missedShown = 5

// rankCutoffs are the k of the recall@k checks.
var rankCutoffs = []int{10, 20}

// impactRecall: for recent merged PRs, change the PR's most-changed code
// file alone and see how many of the PR's other changed files the impact
// analysis (defaults) lists — walked, uses, look-together and co-changed.
func impactRecall(ctx context.Context, e *env) Metric {
	m := Metric{Key: MImpactRecall, Label: i18n.T("srv.audit.impact.label"), HigherIsBetter: true,
		Definition: i18n.T("srv.audit.impact.definition"),
		Condition: i18n.T("srv.audit.impact.condition",
			e.p.ImpactSample, e.p.PRFilesMin, e.p.PRFilesMax, impact.DefaultDepth), Version: ImpactVersion}
	res := e.impactSamples(ctx)
	if res.err != nil {
		return failed(m, res.err)
	}
	if res.noData != "" {
		return noData(m, res.noData)
	}
	samples := res.samples
	found, others, listed := 0, 0, 0
	macro := 0.0
	sizes := make([]int, len(samples))
	bySource := map[string]int{}
	for i, s := range samples {
		found += s.Found
		others += s.Others
		listed += s.Listed
		macro += float64(s.Found) / float64(s.Others)
		sizes[i] = s.ResultFiles
		bySource[s.Source]++
	}
	m = okMetric(m, found, others)
	m.Sample = samples
	median := medianInt(sizes)
	precision := ratio(found, listed)
	m.Extra = map[string]any{
		"prs":               len(samples),
		"meanPerPR":         macro / float64(len(samples)),
		"medianResultFiles": median,
		"precision":         precision,
		"precisionNum":      found,
		"precisionDen":      listed,
		"bySource":          bySource,
		"linkedPRs":         res.linked,
	}
	if precision != nil {
		m.Display += i18n.T("srv.audit.impact.precision", pct(*precision), found, listed)
	}
	m.Display += i18n.T("srv.audit.impact.median", median, len(samples))
	return m
}

// impactResult is the impact sample, measured once per run and shared by
// the recall, recall@10 and recall@20 checks.
type impactResult struct {
	samples []impactSample
	linked  int
	noData  string
	err     error
}

func (e *env) impactSamples(ctx context.Context) *impactResult {
	if e.impact != nil {
		return e.impact
	}
	r := &impactResult{}
	e.impact = r
	idx, err := e.pullRequests(ctx)
	if err != nil {
		r.err = err
		return r
	}
	r.linked = len(idx.linked)
	if len(idx.linked) == 0 {
		r.noData = i18n.T("srv.audit.no_linked_pr")
		return r
	}
	indexed, err := indexedFiles(ctx, e.db, true)
	if err != nil {
		r.err = err
		return r
	}
	if len(indexed) == 0 {
		r.noData = i18n.T("srv.audit.no_snapshot_idx")
		return r
	}
	r.samples, err = sampleImpact(ctx, e, idx, indexed)
	switch {
	case errors.Is(err, impact.ErrNoSnapshot):
		r.noData = i18n.T("srv.audit.no_snapshot_ext")
	case err != nil:
		r.err = err
	case len(r.samples) == 0:
		r.noData = i18n.T("srv.audit.impact.no_match", e.p.PRFilesMin, e.p.PRFilesMax)
	}
	return r
}

// impactTopK: share of the PR's other changed code files among the first k
// files of the ranked result ("먼저 볼 파일") — people read from the top.
func impactTopK(k int) func(ctx context.Context, e *env) Metric {
	return func(ctx context.Context, e *env) Metric {
		m := Metric{Key: fmt.Sprintf("impactRecallAt%d", k), Label: i18n.T("srv.audit.impact.topk_label", k), HigherIsBetter: true,
			Definition: i18n.T("srv.audit.impact.topk_def", k, k, k),
			Condition:  i18n.T("srv.audit.impact.topk_cond", k), Version: ImpactVersion}
		res := e.impactSamples(ctx)
		if res.err != nil {
			return failed(m, res.err)
		}
		if res.noData != "" {
			return noData(m, res.noData)
		}
		found, others, shown := 0, 0, 0
		for _, s := range res.samples {
			others += s.Others
			found += s.FoundAt[k]
			shown += min(k, s.Ranked)
		}
		m = okMetric(m, found, others)
		if p := ratio(found, shown); p != nil {
			m.Extra = map[string]any{"precision": *p, "precisionNum": found, "precisionDen": shown}
			m.Display += i18n.T("srv.audit.impact.topk_prec", k, pct(*p), found, shown)
		}
		return m
	}
}

// sampleImpact takes qualifying PRs newest first, one source at a time in
// turn (sources by name), so one busy repository does not fill the sample.
func sampleImpact(ctx context.Context, e *env, idx *prIndex, indexed map[string]map[string]bool) ([]impactSample, error) {
	queues := map[string][]*pullRequest{}
	for _, p := range idx.linked {
		queues[p.source] = append(queues[p.source], p)
	}
	order := sortedKeys(queues)
	var out []impactSample
	for len(out) < e.p.ImpactSample {
		progressed := false
		for _, src := range order {
			if len(out) >= e.p.ImpactSample {
				break
			}
			for len(queues[src]) > 0 {
				p := queues[src][0]
				queues[src] = queues[src][1:]
				progressed = true
				s, ok, err := measurePR(ctx, e, p, indexed[p.sourceID])
				if err != nil {
					return nil, err
				}
				if ok {
					out = append(out, s)
					break
				}
			}
		}
		if !progressed {
			break
		}
	}
	return out, nil
}

// couplingsAsOf is the co-change the measured PR could have known: commits
// before its merge, without its own (not the couplings table — DESIGN
// "자동 점검 판정판").
func (e *env) couplingsAsOf(ctx context.Context, p *pullRequest) (impact.CouplingLookup, error) {
	if e.cochange == nil {
		e.cochange = newCochange(e.db)
	}
	return e.cochange.asOf(ctx, e.deps.Git, p)
}

func medianInt(v []int) float64 {
	s := append([]int(nil), v...)
	sort.Ints(s)
	n := len(s)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return float64(s[n/2])
	}
	return float64(s[n/2-1]+s[n/2]) / 2
}

// measurePR runs one sample; ok is false when the PR does not qualify.
func measurePR(ctx context.Context, e *env, p *pullRequest, indexed map[string]bool) (impactSample, bool, error) {
	if len(p.files) < e.p.PRFilesMin || len(p.files) > e.p.PRFilesMax {
		return impactSample{}, false, nil
	}
	var in []FileChange
	for _, f := range p.files {
		if indexed[f.Path] {
			in = append(in, f)
		}
	}
	if len(in) < 2 {
		return impactSample{}, false, nil
	}
	seed := seedFile(in)
	asOf, err := e.couplingsAsOf(ctx, p)
	if err != nil {
		return impactSample{}, false, err
	}
	g, err := e.deps.Analyze(ctx, e.db, impact.Input{Kind: impact.KindSymbols, Targets: []string{p.sourceID + ":" + seed}, NoLLM: true, Couplings: asOf})
	if errors.Is(err, impact.ErrBadInput) {
		return impactSample{}, false, nil // the seed is not in the extracted snapshot
	}
	if err != nil {
		return impactSample{}, false, err
	}
	got := resultSet(g)
	top := map[string]int{} // key → 1-based rank
	ranked := impact.Rank(g)
	for i, r := range ranked {
		top[r.Source+"\x00"+r.Path] = i + 1
	}
	s := impactSample{PR: p.externalID, Source: p.source, Seed: seed, ResultFiles: len(got), Listed: len(got), FoundAt: map[int]int{}, Ranked: len(ranked)}
	if got[p.source+"\x00"+seed] {
		s.Listed--
	}
	for _, f := range in {
		if f.Path == seed {
			continue
		}
		s.Others++
		if at := top[p.source+"\x00"+f.Path]; at > 0 {
			for _, k := range rankCutoffs {
				if at <= k {
					s.FoundAt[k]++
				}
			}
		}
		if got[p.source+"\x00"+f.Path] {
			s.Found++
		} else if len(s.Missed) < missedShown {
			s.Missed = append(s.Missed, f.Path)
		}
	}
	return s, true, nil
}

// seedFile is the most-changed non-test file (any file when all are tests).
func seedFile(files []FileChange) string {
	best, bestTest := "", true
	bestLines := -1
	for _, f := range files {
		t := filerole.IsTest(f.Path)
		better := false
		switch {
		case bestTest && !t:
			better = true
		case bestTest == t && f.Lines > bestLines:
			better = true
		case bestTest == t && f.Lines == bestLines && f.Path < best:
			better = true
		}
		if better {
			best, bestTest, bestLines = f.Path, t, f.Lines
		}
	}
	return best
}

// resultSet is every file the result lists: seeds, walked nodes, uses,
// look-together, reached tests (their own section) and co-changed files
// (key: source name + path). Hidden noise is not listed.
func resultSet(g impact.Graph) map[string]bool {
	out := map[string]bool{}
	for _, list := range [][]impact.Node{g.Seeds, g.Nodes, g.Uses, g.Related, g.Tests.Files} {
		for _, n := range list {
			out[n.Source+"\x00"+n.Path] = true
		}
	}
	for _, c := range g.Coupled {
		out[c.Source+"\x00"+c.Path] = true
	}
	return out
}

// codeLangs are the files.lang values of program code.
var codeLangs = impact.CodeLangs

// indexedFiles: source id → paths stored (not excluded) in its latest
// snapshot; codeOnly keeps program code only.
func indexedFiles(ctx context.Context, db *sql.DB, codeOnly bool) (map[string]map[string]bool, error) {
	snaps, err := latestSnapshots(ctx, db)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]bool{}
	for _, s := range snaps {
		rows, err := db.QueryContext(ctx, `SELECT path, COALESCE(lang,'') FROM files WHERE snapshot_id = ? AND excluded_reason IS NULL`, s.id)
		if err != nil {
			return nil, fmt.Errorf("files: %w", err)
		}
		set := map[string]bool{}
		for rows.Next() {
			var p, lang string
			if err := rows.Scan(&p, &lang); err != nil {
				rows.Close()
				return nil, err
			}
			if !codeOnly || codeLangs[lang] {
				set[p] = true
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		out[s.sourceID] = set
	}
	return out, nil
}

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
