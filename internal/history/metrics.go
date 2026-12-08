package history

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/filerole"
)

// Metric thresholds (DESIGN §5.4 defaults; the design calls them settings,
// so they are variables — the values used are recorded in params_json).
var (
	IslandShare        = 0.95 // knowledge island: one identity owns ≥ 95% (CodeScene) …
	IslandMinChanges   = 10   // … of a path changed ≥ 10 times in the last 365 days
	CouplingSupport    = 5    // a file pair changed together ≥ 5 times [추정 기본값] …
	CouplingConfidence = 0.5  // … and support / min(changes) ≥ 0.5
)

const (
	BulkCommitFiles = 50 // commits touching more files are left out of couplings
	TopOwners       = 5  // ownership rows kept per path and window
	DirDepth        = 2  // directories up to two levels get metrics
)

// Window is a metrics period; Days 0 means everything collected.
type Window struct {
	Name string
	Days int
}

// Windows are the metrics periods.
var Windows = []Window{{"90d", 90}, {"365d", 365}, {"all", 0}}

// IslandWindow is the window knowledge islands are judged on.
const IslandWindow = "365d"

// ShallowMetric marks a source whose history is a shallow clone; its value is
// the number of commits with real changes that the metrics are based on.
const ShallowMetric = "history_shallow"

var hotfixRe = regexp.MustCompile(`(?i)hotfix|\bfix\b|revert|장애|긴급|핫픽스`) // DESIGN §5.4

var codeLangs = map[string]bool{"typescript": true, "tsx": true, "javascript": true, "jsx": true, "vue": true, "go": true,
	"python": true, "java": true, "kotlin": true, "swift": true, "ruby": true, "php": true, "rust": true, "csharp": true, "c": true, "cpp": true}

type fileTouch struct {
	path  string
	added int64
}

type histCommit struct {
	at       time.Time
	identity string
	hotfix   bool
	files    []fileTouch
}

// stat is one path's numbers in one window.
type stat struct {
	kind    string // file | dir
	churn   int    // commits that changed the path
	hotfix  int    // of which with a hotfix/revert message
	added   map[string]int64
	commits map[string]int
}

type owner struct {
	identity string
	share    float64
	commits  int
	added    int64
}

type metricRow struct {
	kind, subject, name, window string
	value                       float64
	params                      map[string]any
}

// subjectID is the metrics subject of a path of a source.
func subjectID(sourceID, p string) string { return sourceID + ":" + p }

// dirsOf returns the directories of p up to DirDepth levels ("a/b/c.ts" → a, a/b).
func dirsOf(p string) []string {
	parts := strings.Split(p, "/")
	var out []string
	for i := 1; i < len(parts) && i <= DirDepth; i++ {
		out = append(out, strings.Join(parts[:i], "/"))
	}
	return out
}

