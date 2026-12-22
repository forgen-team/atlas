// Package changes keeps the change log of each repository's base branch
// (2026-12-17 owner: "기준으로 보는 브랜치에 변경이 있을 때마다 기록 … 기능 단위로
// 뭐가 바뀌었고, 이걸로 인해 무엇들이 영향 받는지").
//
// After a collection the Mac calls Record: for every git source whose newest
// snapshot is at a commit the log has not seen, one row — the commits since
// the last row, the features added, removed and touched in this repository,
// and the change impact of last..new (an impact run, whose graph the screen
// groups by feature). The first row of a repository and branch is a start:
// there is nothing to compare with yet.
package changes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/impact"
)

// CommitsKept bounds the commits stored on one row (the count is all of them).
const CommitsKept = 200

// Listed is how many rows List returns.
const Listed = 200

// Feature is a feature as one row saw it: its files in this repository.
// Get adds, to a changed feature, what changed in it and what uses that.
type Feature struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Files []string `json:"files,omitempty"`
	// Symbols are its changed functions, handlers and other symbols with
	// their changed lines (MoreSymbols: left out).
	Symbols     []Symbol `json:"symbols,omitempty"`
	MoreSymbols int      `json:"moreSymbols,omitempty"`
	// Reaches are places outside the change that use those symbols (MoreReaches: left out).
	Reaches     []Reach `json:"reaches,omitempty"`
	MoreReaches int     `json:"moreReaches,omitempty"`
	// Parts: an added feature's screens, routes, functions and tables now, a
	// removed one's before (MoreParts: left out); Users: of a removed one,
	// the places that used its removed parts (MoreUsers: left out).
	Parts     []Part `json:"parts,omitempty"`
	MoreParts int    `json:"moreParts,omitempty"`
	Users     []User `json:"users,omitempty"`
	MoreUsers int    `json:"moreUsers,omitempty"`
}

// diffVersion is the Diff a row records now: 1 added Renamed and Breaking,
// 2 left out of Changed the files that changed only comments. Rows recorded
// before get them when read (complete).
const diffVersion = 2

// Diff is what changed between two rows, by feature.
type Diff struct {
	Added   []Feature `json:"added"`
	Removed []Feature `json:"removed"`
	// Changed are features of both rows whose files in this repository the
	// commits touched (Files: the touched ones).
	Changed []Feature `json:"changed"`
	// Renamed are features under a new id or name with the same files.
	Renamed []Renamed `json:"renamed"`
	// Breaking are the routes, tables, columns and exported names taken away
	// or renamed (at most BreaksKept; BreaksMore: the rest).
	Breaking   []Break `json:"breaking"`
	BreaksMore int     `json:"breaksMore,omitempty"`
	V          int     `json:"v,omitempty"`
	// Releases are the release branches and version tags the commits brought
	// in (at most ReleasesKept; MoreReleases: the rest); ReleasesRead: they
	// were worked out (the repository had both commits).
	Releases     []git.Release `json:"releases,omitempty"`
	MoreReleases int           `json:"moreReleases,omitempty"`
	ReleasesRead bool          `json:"releasesRead,omitempty"`
	// BreaksFix are the kept breaking changes something still uses, of
	// BreaksChecked whose users were looked for; VerdictsRead: worked out.
	BreaksFix     int  `json:"breaksFix,omitempty"`
	BreaksChecked int  `json:"breaksChecked,omitempty"`
	VerdictsRead  bool `json:"verdictsRead,omitempty"`
}

// Summary is a row of the list.
type Summary struct {
	ID          string `json:"id"`
	SourceID    string `json:"sourceId"`
	Repo        string `json:"repo"`
	Branch      string `json:"branch"`
	Kind        string `json:"kind"` // start | change
	PrevCommit  string `json:"prevCommit,omitempty"`
	Commit      string `json:"commit"`
	CommittedAt string `json:"committedAt,omitempty"`
	RecordedAt  string `json:"recordedAt"`
	CommitCount int    `json:"commitCount"`
	Added       int    `json:"added"`
	Removed     int    `json:"removed"`
	Changed     int    `json:"changed"`
	Renamed     int    `json:"renamed"`
	Breaking    int    `json:"breaking"`
	Affected    int    `json:"affected"`
	ImpactRunID string `json:"impactRunId,omitempty"`
	Error       string `json:"error,omitempty"`
	// Releases: the release branches and version tags it brought in.
	Releases     []git.Release `json:"releases"`
	MoreReleases int           `json:"moreReleases,omitempty"`
	// BreakingFix of the breaking changes are still used (fix needed),
	// BreakingChecked had their users looked for; Judged: both worked out.
	BreakingFix     int  `json:"breakingFix"`
	BreakingChecked int  `json:"breakingChecked"`
	Judged          bool `json:"judged"`
}

