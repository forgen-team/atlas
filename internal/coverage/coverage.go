// Package coverage tells what code an answer read and what it could not:
// the commit and commit date of each repository snapshot the answer used,
// and the submodules of those snapshots whose files are in no snapshot (no
// linked source, not embedded in the parent). 질문(ask) and 변경 영향
// (impactask) put it at the top of an answer, so a reader sees that the
// code was months old or a submodule was never read (2026-12-10: an ERP
// answer read a backend snapshot 7,504 commits behind origin and none of the
// utilities submodule, and the screen showed only the commit hash).
//
// It is computed when the answer is served, from the snapshots table, so
// turns stored before it show it too. A Witems full copy carries the same
// snapshots table (internal/fullsync keeps it), so the copy answers the same.
package coverage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"
)

// StaleAfter: an answer's code is old when one of its repositories was last
// checked against origin longer ago than this, or never (SyncedAt empty).
// Sync reads origin's tip (git.Tip), so a repository synced lately is
// current however old its last commit is; one not synced for a week may be
// behind.
const StaleAfter = 7 * 24 * time.Hour

// commitLen is the commit prefix shown.
const commitLen = 7

// Querier is what coverage reads with (*sql.DB, *sql.Tx).
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Repo is one repository snapshot the answer read.
type Repo struct {
	Name        string `json:"name"`
	Commit      string `json:"commit"`                // first 7 characters
	CommittedAt string `json:"committedAt,omitempty"` // as git gave it (ISO 8601 with the committer's offset)
	// SyncedAt: when Sync last fetched origin for it (sources.last_ok_at,
	// UTC), given only while the snapshot is still its source's newest: an
	// older snapshot (an earlier answer's) was not checked then. Empty: unknown.
	SyncedAt string `json:"syncedAt,omitempty"`
}

// Submodule is a submodule of a read snapshot whose repository the answer
// read nowhere: not a read repository, not linked or embedded in any read
// snapshot. One per repository name (the first parent by name, then path).
type Submodule struct {
	Repo string `json:"repo"` // the parent repository's name
	Path string `json:"path"` // the submodule's path in the parent
	Name string `json:"name"` // the submodule repository's name (its URL's last part, else the path's)
}

// Coverage is what an answer read and did not.
type Coverage struct {
	// Repos: never checked first (oldest commit first), then least lately synced.
	Repos  []Repo      `json:"repos"`
	Unseen []Submodule `json:"unseen"`
	// Oldest is the earliest SyncedAt of Repos ("" when one was never checked).
	// Stale when one was never checked or Oldest is older than StaleAfter.
	Oldest string `json:"oldest,omitempty"`
	Stale  bool   `json:"stale"`
}

// submodule is the part of snapshots.submodules_json read here
// (internal/connector/git.Submodule). Embedded: the parent snapshot holds
// the submodule's files under its path.
type submodule struct {
	Path           string `json:"path"`
	URL            string `json:"url"`
	LinkedSourceID string `json:"linkedSourceId"`
	Embedded       bool   `json:"embedded"`
}

