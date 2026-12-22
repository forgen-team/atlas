package changes

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/review"
)

// WeekNote is one week of the change log read as release notes, over every
// repository at once (2026-12-22 owner: "오픈소스에서 신규 버전 릴리즈 배포했을 떄
// 릴리즈 노트 쓰듯이 … 1주일 씩 묶어서"): what to look at first (the breaking
// changes something still uses, then those whose users could not be
// checked), the features added, changed and removed, and the breaking
// changes every user was fixed with. Breaking changes are judged against
// the code as it is now (newUsageOf latest).
type WeekNote struct {
	Start string `json:"start"` // YYYY-MM-DD, Monday
	End   string `json:"end"`   // YYYY-MM-DD, Sunday
	// JudgedAt is when the newest snapshot the judgment read was taken (RFC3339).
	JudgedAt  string        `json:"judgedAt"`
	Commits   int           `json:"commits"`
	Repos     []NoteRepo    `json:"repos"`     // most commits first
	Missed    []NoteBreak   `json:"missed"`    // still used somewhere now
	Unchecked []NoteBreak   `json:"unchecked"` // users not looked for
	Added     []NoteFeature `json:"added"`
	Changed   []NoteFeature `json:"changed"` // most repositories, then most symbols, first
	Removed   []NoteFeature `json:"removed"`
	Renamed   []NoteRenamed `json:"renamed"`
	Settled   []NoteBreak   `json:"settled"` // every user changed with it
	Story     *Story        `json:"story,omitempty"`
	// Ongoing: the week is not over yet — its story is written once it is
	Ongoing bool `json:"ongoing,omitempty"`
}

// NoteRepo is a repository that moved in the week.
type NoteRepo struct {
	Repo         string        `json:"repo"`
	Branch       string        `json:"branch"`
	Commits      int           `json:"commits"`
	From         string        `json:"from"` // commit before the week's first row
	To           string        `json:"to"`   // commit of its newest row
	Releases     []git.Release `json:"releases"`
	MoreReleases int           `json:"moreReleases"`
}

// NoteBreak is a breaking change of the week with the row it came from.
type NoteBreak struct {
	Break
	Key         string `json:"key"` // "break:<repo>:<kind>:<name>"
	Repo        string `json:"repo"`
	ChangeID    string `json:"changeId"`
	Commit      string `json:"commit"`
	CommittedAt string `json:"committedAt"`
}

// NoteFeature is a feature of the week, with what changed in it per repository.
type NoteFeature struct {
	Key   string            `json:"key"` // "feature:<id>"
	ID    string            `json:"id"`
	Name  string            `json:"name"`
	Repos []NoteFeaturePart `json:"repos"`
}

// NoteFeaturePart is a feature in one repository, as its newest row of the week saw it.
type NoteFeaturePart struct {
	Repo        string   `json:"repo"`
	ChangeID    string   `json:"changeId"`
	Commit      string   `json:"commit"`
	Files       []string `json:"files"`
	Symbols     []Symbol `json:"symbols,omitempty"`
	MoreSymbols int      `json:"moreSymbols,omitempty"`
	Reaches     []Reach  `json:"reaches,omitempty"`
	MoreReaches int      `json:"moreReaches,omitempty"`
	Parts       []Part   `json:"parts,omitempty"`
	MoreParts   int      `json:"moreParts,omitempty"`
	Users       []User   `json:"users,omitempty"`
	MoreUsers   int      `json:"moreUsers,omitempty"`
}

