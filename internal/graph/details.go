package graph

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// History settings of the people and risk counts.
const (
	PeopleWindowDays = 365 // the history.IslandWindow period
	TopPeople        = 3
	// HotspotQuantile: a file is a hotspot when its 365d hotspot score is in
	// the workspace's top 10% [추정].
	HotspotQuantile = 0.9
)

// Person is one of a component's top authors (added lines in the window).
type Person struct {
	IdentityID  string  `json:"identityId"`
	DisplayName string  `json:"displayName"`
	Share       float64 `json:"share"`
	Changes     int     `json:"changes"` // file changes in the window
}

// Risk counts the component's files per risk signal (history metrics).
type Risk struct {
	Hotspots         int     `json:"hotspots"`
	Couplings        int     `json:"couplings"` // file pairs changed together (365d) with a file of the component
	KnowledgeIslands int     `json:"knowledgeIslands"`
	Hotfixes         int     `json:"hotfixes"`
	Untested         int     `json:"untested"`
	HotspotMin       float64 `json:"hotspotMin,omitempty"` // score threshold used
	// ShallowHistory: the component's repository is a shallow clone, so the
	// history signals (and people) only see HistoryCommits real changes —
	// none when 0. Callers say so instead of showing the counts as complete.
	ShallowHistory bool `json:"shallowHistory,omitempty"`
	HistoryCommits int  `json:"historyCommits,omitempty"`
}

// Total is the number of risk signals.
func (r Risk) Total() int {
	return r.Hotspots + r.Couplings + r.KnowledgeIslands + r.Hotfixes + r.Untested
}

// pathIndex maps (source id, path) of current code files to components.
type pathIndex map[[2]string]*Component

func newPathIndex(in *inputs, fileComp map[int64]*Component) pathIndex {
	out := pathIndex{}
	for fid, c := range fileComp {
		f := in.byID[fid]
		out[[2]string{f.sourceID, f.path}] = c
	}
	return out
}

// subject resolves a metrics subject "sourceID:path".
func (px pathIndex) subject(s string) *Component {
	for i := 0; i < len(s); i++ {
		if s[i] == ':' {
			return px[[2]string{s[:i], s[i+1:]}]
		}
	}
	return nil
}

// setEntrypoints adds the server routes and the exported symbols called or
// imported from other components (most callers first).
func setEntrypoints(ctx context.Context, db *sql.DB, in *inputs, fileComp map[int64]*Component) error {
	rows, err := db.QueryContext(ctx, `SELECT y.id, y.name, y.file_id, COALESCE(y.start_line, 0), e.from_file, COUNT(*)
		FROM edges e JOIN symbols y ON y.id = e.to_symbol JOIN files f ON f.id = e.from_file
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND y.exported = 1 GROUP BY y.id, e.from_file`)
	if err != nil {
		return fmt.Errorf("entry symbols: %w", err)
	}
	defer rows.Close()
	callers := map[int64]*Entrypoint{}
	owner := map[int64]*Component{}
	for rows.Next() {
		var sid, fid, from int64
		var ep Entrypoint
		var n int
		if err := rows.Scan(&sid, &ep.Name, &fid, &ep.Line, &from, &n); err != nil {
			return err
		}
		c, other := fileComp[fid], fileComp[from]
		if c == nil || other == nil || c == other {
			continue
		}
		if callers[sid] == nil {
			ep.Kind, ep.Path = "export", in.byID[fid].path
			callers[sid], owner[sid] = &ep, c
		}
		callers[sid].Callers += n
	}
	if err := rows.Err(); err != nil {
		return err
	}
	byComp := map[*Component][]Entrypoint{}
	for sid, ep := range callers {
		byComp[owner[sid]] = append(byComp[owner[sid]], *ep)
	}
	for c, list := range byComp {
		slices.SortFunc(list, func(a, b Entrypoint) int {
			return cmp.Or(cmp.Compare(b.Callers, a.Callers), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line))
		})
		c.Detail.Entrypoints = append(c.Detail.Entrypoints, list[:min(MaxEntrypoints, len(list))]...)
	}
	return nil
}

// routeEntrypoints puts routes first among the entrypoints: a server route
// belongs to the component registering it, a client route to the
// component of its screen (handler) when that is known.
func routeEntrypoints(comps []*Component, px pathIndex) {
	eps := map[*Component][]Entrypoint{}
	for _, c := range comps {
		for _, r := range c.Detail.Routes {
			owner := c
			if !serverFrameworks(r.Framework) {
				if file, _, ok := strings.Cut(r.Handler, "#"); ok && px[[2]string{c.SourceID, file}] != nil {
					owner = px[[2]string{c.SourceID, file}]
				}
			}
			eps[owner] = append(eps[owner], Entrypoint{Kind: "route", Name: strings.TrimSpace(r.Method + " " + r.Path), Path: r.File})
		}
	}
	for _, c := range comps {
		c.Detail.Entrypoints = append(eps[c], c.Detail.Entrypoints...)
	}
}

