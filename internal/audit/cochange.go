package audit

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/forgen-team/atlas/internal/history"
	"github.com/forgen-team/atlas/internal/impact"
)

// ImpactVersion is the judging version of the impact checks
// (impactRecall, impactRecallAt10/20). Numbers of different versions are
// not compared. 1: co-change from the couplings table (as of the last
// history run — it holds the measured PR itself and later commits).
// 2 (2026-11-30): co-change counted from the commits before the PR merged.
// 3 (2026-11-30): impact.Rank orders "먼저 볼 파일" by summed log-odds of the
// evidence (#48), and recall@k carries precision@k — the ranked files differ.
// 4 (2026-11-30): extractor 9 — import edges name what they bind, a symbol's
// impact keeps only the files that take that name and the rest are
// file_import (#63); the result files and their order differ.
const ImpactVersion = 4

// cochangeWindow is the couplings window the impact analysis reads (365d).
const cochangeWindow = 365

// histCommit is one non-merge commit: when it was written and what it touched.
type histCommit struct {
	sha   string
	at    time.Time
	files []string
}

// cochange counts "changed together" as of a moment, the way the history
// pass fills the couplings table (history.couplings): over the commits of
// the year before, leaving out bulk commits for pairs, support ≥
// history.CouplingSupport and confidence = support / min(changes) ≥
// history.CouplingConfidence. Safe for concurrent use.
type cochange struct {
	db *sql.DB
	mu sync.Mutex
	// by source id: non-merge commits, oldest first
	commits map[string][]histCommit
	times   map[string]map[string]time.Time // source id → sha → authored (merges too)
}

func newCochange(db *sql.DB) *cochange {
	return &cochange{db: db, commits: map[string][]histCommit{}, times: map[string]map[string]time.Time{}}
}

func (c *cochange) load(ctx context.Context, sourceID string) ([]histCommit, map[string]time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if list, ok := c.commits[sourceID]; ok {
		return list, c.times[sourceID], nil
	}
	rows, err := c.db.QueryContext(ctx, `SELECT c.sha, c.authored_at, c.is_merge, COALESCE(f.path, '') FROM commits c
		LEFT JOIN commit_files f ON f.source_id = c.source_id AND f.sha = c.sha AND c.is_merge = 0
		WHERE c.source_id = ? ORDER BY c.sha, f.path`, sourceID)
	if err != nil {
		return nil, nil, fmt.Errorf("load commits: %w", err)
	}
	defer rows.Close()
	var list []histCommit
	times := map[string]time.Time{}
	last := ""
	for rows.Next() {
		var sha, at, path string
		var merge bool
		if err := rows.Scan(&sha, &at, &merge, &path); err != nil {
			return nil, nil, err
		}
		if sha != last {
			t, err := time.Parse(time.RFC3339, at)
			if err != nil {
				return nil, nil, fmt.Errorf("commit %s date: %w", sha, err)
			}
			times[sha], last = t, sha
			if !merge {
				list = append(list, histCommit{sha: sha, at: t})
			}
		}
		if !merge && path != "" {
			list[len(list)-1].files = append(list[len(list)-1].files, path)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].at.Before(list[j].at) })
	c.commits[sourceID], c.times[sourceID] = list, times
	return list, times, nil
}

// asOf is the co-change of the PR's source as of its merge: commits of the
// year before the merge commit (the PR's creation when the merge commit is
// not in the history), without the PR's own commits.
func (c *cochange) asOf(ctx context.Context, g Git, p *pullRequest) (impact.CouplingLookup, error) {
	list, times, err := c.load(ctx, p.sourceID)
	if err != nil {
		return nil, err
	}
	until, ok := times[p.mergeSHA]
	if !ok {
		if until, err = time.Parse(time.RFC3339, p.createdAt); err != nil {
			return nil, fmt.Errorf("PR %s: no merge time", p.externalID)
		}
	}
	own := map[string]bool{p.mergeSHA: true}
	if len(p.parents) > 1 {
		shas, err := g.Commits(ctx, p.dir, p.parents[0], p.parents[1])
		if err != nil {
			return nil, fmt.Errorf("PR %s commits: %w", p.externalID, err)
		}
		for _, s := range shas {
			own[s] = true
		}
	}
	from := until.AddDate(0, 0, -cochangeWindow)
	var window []histCommit
	for _, hc := range list {
		if !hc.at.Before(from) && hc.at.Before(until) && !own[hc.sha] {
			window = append(window, hc)
		}
	}
	prefix := p.sourceID + ":"
	return func(subject string) ([]impact.CouplingRow, error) {
		if len(subject) <= len(prefix) || subject[:len(prefix)] != prefix {
			return nil, nil // couplings are per source
		}
		return couplingsIn(window, subject[len(prefix):], prefix), nil
	}, nil
}

// couplingsIn counts the files that changed together with path in commits.
func couplingsIn(commits []histCommit, path, prefix string) []impact.CouplingRow {
	together := map[string]int{}
	churn := map[string]int{}
	for _, hc := range commits {
		has := false
		for _, f := range hc.files {
			if f == path {
				has = true
				break
			}
		}
		if !has || len(hc.files) < 2 || len(hc.files) > history.BulkCommitFiles {
			continue
		}
		for _, f := range hc.files {
			if f != path {
				together[f]++
			}
		}
	}
	if len(together) == 0 {
		return nil
	}
	for _, hc := range commits { // changes counted like history.aggregate: every commit
		for _, f := range hc.files {
			if f == path || together[f] > 0 {
				churn[f]++
			}
		}
	}
	var out []impact.CouplingRow
	for f, n := range together {
		if n < history.CouplingSupport {
			continue
		}
		conf := float64(n) / float64(min(churn[path], churn[f]))
		if conf < history.CouplingConfidence {
			continue
		}
		out = append(out, impact.CouplingRow{Other: prefix + f, Support: n, Confidence: conf})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Other < out[j].Other })
	return out
}