// loadCommits reads the non-merge commits of the source with their files.
func loadCommits(ctx context.Context, db *sql.DB, sourceID string) ([]histCommit, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT c.sha, c.authored_at, COALESCE(c.author_identity, ''), c.message, f.path, COALESCE(f.added, 0)
		FROM commits c JOIN commit_files f ON f.source_id = c.source_id AND f.sha = c.sha
		WHERE c.source_id = ? AND c.is_merge = 0 ORDER BY c.sha`, sourceID)
	if err != nil {
		return nil, fmt.Errorf("load commits: %w", err)
	}
	defer rows.Close()
	var out []histCommit
	last := ""
	for rows.Next() {
		var sha, at, identity, msg string
		var ft fileTouch
		if err := rows.Scan(&sha, &at, &identity, &msg, &ft.path, &ft.added); err != nil {
			return nil, err
		}
		if sha != last {
			t, err := time.Parse(time.RFC3339, at)
			if err != nil {
				return nil, fmt.Errorf("commit %s date: %w", sha, err)
			}
			out = append(out, histCommit{at: t, identity: identity, hotfix: hotfixRe.MatchString(msg)})
			last = sha
		}
		out[len(out)-1].files = append(out[len(out)-1].files, ft)
	}
	return out, rows.Err()
}

// cutoff is the start of a window ending at now (zero time for "all").
func cutoff(w Window, now time.Time) time.Time {
	if w.Days == 0 {
		return time.Time{}
	}
	return now.AddDate(0, 0, -w.Days)
}

// aggregate counts per file and directory over the commits since from.
func aggregate(cs []histCommit, from time.Time) map[string]*stat {
	out := map[string]*stat{}
	for _, c := range cs {
		if c.at.Before(from) {
			continue
		}
		touched := map[string]int64{}
		kinds := map[string]string{}
		for _, f := range c.files {
			touched[f.path] += f.added
			kinds[f.path] = "file"
			for _, d := range dirsOf(f.path) {
				touched[d] += f.added
				kinds[d] = "dir"
			}
		}
		for p, added := range touched {
			st := out[p]
			if st == nil {
				st = &stat{kind: kinds[p], added: map[string]int64{}, commits: map[string]int{}}
				out[p] = st
			}
			st.churn++
			if c.hotfix {
				st.hotfix++
			}
			st.added[c.identity] += added
			st.commits[c.identity]++
		}
	}
	return out
}

// owners ranks identities by share of added lines (by commits when no line
// was added, e.g. binary files). basis says which.
func (st *stat) owners() (out []owner, basis string) {
	var total int64
	for _, a := range st.added {
		total += a
	}
	basis = "added_lines"
	if total == 0 {
		basis = "commits"
	}
	for idn, n := range st.commits {
		o := owner{identity: idn, commits: n, added: st.added[idn]}
		if total > 0 {
			o.share = float64(o.added) / float64(total)
		} else {
			o.share = float64(n) / float64(st.churn)
		}
		out = append(out, o)
	}
	slices.SortFunc(out, func(a, b owner) int {
		return cmp.Or(cmp.Compare(b.share, a.share), cmp.Compare(b.commits, a.commits), cmp.Compare(a.identity, b.identity))
	})
	return out, basis
}

// snapshotFiles is the latest done snapshot of the source: its id and the
// files with their line counts (-1 when not stored) and languages.
type snapshotFiles struct {
	id    string
	lines map[string]int
	lang  map[string]string
}

func loadSnapshot(ctx context.Context, db *sql.DB, sourceID string) (snapshotFiles, error) {
	snap := snapshotFiles{lines: map[string]int{}, lang: map[string]string{}}
	err := db.QueryRowContext(ctx, `SELECT id FROM snapshots WHERE source_id = ? AND status = 'done' ORDER BY taken_at DESC, id DESC LIMIT 1`,
		sourceID).Scan(&snap.id)
	if errors.Is(err, sql.ErrNoRows) {
		return snap, nil
	}
	if err != nil {
		return snap, fmt.Errorf("latest snapshot: %w", err)
	}
	rows, err := db.QueryContext(ctx, `SELECT path, COALESCE(lines, -1), COALESCE(lang, '') FROM files WHERE snapshot_id = ?`, snap.id)
	if err != nil {
		return snap, fmt.Errorf("snapshot files: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var p, lang string
		var n int
		if err := rows.Scan(&p, &n, &lang); err != nil {
			return snap, err
		}
		snap.lines[p], snap.lang[p] = n, lang
	}
	return snap, rows.Err()
}

// compute recomputes the metrics and couplings of the source as of now.
func compute(ctx context.Context, db *sql.DB, src git.Source, now time.Time, res *Result) error {
	cs, err := loadCommits(ctx, db, src.ID)
	if err != nil {
		return err
	}
	snap, err := loadSnapshot(ctx, db, src.ID)
	if err != nil {
		return err
	}
	res.SnapshotID = snap.id
	var rows []metricRow
	var pairs []couplingRow
	var all map[string]*stat
	for _, w := range Windows {
		from := cutoff(w, now)
		stats := aggregate(cs, from)
		rows = append(rows, windowRows(src.ID, w, from, stats, snap, res)...)
		pairs = append(pairs, couplings(cs, from, w.Name, stats)...)
		if w.Days == 0 {
			all = stats
		}
	}
	if res.Shallow {
		// Read by the map and the CLI to say why risk and people are missing or partial.
		rows = append(rows, metricRow{"source", subjectID(src.ID, ""), ShallowMetric, "all", float64(len(cs)), map[string]any{
			"boundary": res.ShallowBoundary, "rule": "shallow clone: boundary commits are not counted as changes"}})
	}
	untested := untestedRows(src.ID, all, snap)
	rows = append(rows, untested...)
	res.Untested = len(untested)
	res.Couplings = len(pairs)
	res.Metrics = len(rows)
	return writeMetrics(ctx, db, src, rows, pairs, snap.id, now)
}

// windowRows makes churn, ownership, hotfix, knowledge_island and hotspot rows of one window.
func windowRows(sourceID string, w Window, from time.Time, stats map[string]*stat, snap snapshotFiles, res *Result) []metricRow {
	var out []metricRow
	period := map[string]any{"from": fmtTime(from), "since": res.Since}
	for p, st := range stats {
		subj := subjectID(sourceID, p)
		out = append(out, metricRow{st.kind, subj, "churn", w.Name, float64(st.churn), period})
		owners, basis := st.owners()
		for i, o := range owners[:min(TopOwners, len(owners))] {
			out = append(out, metricRow{st.kind, subj, "ownership", w.Name, o.share, map[string]any{
				"identity": o.identity, "rank": i + 1, "commits": o.commits, "added": o.added, "basis": basis}})
		}
		if st.hotfix > 0 {
			out = append(out, metricRow{st.kind, subj, "hotfix", w.Name, float64(st.hotfix), map[string]any{"pattern": hotfixRe.String()}})
		}
		if w.Name == IslandWindow && st.churn >= IslandMinChanges && owners[0].share >= IslandShare {
			res.KnowledgeIslands++
			out = append(out, metricRow{st.kind, subj, "knowledge_island", w.Name, owners[0].share, map[string]any{
				"identity": owners[0].identity, "churn": st.churn, "minShare": IslandShare, "minChanges": IslandMinChanges, "basis": basis}})
		}
		if n, ok := snap.lines[p]; ok && st.kind == "file" && n > 0 {
			if w.Name == IslandWindow {
				res.Hotspots++
			}
			out = append(out, metricRow{"file", subj, "hotspot", w.Name, float64(st.churn * n), map[string]any{
				"formula": "churn*size", "size": "files.lines", "churn": st.churn, "lines": n, "snapshotId": snap.id}})
		}
	}
	return out
}

// untestedRows marks changed code files of the snapshot whose directory has no test file.
func untestedRows(sourceID string, all map[string]*stat, snap snapshotFiles) []metricRow {
	tested := map[string]bool{}
	for p := range snap.lines {
		if filerole.IsTestCode(p) {
			tested[path.Dir(p)] = true
		}
	}
	var out []metricRow
	for p := range snap.lines {
		st := all[p]
		if st == nil || !codeLangs[snap.lang[p]] || filerole.IsTest(p) || tested[path.Dir(p)] {
			continue
		}
		out = append(out, metricRow{"file", subjectID(sourceID, p), "untested", "all", 1, map[string]any{
			"rule": "no test file (filerole.IsTestCode) in the same directory", "snapshotId": snap.id}})
	}
	return out
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