// Change is one row in full.
type Change struct {
	Summary
	Commits  []git.Commit `json:"commits"`
	Features Diff         `json:"features"`
	// Files is how many files the commits changed (from the impact run; Get only).
	Files int `json:"files,omitempty"`

	snapshotID string
	features   []Feature // the features of this row (features_json)
}

// ErrNotFound: no row with that id.
var ErrNotFound = errors.New("change not found")

const columns = `id, source_id, repo, branch, kind, COALESCE(prev_commit, ''), commit_sha, COALESCE(committed_at, ''), recorded_at,
	commit_count, commits_json, diff_json, affected, COALESCE(impact_run_id, ''), COALESCE(error, ''), snapshot_id, features_json`

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Change, error) {
	var c Change
	var commits, diff, feats string
	if err := row.Scan(&c.ID, &c.SourceID, &c.Repo, &c.Branch, &c.Kind, &c.PrevCommit, &c.Commit, &c.CommittedAt, &c.RecordedAt,
		&c.CommitCount, &commits, &diff, &c.Affected, &c.ImpactRunID, &c.Error, &c.snapshotID, &feats); err != nil {
		return c, err
	}
	if err := json.Unmarshal([]byte(feats), &c.features); err != nil {
		return c, fmt.Errorf("change %s features: %w", c.ID, err)
	}
	if err := json.Unmarshal([]byte(commits), &c.Commits); err != nil {
		return c, fmt.Errorf("change %s commits: %w", c.ID, err)
	}
	if err := json.Unmarshal([]byte(diff), &c.Features); err != nil {
		return c, fmt.Errorf("change %s diff: %w", c.ID, err)
	}
	if c.Commits == nil {
		c.Commits = []git.Commit{}
	}
	c.Features = c.Features.nonNil()
	c.count()
	return c, nil
}

func (c *Change) count() {
	d := c.Features
	c.Added, c.Removed, c.Changed, c.Renamed = len(d.Added), len(d.Removed), len(d.Changed), len(d.Renamed)
	c.Breaking = len(d.Breaking) + d.BreaksMore
	c.Releases, c.MoreReleases = d.Releases, d.MoreReleases
	c.BreakingFix, c.BreakingChecked, c.Judged = d.BreaksFix, d.BreaksChecked, d.VerdictsRead
	if c.Releases == nil {
		c.Releases = []git.Release{}
	}
}

func (d Diff) nonNil() Diff {
	for _, l := range []*[]Feature{&d.Added, &d.Removed, &d.Changed} {
		if *l == nil {
			*l = []Feature{}
		}
	}
	if d.Renamed == nil {
		d.Renamed = []Renamed{}
	}
	if d.Breaking == nil {
		d.Breaking = []Break{}
	}
	return d
}

// List is the newest rows first.
func List(ctx context.Context, db *sql.DB) ([]Summary, error) {
	list, err := listed(ctx, db)
	if err != nil {
		return nil, err
	}
	out := make([]Summary, len(list))
	for i, c := range list {
		out[i] = c.Summary
	}
	return out, nil
}

