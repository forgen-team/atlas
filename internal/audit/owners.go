package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/history"
	"github.com/forgen-team/atlas/internal/i18n"
)

// ownerSample is one compared directory.
type ownerSample struct {
	Source  string   `json:"source"`
	Path    string   `json:"path"`
	PRs     int      `json:"prs"`
	PRTop   string   `json:"prTop"`
	Owners  []string `json:"owners"`
	MatchBy string   `json:"matchBy,omitempty"` // name | pr_commits | "" (no match)
}

const ownerTop = 2 // history owners compared

// dirStat counts, for one directory, the pull requests that touched it and
// the people on them (author, approvers, assignees of linked issues).
type dirStat struct {
	sourceID, source, path string
	prs                    int
	people                 map[string]int
	authors                map[string]int
}

// ownerMatch: does the person most often on the pull requests of a directory
// (author, reviewer, issue assignee) appear among the top history owners?
func ownerMatch(ctx context.Context, e *env) Metric {
	m := Metric{Key: MOwners, Label: i18n.T("srv.audit.owners.label"), HigherIsBetter: true,
		Definition: i18n.T("srv.audit.owners.definition", ownerTop)}
	idx, err := e.pullRequests(ctx)
	if err != nil {
		return failed(m, err)
	}
	if len(idx.linked) == 0 {
		return noData(m, i18n.T("srv.audit.no_linked_pr"))
	}
	window := ownerWindow(idx.linked)
	m.Condition = i18n.T("srv.audit.owners.condition",
		e.p.OwnerSample, e.p.OwnerMinPRs, window, assigneeNote(idx))
	owners, err := loadOwners(ctx, e.db, window)
	if err != nil {
		return failed(m, err)
	}
	indexed, err := indexedFiles(ctx, e.db, false)
	if err != nil {
		return failed(m, err)
	}
	stats := dirStats(idx, indexed)
	var keys []string
	for k, d := range stats {
		if d.prs >= e.p.OwnerMinPRs && len(owners[d.sourceID+":"+d.path]) > 0 {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return noData(m, i18n.T("srv.audit.owners.no_dirs", e.p.OwnerMinPRs))
	}
	r, err := newNameResolver(ctx, e.db)
	if err != nil {
		return failed(m, err)
	}
	hits, strict, byAuthor := 0, 0, 0
	var samples []ownerSample
	sourceOf := func(k string) string { return stats[k].source }
	for _, k := range pickEvenly(keys, sourceOf, e.p.OwnerSample, e.p.Seed) {
		d := stats[k]
		top := topPerson(d.people)
		hist := owners[d.sourceID+":"+d.path]
		s := ownerSample{Source: d.source, Path: d.path, PRs: d.prs, PRTop: top}
		want := map[string]bool{}
		for _, o := range hist {
			s.Owners = append(s.Owners, r.display[o])
			want[o] = true
		}
		switch {
		case anyIn(r.byName(top), want):
			s.MatchBy = "name"
			strict++
			hits++
		case anyIn(r.byPRCommits(ctx, e, idx, top), want):
			s.MatchBy = "pr_commits"
			hits++
		}
		if a := topPerson(d.authors); anyIn(r.byName(a), want) || anyIn(r.byPRCommits(ctx, e, idx, a), want) {
			byAuthor++
		}
		samples = append(samples, s)
	}
	m = okMetric(m, hits, len(samples))
	m.Sample = samples
	resolved, people := r.coverage(ctx, e, idx)
	m.Extra = map[string]any{
		"nameOnly":          *ratio(strict, len(samples)),
		"authorOnly":        *ratio(byAuthor, len(samples)),
		"window":            window,
		"candidateDirs":     len(keys),
		"prPeople":          people,
		"prPeopleResolved":  resolved,
		"prPeopleResolveBy": i18n.T("srv.audit.owners.resolve_by"),
	}
	m.Display += i18n.T("srv.audit.owners.author_only", pct(float64(byAuthor)/float64(len(samples))))
	return m
}

func assigneeNote(idx *prIndex) string {
	if len(idx.assignees) == 0 {
		return i18n.T("srv.audit.assignees_none")
	}
	return i18n.T("srv.audit.assignees_n", len(idx.assignees))
}

// ownerWindow matches the history window to the period the pull requests
// span (from their dates, not the clock, so a rerun gives the same window).
func ownerWindow(prs []*pullRequest) string {
	var oldest, newest time.Time
	for _, p := range prs {
		t, err := time.Parse(time.RFC3339Nano, p.createdAt)
		if err != nil {
			continue
		}
		if oldest.IsZero() || t.Before(oldest) {
			oldest = t
		}
		if t.After(newest) {
			newest = t
		}
	}
	switch age := newest.Sub(oldest); {
	case age <= 90*24*time.Hour:
		return "90d"
	case age <= 365*24*time.Hour:
		return "365d"
	}
	return "all"
}

// dirStats aggregates the pull requests per (source, 2-level directory),
// counting only files of the latest snapshot (not submodule pointers or
// deleted files).
func dirStats(idx *prIndex, indexed map[string]map[string]bool) map[string]*dirStat {
	out := map[string]*dirStat{}
	for _, p := range idx.linked {
		people := prPeople(p, idx.assignees)
		seen := map[string]bool{}
		for _, f := range p.files {
			parts := strings.Split(f.Path, "/")
			if len(parts) < 3 || !indexed[p.sourceID][f.Path] {
				continue
			}
			dir := parts[0] + "/" + parts[1]
			k := p.sourceID + ":" + dir
			if seen[k] {
				continue
			}
			seen[k] = true
			d := out[k]
			if d == nil {
				d = &dirStat{sourceID: p.sourceID, source: p.source, path: dir, people: map[string]int{}, authors: map[string]int{}}
				out[k] = d
			}
			d.prs++
			if p.author != "" {
				d.authors[p.author]++
			}
			for _, who := range people {
				d.people[who]++
			}
		}
	}
	return out
}

// prPeople: author, approvers and linked issue assignees, each once.
func prPeople(p *pullRequest, assignees map[string]string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(n string) {
		n = strings.TrimSpace(n)
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	add(p.author)
	for _, a := range p.approvers {
		add(a)
	}
	for _, k := range p.issueKeys {
		add(assignees[k])
	}
	return out
}

func topPerson(people map[string]int) string {
	best, n := "", -1
	for _, who := range sortedKeys(people) {
		if people[who] > n {
			best, n = who, people[who]
		}
	}
	return best
}

func anyIn(ids []string, want map[string]bool) bool {
	for _, id := range ids {
		if want[id] {
			return true
		}
	}
	return false
}

// loadOwners: subject (source id:path) → top identities of the window.
func loadOwners(ctx context.Context, db *sql.DB, window string) (map[string][]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT subject_id, value, params_json FROM metrics WHERE name = 'ownership' AND window = ?
		ORDER BY subject_id, value DESC, params_json`, window)
	if err != nil {
		return nil, fmt.Errorf("ownership: %w", err)
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var subj, params string
		var v float64
		if err := rows.Scan(&subj, &v, &params); err != nil {
			return nil, err
		}
		var p struct {
			Identity string `json:"identity"`
		}
		if json.Unmarshal([]byte(params), &p) != nil || p.Identity == "" || len(out[subj]) >= ownerTop {
			continue
		}
		out[subj] = append(out[subj], p.Identity)
	}
	return out, rows.Err()
}

// nameResolver maps a person's name from a pull request or issue tracker
// to git identities: first by the identity merge rule (normalized name equal
// to an alias or display name), else by the authors of that person's own PR
// commits (the identity with most of them, if it has at least half).
type nameResolver struct {
	byNorm  map[string][]string
	display map[string]string
	viaPR   map[string][]string // cache
}

func newNameResolver(ctx context.Context, db *sql.DB) (*nameResolver, error) {
	r := &nameResolver{byNorm: map[string][]string{}, display: map[string]string{}, viaPR: map[string][]string{}}
	add := func(key, idn string) {
		if key == "" {
			return
		}
		for _, x := range r.byNorm[key] {
			if x == idn {
				return
			}
		}
		r.byNorm[key] = append(r.byNorm[key], idn)
	}
	rows, err := db.QueryContext(ctx, `SELECT id, display_name FROM identities ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("identities: %w", err)
	}
	for rows.Next() {
		var idn, name string
		if err := rows.Scan(&idn, &name); err != nil {
			rows.Close()
			return nil, err
		}
		r.display[idn] = name
		add(history.NormName(name), idn)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = db.QueryContext(ctx, `SELECT identity_id, value FROM identity_aliases WHERE system = ? ORDER BY identity_id, value`, history.AliasName)
	if err != nil {
		return nil, fmt.Errorf("aliases: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var idn, v string
		if err := rows.Scan(&idn, &v); err != nil {
			return nil, err
		}
		add(v, idn)
	}
	return r, rows.Err()
}

func (r *nameResolver) byName(name string) []string { return r.byNorm[history.NormName(name)] }

// prCommitsPerPerson bounds the git calls spent on one person.
const prCommitsPerPerson = 10

// byPRCommits votes with the commit authors of up to prCommitsPerPerson
// merge-commit pull requests the person authored.
func (r *nameResolver) byPRCommits(ctx context.Context, e *env, idx *prIndex, name string) []string {
	if ids, ok := r.viaPR[name]; ok {
		return ids
	}
	votes := map[string]int{}
	total, used := 0, 0
	for _, p := range idx.linked {
		if used >= prCommitsPerPerson {
			break
		}
		if p.author != name || len(p.parents) < 2 {
			continue
		}
		used++
		shas, err := e.deps.Git.Commits(ctx, p.dir, p.parents[0], p.parents[1])
		if err != nil {
			continue // a broken range only loses one vote
		}
		for _, sha := range shas {
			var idn sql.NullString
			if e.db.QueryRowContext(ctx, `SELECT author_identity FROM commits WHERE source_id = ? AND sha = ?`, p.sourceID, sha).Scan(&idn) == nil && idn.Valid {
				votes[idn.String]++
				total++
			}
		}
	}
	var out []string
	if top := topPerson(votes); top != "" && votes[top]*2 >= total {
		out = []string{top}
	}
	r.viaPR[name] = out
	return out
}

// coverage counts the distinct PR people and how many map to an identity.
func (r *nameResolver) coverage(ctx context.Context, e *env, idx *prIndex) (resolved, people int) {
	seen := map[string]bool{}
	for _, p := range idx.linked {
		for _, who := range prPeople(p, idx.assignees) {
			if seen[who] {
				continue
			}
			seen[who] = true
			people++
			if len(r.byName(who)) > 0 || len(r.byPRCommits(ctx, e, idx, who)) > 0 {
				resolved++
			}
		}
	}
	return resolved, people
}