// ForSnapshots is the coverage of the given snapshot ids (unknown ids are
// skipped); nil when none is known.
func ForSnapshots(ctx context.Context, db Querier, ids []string, now time.Time) (*Coverage, error) {
	ids = nonEmpty(ids)
	if len(ids) == 0 {
		return nil, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	q := `SELECT src.name, sn.commit_sha, COALESCE(sn.committed_at, ''), CASE WHEN sn.id = (SELECT t.id FROM snapshots t WHERE t.source_id = sn.source_id AND t.status = 'done' ORDER BY t.taken_at DESC, t.id DESC LIMIT 1) THEN COALESCE(src.last_ok_at, '') ELSE '' END, sn.submodules_json
		FROM snapshots sn JOIN sources src ON src.id = sn.source_id
		WHERE sn.id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`
	return read(ctx, db, q, args, now)
}

// asOfSnapshots is extract.LatestCodeSnapshots as it was at a time: the
// newest done, extracted snapshot of each enabled source taken at or
// before it — the set an impact run walked.
const asOfSnapshots = `SELECT src.name, s.commit_sha, COALESCE(s.committed_at, ''), CASE WHEN s.id = (SELECT t.id FROM snapshots t WHERE t.source_id = s.source_id AND t.status = 'done' ORDER BY t.taken_at DESC, t.id DESC LIMIT 1) THEN COALESCE(src.last_ok_at, '') ELSE '' END, s.submodules_json
	FROM snapshots s JOIN sources src ON src.id = s.source_id
	WHERE src.enabled = 1 AND s.status = 'done' AND EXISTS (SELECT 1 FROM extract_runs r WHERE r.snapshot_id = s.id)
	AND s.id = (SELECT s2.id FROM snapshots s2 WHERE s2.source_id = s.source_id AND s2.status = 'done' AND s2.taken_at <= ?
		ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1)`

// AsOf is the coverage of the code snapshots an impact run read when it
// was made at `at` (id.Now format; impact runs do not store their snapshot
// ids). nil when there was none.
func AsOf(ctx context.Context, db Querier, at string, now time.Time) (*Coverage, error) {
	if at == "" {
		return nil, nil
	}
	return read(ctx, db, asOfSnapshots, []any{at}, now)
}

func read(ctx context.Context, db Querier, q string, args []any, now time.Time) (*Coverage, error) {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("coverage: %w", err)
	}
	defer rows.Close()
	c := &Coverage{Repos: []Repo{}, Unseen: []Submodule{}}
	read := map[string]bool{} // repository names the answer read, as a source or inside a parent
	var missing []Submodule
	for rows.Next() {
		var name, commit, at, synced, subsJSON string
		if err := rows.Scan(&name, &commit, &at, &synced, &subsJSON); err != nil {
			return nil, err
		}
		c.Repos = append(c.Repos, Repo{Name: name, Commit: short(commit), CommittedAt: at, SyncedAt: synced})
		read[name] = true
		var subs []submodule
		if err := json.Unmarshal([]byte(subsJSON), &subs); err != nil {
			return nil, fmt.Errorf("coverage: submodules of %s: %w", name, err)
		}
		for _, s := range subs {
			if s.LinkedSourceID != "" || s.Embedded {
				read[subName(s)] = true
				continue
			}
			missing = append(missing, Submodule{Repo: name, Path: s.Path, Name: subName(s)})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(missing, func(a, b int) bool {
		if missing[a].Repo != missing[b].Repo {
			return missing[a].Repo < missing[b].Repo
		}
		return missing[a].Path < missing[b].Path
	})
	for _, m := range missing {
		if !read[m.Name] {
			read[m.Name] = true // once per name
			c.Unseen = append(c.Unseen, m)
		}
	}
	if len(c.Repos) == 0 {
		return nil, nil
	}
	finish(c, now)
	return c, nil
}

// finish orders Repos and sets Oldest and Stale.
func finish(c *Coverage, now time.Time) {
	synced := make(map[int]time.Time, len(c.Repos))
	committed := make(map[int]time.Time, len(c.Repos))
	for i, r := range c.Repos {
		if t, err := time.Parse(time.RFC3339, r.SyncedAt); err == nil {
			synced[i] = t
		}
		if t, err := time.Parse(time.RFC3339, r.CommittedAt); err == nil {
			committed[i] = t
		}
	}
	idx := make([]int, len(c.Repos))
	for i := range idx {
		idx[i] = i
	}
	// before: never checked before checked; then the earlier time (sync, or
	// commit for the never checked) first, undated last; then by name.
	before := func(a, b int) bool {
		sa, oka := synced[a]
		sb, okb := synced[b]
		if oka != okb {
			return okb
		}
		ta, tb := sa, sb
		hasA, hasB := oka, okb
		if !oka {
			ta, hasA = committed[a]
			tb, hasB = committed[b]
		}
		if hasA != hasB {
			return hasA
		}
		if hasA && !ta.Equal(tb) {
			return ta.Before(tb)
		}
		return c.Repos[a].Name < c.Repos[b].Name
	}
	sort.SliceStable(idx, func(a, b int) bool { return before(idx[a], idx[b]) })
	sorted := make([]Repo, len(idx))
	for i, j := range idx {
		sorted[i] = c.Repos[j]
	}
	c.Repos = sorted
	if oldest, ok := synced[idx[0]]; ok {
		c.Oldest = sorted[0].SyncedAt
		c.Stale = now.Sub(oldest) > StaleAfter
	} else {
		c.Stale = true
	}
}

func subName(s submodule) string {
	if u := strings.TrimSuffix(strings.TrimRight(s.URL, "/"), ".git"); u != "" {
		// scp-like "git@host:org/name" and URLs alike end in the name.
		if i := strings.LastIndexAny(u, "/:"); i >= 0 {
			u = u[i+1:]
		}
		if u != "" {
			return u
		}
	}
	return path.Base(s.Path)
}

func short(commit string) string {
	if len(commit) > commitLen {
		return commit[:commitLen]
	}
	return commit
}

func nonEmpty(ids []string) []string {
	out := ids[:0:0]
	seen := map[string]bool{}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