// NoteRenamed is a feature renamed in a repository.
type NoteRenamed struct {
	Repo     string `json:"repo"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	PrevID   string `json:"prevId"`
	PrevName string `json:"prevName"`
}

// Story is the model's account of the week (narrate_outputs L13); every
// sentence carries the code it rests on.
type Story struct {
	BuiltAt string               `json:"builtAt"`
	Model   string               `json:"model"`
	Stale   bool                 `json:"stale"`
	Summary []StoryLine          `json:"summary"`
	Items   map[string]StoryItem `json:"items"` // by NoteBreak.Key / NoteFeature.Key
	// Waiting: keys of the items not narrated yet, left for the next
	// collection (stories before week-6 kept a count under "pending")
	Waiting []string `json:"waiting,omitempty"`
}

// StoryLine is a sentence and its evidence.
type StoryLine struct {
	Text string     `json:"text"`
	Refs []StoryRef `json:"refs"`
}

// StoryItem tells one item: what it is now, what it was, what to do.
type StoryItem struct {
	Title string     `json:"title,omitempty"` // what changed for its users and why, in one sentence
	Now   string     `json:"now,omitempty"`
	Then  string     `json:"then,omitempty"`
	Todo  string     `json:"todo,omitempty"`
	Refs  []StoryRef `json:"refs"`
	// Same is the key of an earlier item whose before / after / todo say
	// what this one would (one change seen from two items): only the title
	// is kept here.
	Same     string `json:"same,omitempty"`
	SameName string `json:"sameName,omitempty"` // that item's name on the page
}

// StoryRef is lines of a file ("<repo>:<path>").
type StoryRef struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	EndLine int    `json:"endLine,omitempty"`
	// Quote is the code the sentence was written from (numbered lines) and
	// Role what that code is (the code now, before the change, a place that
	// used it) — the evidence drawer shows them.
	Quote string `json:"quote,omitempty"`
	Role  string `json:"role,omitempty"`
}

// ErrBadWeek: the week is not a YYYY-MM-DD date.
var ErrBadWeek = errors.New("week is not YYYY-MM-DD")

// Note is the week starting on start (YYYY-MM-DD, any day goes to its
// Monday; loc: the workspace's time zone) — ErrNotFound when no row is in it.
func Note(ctx context.Context, db *sql.DB, loc *time.Location, start string) (WeekNote, error) {
	day, err := time.ParseInLocation("2006-01-02", start, loc)
	if err != nil {
		return WeekNote{}, fmt.Errorf("%w: %q", ErrBadWeek, start)
	}
	monday := review.WeekStart(day, loc)
	all, err := stamps(ctx, db)
	if err != nil {
		return WeekNote{}, err
	}
	mine := byWeekStart(all, loc)[monday.Format("2006-01-02")]
	if len(mine) == 0 {
		return WeekNote{}, ErrNotFound
	}
	key, judgedAt, err := noteKey(ctx, db, monday.Format("2006-01-02"), mine)
	if err != nil {
		return WeekNote{}, err
	}
	notes.Lock()
	n, ok := notes.m[key]
	notes.Unlock()
	if ok {
		return n, nil
	}
	rows, err := weekRows(ctx, db, mine)
	if err != nil {
		return WeekNote{}, err
	}
	if !slices.ContainsFunc(rows, func(c Change) bool { return c.Kind == "change" }) {
		return WeekNote{}, ErrNotFound // first records only: nothing changed yet
	}
	if err := withReleases(ctx, db, rows); err != nil {
		return WeekNote{}, err
	}
	for i := range rows {
		if err := detailOf(ctx, db, &rows[i], true); err != nil {
			return WeekNote{}, fmt.Errorf("change %s: %w", rows[i].ID, err)
		}
	}
	n = build(rows)
	n.Start, n.End, n.JudgedAt = monday.Format("2006-01-02"), monday.AddDate(0, 0, 6).Format("2006-01-02"), judgedAt
	notes.Lock()
	if len(notes.m) >= notesKept {
		notes.m = map[string]WeekNote{}
	}
	notes.m[key] = n
	notes.counts[key] = weekCount{missed: len(n.Missed), unchecked: len(n.Unchecked)}
	notes.Unlock()
	return n, nil
}

// notesKept bounds the weeks kept in memory (all are dropped when full).
const notesKept = 64

type weekCount struct{ missed, unchecked int }

// notes keeps worked-out weeks: the key changes with any row of the week or
// any repository's newest snapshot.
var notes = struct {
	sync.Mutex
	m      map[string]WeekNote
	counts map[string]weekCount
}{m: map[string]WeekNote{}, counts: map[string]weekCount{}}

// stamp is a row as the week needs it to find its rows: its time and how
// much its diff holds (stored releases and verdicts change it).
type stamp struct {
	id   string
	at   time.Time
	size int
}

func stamps(ctx context.Context, db *sql.DB) ([]stamp, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, COALESCE(committed_at, ''), recorded_at, length(diff_json) FROM base_changes
		ORDER BY recorded_at DESC, rowid DESC`)
	if err != nil {
		return nil, fmt.Errorf("change times: %w", err)
	}
	defer rows.Close()
	var out []stamp
	for rows.Next() {
		var s stamp
		var committed, recorded string
		if err := rows.Scan(&s.id, &committed, &recorded, &s.size); err != nil {
			return nil, err
		}
		s.at = when(Summary{CommittedAt: committed, RecordedAt: recorded})
		out = append(out, s)
	}
	return out, rows.Err()
}

// byWeekStart groups the rows by their week's Monday, newest first in each.
func byWeekStart(list []stamp, loc *time.Location) map[string][]stamp {
	out := map[string][]stamp{}
	for _, s := range list {
		k := review.WeekStart(s.at, loc).Format("2006-01-02")
		out[k] = append(out[k], s)
	}
	for _, l := range out {
		sort.SliceStable(l, func(i, j int) bool { return l[i].at.After(l[j].at) })
	}
	return out
}

