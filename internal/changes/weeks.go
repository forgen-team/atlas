package changes

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"time"

	"github.com/forgen-team/atlas/internal/review"
)

// HighlightsKept bounds each name list of a week.
const HighlightsKept = 5

// Week is the rows of one week (Monday to Sunday, by commit time): how many
// features were added, removed, changed and renamed and how many breaking
// changes there were — each feature once however many rows touched it —
// the main ones by name, and the rows themselves.
type Week struct {
	Start    string `json:"start"` // YYYY-MM-DD, Monday
	End      string `json:"end"`   // YYYY-MM-DD, Sunday
	Changes  int    `json:"changes"`
	Commits  int    `json:"commits"`
	Added    int    `json:"added"`
	Removed  int    `json:"removed"`
	Changed  int    `json:"changed"`
	Renamed  int    `json:"renamed"`
	Breaking int    `json:"breaking"`
	// Missed and Unchecked: the week's breaking changes, over every
	// repository, that something still uses now and whose users were not
	// looked for (as Note judges them).
	Missed    int `json:"missed"`
	Unchecked int `json:"unchecked"`
	// Highlights: the names, changed ones by how many rows touched them.
	Highlights Highlights `json:"highlights"`
	Items      []Summary  `json:"items"`
}

// Highlights are a week's main feature names and breaking changes.
type Highlights struct {
	Added    []string  `json:"added"`
	Removed  []string  `json:"removed"`
	Changed  []string  `json:"changed"`
	Renamed  []Renamed `json:"renamed"`
	Breaking []Break   `json:"breaking"`
}

// Weeks are the listed rows of the repository ("" = all) by week, newest
// first (loc: the workspace's time zone), and the repositories of all rows.
func Weeks(ctx context.Context, db *sql.DB, loc *time.Location, repo string) ([]Week, []string, error) {
	list, err := listed(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	repos := []string{}
	var mine []Change
	for _, c := range list {
		if !slices.Contains(repos, c.Repo) {
			repos = append(repos, c.Repo)
		}
		if repo == "" || c.Repo == repo {
			mine = append(mine, c)
		}
	}
	sort.Strings(repos)
	// a week of first records only (no change yet) has nothing to tell
	weeks := slices.DeleteFunc(byWeek(mine, loc), func(w Week) bool {
		return !slices.ContainsFunc(w.Items, func(s Summary) bool { return s.Kind == "change" })
	})
	starts := make([]string, len(weeks))
	for i, w := range weeks {
		starts[i] = w.Start
	}
	counts, err := weekCounts(ctx, db, loc, starts)
	if err != nil {
		return nil, nil, err
	}
	for i := range weeks {
		weeks[i].Missed, weeks[i].Unchecked = counts[weeks[i].Start].missed, counts[weeks[i].Start].unchecked
	}
	return weeks, repos, nil
}

// when is the row's time as shown: the commit's, else when it was recorded.
func when(c Summary) time.Time {
	for _, s := range []string{c.CommittedAt, c.RecordedAt} {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func byWeek(list []Change, loc *time.Location) []Week {
	type acc struct {
		w                                *Week
		added, removed, changed, renamed map[string]bool
		breaks                           map[string]bool
		changedRows                      map[string]int
		changedName                      map[string]string
		changedOrder                     []string
	}
	weeks := map[string]*acc{}
	var order []string
	sort.SliceStable(list, func(i, j int) bool { return when(list[i].Summary).After(when(list[j].Summary)) })
	for _, c := range list {
		start := review.WeekStart(when(c.Summary), loc)
		k := start.Format("2006-01-02")
		a := weeks[k]
		if a == nil {
			a = &acc{w: &Week{Start: k, End: start.AddDate(0, 0, 6).Format("2006-01-02"), Items: []Summary{},
				Highlights: Highlights{Added: []string{}, Removed: []string{}, Changed: []string{}, Renamed: []Renamed{}, Breaking: []Break{}}},
				added: map[string]bool{}, removed: map[string]bool{}, changed: map[string]bool{}, renamed: map[string]bool{},
				breaks: map[string]bool{}, changedRows: map[string]int{}, changedName: map[string]string{}}
			weeks[k] = a
			order = append(order, k)
		}
		w := a.w
		w.Changes++
		w.Commits += c.CommitCount
		w.Items = append(w.Items, c.Summary)
		d := c.Features
		for _, f := range d.Added {
			if !a.added[f.ID] {
				a.added[f.ID] = true
				w.Highlights.Added = addName(w.Highlights.Added, f.Name)
			}
		}
		for _, f := range d.Removed {
			if !a.removed[f.ID] {
				a.removed[f.ID] = true
				w.Highlights.Removed = addName(w.Highlights.Removed, f.Name)
			}
		}
		for _, r := range d.Renamed {
			if !a.renamed[r.ID] {
				a.renamed[r.ID] = true
				if len(w.Highlights.Renamed) < HighlightsKept {
					w.Highlights.Renamed = append(w.Highlights.Renamed, r)
				}
			}
		}
		for _, f := range d.Changed {
			if !a.changed[f.ID] {
				a.changed[f.ID] = true
				a.changedName[f.ID] = f.Name
				a.changedOrder = append(a.changedOrder, f.ID)
			}
			a.changedRows[f.ID]++
		}
		for _, b := range d.Breaking {
			k := b.Kind + "\x00" + b.Name + "\x00" + b.File
			if !a.breaks[k] {
				a.breaks[k] = true
				if len(w.Highlights.Breaking) < HighlightsKept {
					w.Highlights.Breaking = append(w.Highlights.Breaking, b)
				}
			}
		}
		w.Breaking += d.BreaksMore // left out of the row: counted, not named
	}
	out := make([]Week, 0, len(order))
	for _, k := range order {
		a := weeks[k]
		w := a.w
		w.Added, w.Removed, w.Changed, w.Renamed = len(a.added), len(a.removed), len(a.changed), len(a.renamed)
		w.Breaking += len(a.breaks)
		ids := a.changedOrder
		sort.SliceStable(ids, func(i, j int) bool { return a.changedRows[ids[i]] > a.changedRows[ids[j]] })
		for _, id := range ids {
			if len(w.Highlights.Changed) >= HighlightsKept {
				break
			}
			w.Highlights.Changed = addName(w.Highlights.Changed, a.changedName[id])
		}
		out = append(out, *w)
	}
	return out
}

// addName adds a name not yet in the list while it is short of HighlightsKept
// (features of two repositories can share a name).
func addName(list []string, name string) []string {
	if len(list) >= HighlightsKept || slices.Contains(list, name) {
		return list
	}
	return append(list, name)
}