// setPeople aggregates the window's added lines per identity over the
// component's current files; share falls back to file changes when no
// lines were added.
func setPeople(ctx context.Context, db *sql.DB, px pathIndex, now time.Time) error {
	from := now.AddDate(0, 0, -PeopleWindowDays).UTC().Format(time.RFC3339)
	rows, err := db.QueryContext(ctx, `SELECT cf.source_id, cf.path, c.author_identity, i.display_name, SUM(COALESCE(cf.added, 0)), COUNT(*)
		FROM commit_files cf JOIN commits c ON c.source_id = cf.source_id AND c.sha = cf.sha JOIN identities i ON i.id = c.author_identity
		WHERE c.is_merge = 0 AND c.authored_at >= ? GROUP BY 1, 2, 3`, from)
	if err != nil {
		return fmt.Errorf("component owners: %w", err)
	}
	defer rows.Close()
	type acc struct {
		added, changes map[string]int
		names          map[string]string
	}
	byComp := map[*Component]*acc{}
	for rows.Next() {
		var src, p, ident, name string
		var added, changes int
		if err := rows.Scan(&src, &p, &ident, &name, &added, &changes); err != nil {
			return err
		}
		c := px[[2]string{src, p}]
		if c == nil {
			continue
		}
		a := byComp[c]
		if a == nil {
			a = &acc{added: map[string]int{}, changes: map[string]int{}, names: map[string]string{}}
			byComp[c] = a
		}
		a.added[ident] += added
		a.changes[ident] += changes
		a.names[ident] = name
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for c, a := range byComp {
		c.Detail.People = topPeople(a.added, a.changes, a.names)
	}
	return nil
}

func topPeople(added, changes map[string]int, names map[string]string) []Person {
	basis, total := added, 0
	for _, v := range added {
		total += v
	}
	if total == 0 {
		basis = changes
		for _, v := range changes {
			total += v
		}
	}
	if total == 0 {
		return []Person{}
	}
	out := make([]Person, 0, len(basis))
	for id, v := range basis {
		out = append(out, Person{IdentityID: id, DisplayName: names[id], Share: float64(v) / float64(total), Changes: changes[id]})
	}
	slices.SortFunc(out, func(a, b Person) int {
		return cmp.Or(cmp.Compare(b.Share, a.Share), cmp.Compare(b.Changes, a.Changes), cmp.Compare(a.IdentityID, b.IdentityID))
	})
	return out[:min(TopPeople, len(out))]
}

// setRisk counts the history risk signals of each component's files.
func setRisk(ctx context.Context, db *sql.DB, px pathIndex) error {
	rows, err := db.QueryContext(ctx, `SELECT subject_id, name, value FROM metrics WHERE subject_kind = 'file' AND
		((name IN ('hotspot', 'knowledge_island', 'hotfix') AND window = '365d') OR name = 'untested')`)
	if err != nil {
		return fmt.Errorf("risk metrics: %w", err)
	}
	defer rows.Close()
	type hot struct {
		c *Component
		v float64
	}
	var hots []hot
	var all []float64
	for rows.Next() {
		var subj, name string
		var v float64
		if err := rows.Scan(&subj, &name, &v); err != nil {
			return err
		}
		c := px.subject(subj)
		switch {
		case name == "hotspot" && v > 0:
			all = append(all, v)
			if c != nil {
				hots = append(hots, hot{c, v})
			}
		case c == nil:
		case name == "knowledge_island":
			c.Detail.Risk.KnowledgeIslands++
		case name == "hotfix":
			c.Detail.Risk.Hotfixes++
		case name == "untested":
			c.Detail.Risk.Untested++
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	if len(all) > 0 {
		sort.Float64s(all)
		cut := all[int(HotspotQuantile*float64(len(all)-1))]
		for _, h := range hots {
			if h.v >= cut {
				h.c.Detail.Risk.Hotspots++
				h.c.Detail.Risk.HotspotMin = cut
			}
		}
	}
	return setCouplings(ctx, db, px)
}

// setShallow marks the components of sources whose history is a shallow
// clone (metric history.ShallowMetric, written by the history job).
func setShallow(ctx context.Context, db *sql.DB, comps []*Component) error {
	rows, err := db.QueryContext(ctx, `SELECT subject_id, value FROM metrics WHERE name = 'history_shallow' AND subject_kind = 'source'`)
	if err != nil {
		return fmt.Errorf("shallow history: %w", err)
	}
	defer rows.Close()
	commits := map[string]int{}
	for rows.Next() {
		var subj string
		var v float64
		if err := rows.Scan(&subj, &v); err != nil {
			return err
		}
		commits[strings.TrimSuffix(subj, ":")] = int(v)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range comps {
		if n, ok := commits[c.SourceID]; ok {
			c.Detail.Risk.ShallowHistory, c.Detail.Risk.HistoryCommits = true, n
		}
	}
	return nil
}

func setCouplings(ctx context.Context, db *sql.DB, px pathIndex) error {
	rows, err := db.QueryContext(ctx, `SELECT a_path, b_path FROM couplings WHERE window = '365d'`)
	if err != nil {
		return fmt.Errorf("couplings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			return err
		}
		ca, cb := px.subject(a), px.subject(b)
		if ca != nil {
			ca.Detail.Risk.Couplings++
		}
		if cb != nil && cb != ca {
			cb.Detail.Risk.Couplings++
		}
	}
	return rows.Err()
}

// setUnseen counts what the extractor could not see, per kind, in each component.
func setUnseen(ctx context.Context, db *sql.DB, fileComp map[int64]*Component) error {
	rows, err := db.QueryContext(ctx, `SELECT file_id, kind, COUNT(*) FROM unseen WHERE snapshot_id IN (`+latestExtracted+`)
		AND file_id IS NOT NULL GROUP BY 1, 2`)
	if err != nil {
		return fmt.Errorf("unseen: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var fid int64
		var kind string
		var n int
		if err := rows.Scan(&fid, &kind, &n); err != nil {
			return err
		}
		if c := fileComp[fid]; c != nil {
			c.Detail.Unseen[kind] += n
		}
	}
	return rows.Err()
}