// noteKey is the cache key of a week (the workspace's file, the week, its
// rows, every repository's newest done snapshot) and when the newest of
// those snapshots was taken.
func noteKey(ctx context.Context, db *sql.DB, start string, rows []stamp) (string, string, error) {
	h := sha256.New()
	var seq int
	var name, file string
	if err := db.QueryRowContext(ctx, `PRAGMA database_list`).Scan(&seq, &name, &file); err != nil {
		return "", "", fmt.Errorf("database file: %w", err)
	}
	fmt.Fprintf(h, "%s\x00%s\x00", file, start)
	for _, r := range rows {
		fmt.Fprintf(h, "%s:%d\x00", r.id, r.size)
	}
	q, err := db.QueryContext(ctx, `SELECT source_id, id, MAX(taken_at) FROM snapshots WHERE status = 'done' GROUP BY source_id ORDER BY source_id`)
	if err != nil {
		return "", "", fmt.Errorf("newest snapshots: %w", err)
	}
	defer q.Close()
	newest := ""
	for q.Next() {
		var src, id, at string
		if err := q.Scan(&src, &id, &at); err != nil {
			return "", "", err
		}
		fmt.Fprintf(h, "%s=%s\x00", src, id)
		if at > newest {
			newest = at
		}
	}
	if err := q.Err(); err != nil {
		return "", "", err
	}
	if t, err := time.Parse(time.RFC3339Nano, newest); err == nil {
		newest = t.UTC().Format(time.RFC3339)
	}
	return hex.EncodeToString(h.Sum(nil)), newest, nil
}