// listed are the rows List gives, completed, in full.
func listed(ctx context.Context, db *sql.DB) ([]Change, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+columns+` FROM base_changes ORDER BY recorded_at DESC, rowid DESC LIMIT ?`, Listed)
	if err != nil {
		return nil, fmt.Errorf("list changes: %w", err)
	}
	out := []Change{}
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	seen := structures{} // a row's snapshot is the next row's one before
	for i := range out {
		if err := complete(ctx, db, &out[i], seen); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Get is one row, with what changed in each changed feature and what uses it.
func Get(ctx context.Context, db *sql.DB, changeID string) (Change, error) {
	c, err := scan(db.QueryRowContext(ctx, `SELECT `+columns+` FROM base_changes WHERE id = ?`, changeID))
	if errors.Is(err, sql.ErrNoRows) {
		return Change{}, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	if err := complete(ctx, db, &c, structures{}); err != nil {
		return c, err
	}
	one := []Change{c}
	if err := withReleases(ctx, db, one); err != nil {
		return c, err
	}
	c = one[0]
	return c, detail(ctx, db, &c)
}

// completed keeps what complete worked out per row: a row does not change
// once written.
var completed = struct {
	sync.Mutex
	m map[string]Diff
}{m: map[string]Diff{}}

// complete gives a row recorded before diffVersion its renamed features and
// breaking changes, from the rows' features, the impact run's changed files
// and the two snapshots (none when a snapshot is gone), and leaves out of
// Changed the files that changed only comments.
func complete(ctx context.Context, db *sql.DB, c *Change, seen structures) error {
	if c.Kind != "change" || c.Features.V >= diffVersion {
		return nil
	}
	completed.Lock()
	d, ok := completed.m[c.ID]
	completed.Unlock()
	if !ok {
		d = c.Features
		if d.V < 1 {
			before, err := featuresAt(ctx, db, c.SourceID, c.PrevCommit)
			if err != nil {
				return err
			}
			touched, err := touchedOfRun(ctx, db, c.Repo, c.ImpactRunID)
			if err != nil {
				return err
			}
			d = pairRenames(d, before, c.features, touched)
			breaks, err := breaksBetween(ctx, db, seen, c.Repo, c.SourceID, c.PrevCommit, c.snapshotID)
			if err != nil {
				return err
			}
			d.Breaking, d.BreaksMore = keepBreaks(breaks)
		}
		prev, err := snapshotAt(ctx, db, c.SourceID, c.PrevCommit)
		if err != nil {
			return err
		}
		if d, err = newTexts(db).dropQuiet(ctx, d, c.Repo, prev, c.snapshotID); err != nil {
			return err
		}
		d.V = diffVersion
		completed.Lock()
		if len(completed.m) >= 2*Listed {
			completed.m = map[string]Diff{}
		}
		completed.m[c.ID] = d
		completed.Unlock()
	}
	// the releases may have been stored after the row was completed
	d.Releases, d.MoreReleases, d.ReleasesRead = c.Features.Releases, c.Features.MoreReleases, c.Features.ReleasesRead
	d.BreaksFix, d.BreaksChecked, d.VerdictsRead = c.Features.BreaksFix, c.Features.BreaksChecked, c.Features.VerdictsRead
	c.Features = d.nonNil()
	c.count()
	return nil
}

// featuresAt are the features of the source's row at the commit (none if no row has it).
func featuresAt(ctx context.Context, db *sql.DB, sourceID, commit string) ([]Feature, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT features_json FROM base_changes WHERE source_id = ? AND commit_sha = ?
		ORDER BY recorded_at DESC, rowid DESC LIMIT 1`, sourceID, commit).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("features at %s: %w", commit, err)
	}
	var out []Feature
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("features at %s: %w", commit, err)
	}
	return out, nil
}

// touchedOfRun are the changed files of an impact run, as file keys of the repository.
func touchedOfRun(ctx context.Context, db *sql.DB, repo, runID string) (map[string]bool, error) {
	if runID == "" {
		return map[string]bool{}, nil
	}
	var raw sql.NullString
	err := db.QueryRowContext(ctx, `SELECT json_extract(graph_json, '$.diff') FROM impact_runs WHERE id = ?`, runID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !raw.Valid) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("impact run diff: %w", err)
	}
	var diff impact.DiffInfo
	if err := json.Unmarshal([]byte(raw.String), &diff); err != nil {
		return nil, fmt.Errorf("impact run diff: %w", err)
	}
	return touchedFiles(repo, &impact.Graph{Diff: &diff}), nil
}

// breaksBetween are the breaking changes from the source's snapshot at prev to the snapshot now.
func breaksBetween(ctx context.Context, db *sql.DB, seen structures, repo, sourceID, prev, nowSnapshot string) ([]Break, error) {
	prevSnapshot, err := snapshotAt(ctx, db, sourceID, prev)
	if err != nil || prevSnapshot == "" {
		return nil, err
	}
	before, ok, err := seen.load(ctx, db, prevSnapshot)
	if err != nil || !ok {
		return nil, err
	}
	now, ok, err := seen.load(ctx, db, nowSnapshot)
	// rows go newest first: this snapshot was the one before of a newer row, if any
	delete(seen, nowSnapshot)
	if err != nil || !ok {
		return nil, err
	}
	return compareStructure(repo, before, now), nil
}

func keepBreaks(list []Break) ([]Break, int) {
	if len(list) > BreaksKept {
		return list[:BreaksKept], len(list) - BreaksKept
	}
	return list, 0
}

// FeatureList gives the workspace's features (named as the screens name
// them); Record calls it once, only when some repository moved.
type FeatureList func(ctx context.Context) ([]flow.Feature, error)

// Record adds a row for each enabled git source with a base branch whose
// newest snapshot is at a commit its last row has not seen, and returns how
// many it added. A source without a base is left out: its snapshot follows
// whatever branch is checked out, and every switch would read as a new
// start. One source failing does not stop the others (its error is logged
// and joined).
func Record(ctx context.Context, db *sql.DB, workspaceID string, features FeatureList) (int, error) {
	sources, err := git.List(ctx, db)
	if err != nil {
		return 0, err
	}
	var all []flow.Feature
	loaded := false
	added := 0
	var errs []error
	for _, src := range sources {
		if !src.Enabled || src.Base == "" {
			continue
		}
		if err := storeReleases(ctx, db, src); err != nil {
			errs = append(errs, err)
		}
		if err := storeVerdicts(ctx, db, src.ID); err != nil {
			errs = append(errs, err)
		}
		snap, ok, err := newestSnapshot(ctx, db, src.ID)
		if err != nil || !ok {
			if err != nil {
				errs = append(errs, err)
			}
			continue
		}
		last, hasLast, err := lastRow(ctx, db, src.ID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		branch := src.Base
		if hasLast && last.commit == snap.commit && last.branch == branch {
			continue
		}
		if done, err := seen(ctx, db, snap.id); err != nil || done {
			if err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if !loaded {
			if all, err = features(ctx); err != nil {
				return added, fmt.Errorf("features: %w", err)
			}
			loaded = true
		}
		if err := record(ctx, db, workspaceID, src, branch, snap, last, hasLast && last.branch == branch, all); err != nil {
			log.Printf("changes: %s: %v", src.Name, err)
			errs = append(errs, fmt.Errorf("%s: %w", src.Name, err))
			continue
		}
		added++
	}
	return added, errors.Join(errs...)
}

type snapshot struct{ id, commit, committedAt string }

func newestSnapshot(ctx context.Context, db *sql.DB, sourceID string) (snapshot, bool, error) {
	var s snapshot
	var at sql.NullString
	err := db.QueryRowContext(ctx, `SELECT id, commit_sha, committed_at FROM snapshots WHERE source_id = ? AND status = 'done'
		ORDER BY taken_at DESC, id DESC LIMIT 1`, sourceID).Scan(&s.id, &s.commit, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	if err != nil {
		return s, false, fmt.Errorf("newest snapshot: %w", err)
	}
	s.committedAt = at.String
	return s, true, nil
}

type previous struct {
	commit, branch string
	features       []Feature
}

func lastRow(ctx context.Context, db *sql.DB, sourceID string) (previous, bool, error) {
	var p previous
	var raw string
	err := db.QueryRowContext(ctx, `SELECT commit_sha, branch, features_json FROM base_changes WHERE source_id = ?
		ORDER BY recorded_at DESC, rowid DESC LIMIT 1`, sourceID).Scan(&p.commit, &p.branch, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	if err != nil {
		return p, false, fmt.Errorf("last change: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &p.features); err != nil {
		return p, false, fmt.Errorf("last change features: %w", err)
	}
	return p, true, nil
}

func seen(ctx context.Context, db *sql.DB, snapshotID string) (bool, error) {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM base_changes WHERE snapshot_id = ?`, snapshotID).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// record writes one row. compare: the last row is on the same branch — the
// commits, the feature diff and the impact are against it; else a start.
func record(ctx context.Context, db *sql.DB, workspaceID string, src git.Source, branch string, snap snapshot, last previous, compare bool, all []flow.Feature) error {
	now := Of(all, src.Name)
	c := Change{Summary: Summary{ID: id.New(), SourceID: src.ID, Repo: src.Name, Branch: branch, Kind: "start",
		Commit: snap.commit, CommittedAt: snap.committedAt, RecordedAt: id.Now()}, Commits: []git.Commit{}}
	var problems []string
	if compare {
		c.Kind, c.PrevCommit = "change", last.commit
		commits, total, err := git.Commits(ctx, src.Path, last.commit, snap.commit, CommitsKept)
		if err != nil {
			problems = append(problems, "커밋 목록: "+err.Error())
		}
		c.Commits, c.CommitCount = commits, total
		run, err := impactOf(ctx, db, workspaceID, src, last.commit, snap.commit)
		if run.ID != "" {
			c.ImpactRunID = run.ID
		}
		if err != nil {
			problems = append(problems, "변경 영향: "+err.Error())
		}
		// a change of comments only neither changes a feature nor affects one
		prev, err := snapshotAt(ctx, db, src.ID, last.commit)
		if err != nil {
			problems = append(problems, "이전 스냅샷: "+err.Error())
		}
		t := newTexts(db)
		touched := touchedFiles(src.Name, run.Graph)
		c.Features = pairRenames(Compare(last.features, now, touched), last.features, now, touched)
		if c.Features, err = t.dropQuiet(ctx, c.Features, src.Name, prev, snap.id); err != nil {
			problems = append(problems, "주석 변경: "+err.Error())
		}
		quiet, err := t.quietSeeds(ctx, prev, run.Graph)
		if err != nil {
			problems = append(problems, "주석 변경: "+err.Error())
		}
		c.Affected = affected(all, withoutQuiet(run.Graph, quiet))
		breaks, err := breaksBetween(ctx, db, structures{}, src.Name, src.ID, last.commit, snap.id)
		if err != nil {
			problems = append(problems, "구조 비교: "+err.Error())
		}
		c.Features.Breaking, c.Features.BreaksMore = keepBreaks(breaks)
		c.Features.V = diffVersion
		if fix, checked, err := verdicts(ctx, db, src.ID, src.Name, prev, snap.id, c.Features.Breaking); err != nil {
			problems = append(problems, "깨지는 변경 판정: "+err.Error())
		} else {
			c.Features.BreaksFix, c.Features.BreaksChecked, c.Features.VerdictsRead = fix, checked, true
		}
		if rel, more, ok := releasesOf(ctx, src.Path, last.commit, snap.commit); ok {
			c.Features.Releases, c.Features.MoreReleases, c.Features.ReleasesRead = rel, more, true
		}
	}
	if c.Commits == nil {
		c.Commits = []git.Commit{}
	}
	c.Features = c.Features.nonNil()
	commits, _ := json.Marshal(c.Commits)
	feats, _ := json.Marshal(now)
	diff, _ := json.Marshal(c.Features)
	_, err := db.ExecContext(ctx, `INSERT INTO base_changes (id, source_id, repo, branch, kind, prev_commit, commit_sha, committed_at,
		snapshot_id, recorded_at, commit_count, commits_json, features_json, diff_json, affected, impact_run_id, error)
		VALUES (?, ?, ?, ?, ?, NULLIF(?, ''), ?, NULLIF(?, ''), ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''))`,
		c.ID, c.SourceID, c.Repo, c.Branch, c.Kind, c.PrevCommit, c.Commit, c.CommittedAt, snap.id, c.RecordedAt,
		c.CommitCount, string(commits), string(feats), string(diff), c.Affected, c.ImpactRunID, strings.Join(problems, "; "))
	if err != nil {
		return fmt.Errorf("insert change: %w", err)
	}
	return nil
}

// impactOf runs the change impact of base..head on the source (no model).
// The run is kept even when the analysis failed: its row says why.
func impactOf(ctx context.Context, db *sql.DB, workspaceID string, src git.Source, base, head string) (impact.Run, error) {
	run, err := impact.Create(ctx, db, workspaceID, impact.Input{Kind: impact.KindDiff, Source: src.ID, Base: base, Head: head, NoLLM: true})
	if err != nil {
		return impact.Run{}, err
	}
	done, err := impact.Execute(ctx, db, nil, run.ID)
	if err != nil {
		return run, err
	}
	if done.Error != "" {
		return done, errors.New(done.Error)
	}
	return done, nil
}

// Of is the features with files in the repository (file keys "<repo>:<path>"),
// each with those files only, by id.
func Of(all []flow.Feature, repo string) []Feature {
	prefix := repo + ":"
	out := []Feature{}
	for _, f := range all {
		var files []string
		for _, k := range f.Files {
			if strings.HasPrefix(k, prefix) {
				files = append(files, k)
			}
		}
		if len(files) > 0 {
			out = append(out, Feature{ID: f.ID, Name: f.Name, Files: files})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// touchedFiles are the changed paths of the run as file keys of the repository.
func touchedFiles(repo string, g *impact.Graph) map[string]bool {
	out := map[string]bool{}
	if g == nil || g.Diff == nil {
		return out
	}
	for _, f := range g.Diff.Files {
		out[repo+":"+f.Path] = true
	}
	return out
}

// Compare: features only now are added, only before removed, and the ones
// of both whose files (before or now) the commits touched are changed.
func Compare(before, now []Feature, touched map[string]bool) Diff {
	d := Diff{}.nonNil()
	was := map[string]Feature{}
	for _, f := range before {
		was[f.ID] = f
	}
	is := map[string]bool{}
	for _, f := range now {
		is[f.ID] = true
		old, ok := was[f.ID]
		if !ok {
			d.Added = append(d.Added, Feature{ID: f.ID, Name: f.Name})
			continue
		}
		var hit []string
		seenFile := map[string]bool{}
		for _, k := range append(append([]string{}, f.Files...), old.Files...) {
			if touched[k] && !seenFile[k] {
				seenFile[k] = true
				hit = append(hit, k)
			}
		}
		if len(hit) > 0 {
			sort.Strings(hit)
			d.Changed = append(d.Changed, Feature{ID: f.ID, Name: f.Name, Files: hit})
		}
	}
	for _, f := range before {
		if !is[f.ID] {
			d.Removed = append(d.Removed, Feature{ID: f.ID, Name: f.Name})
		}
	}
	return d
}

// affected counts the features the change reaches as the screen groups them
// (web impact/featureGroups.ts featureOfNode): every changed and reached
// place goes to one feature — its file's named screen, else the feature of
// the API it calls, else the feature of its symbol or file — so a file many
// features share counts once.
func affected(all []flow.Feature, g *impact.Graph) int {
	if g == nil {
		return 0
	}
	hit := map[string]bool{}
	for _, list := range [][]impact.Node{g.Seeds, g.Nodes} {
		for _, n := range list {
			if id := featureOfNode(all, n); id != "" {
				hit[id] = true
			}
		}
	}
	return len(hit)
}

func featureOfNode(all []flow.Feature, n impact.Node) string {
	file := n.Source + ":" + n.Path
	for _, f := range all {
		for _, j := range f.Journeys {
			if j.Named && j.File == file {
				return f.ID
			}
		}
	}
	if api := calledAPI(n); api != "" {
		for _, f := range all {
			for _, r := range f.Routes {
				if r.Label == api {
					return f.ID
				}
			}
		}
	}
	target := file
	if n.Symbol != "" {
		target = n.Source + ":" + n.Symbol
	}
	return featureOfTarget(all, target)
}

// calledAPI is "<METHOD> <path>" of a place reached over http, else "".
func calledAPI(n impact.Node) string {
	if n.Via == nil || n.Via.Kind != "http" || n.Via.Detail == "" {
		return ""
	}
	method, _, _ := strings.Cut(n.Via.Detail, " ")
	parts := strings.Split(n.Via.Detail, "→")
	path := strings.TrimSpace(parts[len(parts)-1])
	if method == "" || !strings.HasPrefix(path, "/") {
		return ""
	}
	return method + " " + path
}

// featureOfTarget: the feature whose main route is the target or in its file,
// else the first with a route, a file or a screen there (web features/api.ts).
func featureOfTarget(all []flow.Feature, target string) string {
	file := targetFile(target)
	for _, f := range all {
		for _, r := range f.Routes {
			if r.Key == f.Main && (r.Key == target || targetFile(r.Target) == file) {
				return f.ID
			}
		}
	}
	for _, f := range all {
		for _, r := range f.Routes {
			if r.Key == target || targetFile(r.Target) == file {
				return f.ID
			}
		}
		if slices.Contains(f.Files, file) {
			return f.ID
		}
		for _, j := range f.Journeys {
			if j.File == file {
				return f.ID
			}
		}
	}
	return ""
}

func targetFile(target string) string {
	file, _, _ := strings.Cut(target, "#")
	return file
}