// weekRows are the rows, completed, in the stamps' order (newest first).
func weekRows(ctx context.Context, db *sql.DB, list []stamp) ([]Change, error) {
	ids := make([]any, len(list))
	at := map[string]int{}
	for i, s := range list {
		ids[i], at[s.id] = s.id, i
	}
	rows, err := db.QueryContext(ctx, `SELECT `+columns+` FROM base_changes WHERE id IN (`+marks(len(ids))+`)`, ids...)
	if err != nil {
		return nil, fmt.Errorf("week rows: %w", err)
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
	sort.SliceStable(out, func(i, j int) bool { return at[out[i].ID] < at[out[j].ID] })
	seen := structures{} // a row's snapshot is the next older row's one before (as listed)
	for i := range out {
		if err := complete(ctx, db, &out[i], seen); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// noteBreaks are the judged breaking changes of the rows (newest first),
// each key once — its newest row's.
func noteBreaks(rows []Change) []NoteBreak {
	var out []NoteBreak
	seen := map[string]bool{}
	for _, c := range rows {
		if c.Kind != "change" {
			continue
		}
		for _, b := range c.Features.Breaking {
			k := "break:" + c.Repo + ":" + b.Kind + ":" + b.Name
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, NoteBreak{Break: b, Key: k, Repo: c.Repo, ChangeID: c.ID, Commit: c.Commit, CommittedAt: c.CommittedAt})
		}
	}
	return out
}

// sortBreaks: missed — something still uses it now; unchecked — its users
// were not looked for; settled — they were, and none still uses it.
func sortBreaks(list []NoteBreak) (missed, unchecked, settled []NoteBreak) {
	missed, unchecked, settled = []NoteBreak{}, []NoteBreak{}, []NoteBreak{}
	for _, b := range list {
		switch {
		case !b.Checked:
			unchecked = append(unchecked, b)
		case b.Still > 0:
			missed = append(missed, b)
		default:
			settled = append(settled, b)
		}
	}
	return missed, unchecked, settled
}

// build puts the week's detailed rows (newest first) together.
func build(rows []Change) WeekNote {
	n := WeekNote{Repos: []NoteRepo{}, Added: []NoteFeature{}, Changed: []NoteFeature{}, Removed: []NoteFeature{}, Renamed: []NoteRenamed{}}
	n.Missed, n.Unchecked, n.Settled = sortBreaks(noteBreaks(rows))
	repos := map[string]*NoteRepo{}
	var repoOrder []string
	added, changed, removed := features{}, features{}, features{}
	renamed := map[string]bool{}
	for _, c := range rows {
		n.Commits += c.CommitCount
		r := repos[c.Repo]
		if r == nil {
			r = &NoteRepo{Repo: c.Repo, Branch: c.Branch, To: c.Commit, Releases: []git.Release{}}
			repos[c.Repo] = r
			repoOrder = append(repoOrder, c.Repo)
		}
		r.Commits += c.CommitCount
		r.From = c.Commit
		if c.Kind == "change" && c.PrevCommit != "" {
			r.From = c.PrevCommit
		}
		for _, rel := range c.Releases {
			if !hasRelease(r.Releases, rel) {
				r.Releases = append(r.Releases, rel)
			}
		}
		r.MoreReleases += c.MoreReleases
		if c.Kind != "change" {
			continue
		}
		d := c.Features
		for _, f := range d.Added {
			added.add(c, f)
		}
		for _, f := range d.Changed {
			changed.add(c, f)
		}
		for _, f := range d.Removed {
			removed.add(c, f)
		}
		for _, x := range d.Renamed {
			if k := c.Repo + "\x00" + x.ID; !renamed[k] {
				renamed[k] = true
				n.Renamed = append(n.Renamed, NoteRenamed{Repo: c.Repo, ID: x.ID, Name: x.Name, PrevID: x.PrevID, PrevName: x.PrevName})
			}
		}
	}
	for _, k := range repoOrder {
		n.Repos = append(n.Repos, *repos[k])
	}
	sort.SliceStable(n.Repos, func(i, j int) bool { return n.Repos[i].Commits > n.Repos[j].Commits })
	n.Added, n.Removed, n.Changed = added.list(), removed.list(), changed.list()
	symbols := func(f NoteFeature) int {
		s := 0
		for _, p := range f.Repos {
			s += len(p.Symbols) + p.MoreSymbols
		}
		return s
	}
	sort.SliceStable(n.Changed, func(i, j int) bool {
		a, b := n.Changed[i], n.Changed[j]
		if len(a.Repos) != len(b.Repos) {
			return len(a.Repos) > len(b.Repos)
		}
		return symbols(a) > symbols(b)
	})
	return n
}

func hasRelease(list []git.Release, r git.Release) bool {
	for _, x := range list {
		if x == r {
			return true
		}
	}
	return false
}

// features gathers a section's features by id, one part per repository
// (the first row given — the newest — wins).
type features struct {
	by    map[string]*NoteFeature
	order []string
}

func (s *features) add(c Change, f Feature) {
	if s.by == nil {
		s.by = map[string]*NoteFeature{}
	}
	x := s.by[f.ID]
	if x == nil {
		x = &NoteFeature{Key: "feature:" + f.ID, ID: f.ID, Name: f.Name}
		s.by[f.ID] = x
		s.order = append(s.order, f.ID)
	}
	for _, p := range x.Repos {
		if p.Repo == c.Repo {
			return
		}
	}
	files := f.Files
	if files == nil {
		files = []string{}
	}
	x.Repos = append(x.Repos, NoteFeaturePart{Repo: c.Repo, ChangeID: c.ID, Commit: c.Commit, Files: files,
		Symbols: f.Symbols, MoreSymbols: f.MoreSymbols, Reaches: f.Reaches, MoreReaches: f.MoreReaches,
		Parts: f.Parts, MoreParts: f.MoreParts, Users: f.Users, MoreUsers: f.MoreUsers})
}

func (s *features) list() []NoteFeature {
	out := make([]NoteFeature, 0, len(s.order))
	for _, id := range s.order {
		x := *s.by[id]
		sort.SliceStable(x.Repos, func(i, j int) bool { return strings.Compare(x.Repos[i].Repo, x.Repos[j].Repo) < 0 })
		out = append(out, x)
	}
	return out
}

// weekCounts are the missed and unchecked breaking changes of each week of
// the list (by its Monday), judged as Note judges them; a week Note or an
// earlier list worked out is not judged again.
func weekCounts(ctx context.Context, db *sql.DB, loc *time.Location, starts []string) (map[string]weekCount, error) {
	out := map[string]weekCount{}
	if len(starts) == 0 {
		return out, nil
	}
	all, err := stamps(ctx, db)
	if err != nil {
		return nil, err
	}
	weeks := byWeekStart(all, loc)
	for _, start := range starts {
		mine := weeks[start]
		if len(mine) == 0 {
			continue
		}
		key, _, err := noteKey(ctx, db, start, mine)
		if err != nil {
			return nil, err
		}
		notes.Lock()
		n, ok := notes.counts[key]
		notes.Unlock()
		if !ok {
			rows, err := weekRows(ctx, db, mine)
			if err != nil {
				return nil, err
			}
			t := newTexts(db)
			for i := range rows {
				if rows[i].Kind != "change" {
					continue
				}
				if _, err := judge(ctx, db, t, &rows[i], true); err != nil {
					return nil, fmt.Errorf("change %s: %w", rows[i].ID, err)
				}
			}
			missed, unchecked, _ := sortBreaks(noteBreaks(rows))
			n = weekCount{missed: len(missed), unchecked: len(unchecked)}
			notes.Lock()
			if len(notes.counts) >= 4*notesKept {
				notes.counts = map[string]weekCount{}
			}
			notes.counts[key] = n
			notes.Unlock()
		}
		out[start] = n
	}
	return out, nil
}
