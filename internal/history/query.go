package history

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/connector/git"
)

// Errors of Owners and Coupled: no path given, or no source matches.
var (
	ErrNoPath   = errors.New("path is required")
	ErrNoSource = errors.New("no such git source")
)

// MaxAreas is how many areas People lists per identity.
const MaxAreas = 10

// Area is a directory an identity is the top owner of.
type Area struct {
	Source string  `json:"source"`
	Path   string  `json:"path"`
	Share  float64 `json:"share"`
	Churn  int     `json:"churn"`
}

// Person is an identity with its activity and areas (design §4.3 person).
type Person struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Confirmed   bool   `json:"confirmed"`
	Aliases     int    `json:"aliases"`
	Commits     int    `json:"commits"`
	LastActive  string `json:"lastActive,omitempty"`
	Window      string `json:"window"`
	Areas       []Area `json:"areas"`
}

// Hotspot is a file with its hotspot score (churn × lines).
type Hotspot struct {
	Source string  `json:"source"`
	Path   string  `json:"path"`
	Score  float64 `json:"score"`
	Churn  int     `json:"churn"`
	Lines  int     `json:"lines"`
}

// Owner is an identity's share of a path.
type Owner struct {
	IdentityID  string  `json:"identityId"`
	DisplayName string  `json:"displayName"`
	Share       float64 `json:"share"`
	Commits     int     `json:"commits"`
}

// PathOwners are the owners of one path per window.
type PathOwners struct {
	Source  string             `json:"source"`
	Path    string             `json:"path"`
	Churn   map[string]int     `json:"churn"`
	Owners  map[string][]Owner `json:"owners"`
	Islands []string           `json:"knowledgeIslandWindows"`
}

// Coupling is a file changed together with the asked path.
type Coupling struct {
	Source     string  `json:"source"`
	Path       string  `json:"path"`
	With       string  `json:"with"`
	Support    int     `json:"support"`
	Confidence float64 `json:"confidence"`
	Window     string  `json:"window"`
}

func sourceNames(ctx context.Context, db *sql.DB) (map[string]string, error) {
	list, err := git.List(ctx, db)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, s := range list {
		out[s.ID] = s.Name
	}
	return out, nil
}

func displayNames(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, display_name FROM identities`)
	if err != nil {
		return nil, fmt.Errorf("identities: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// ShallowSource is a repository whose history is a shallow clone.
type ShallowSource struct {
	Source  string `json:"source"`
	Commits int    `json:"commits"` // commits with real changes the metrics use (0: none)
}

// ShallowSources lists the shallow-clone repositories (metric ShallowMetric), by name.
func ShallowSources(ctx context.Context, db *sql.DB) ([]ShallowSource, error) {
	names, err := sourceNames(ctx, db)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT subject_id, value FROM metrics WHERE name = ? AND subject_kind = 'source'`, ShallowMetric)
	if err != nil {
		return nil, fmt.Errorf("shallow sources: %w", err)
	}
	defer rows.Close()
	out := []ShallowSource{}
	for rows.Next() {
		var subj string
		var v float64
		if err := rows.Scan(&subj, &v); err != nil {
			return nil, err
		}
		sid, _ := splitSubject(subj)
		out = append(out, ShallowSource{Source: names[sid], Commits: int(v)})
	}
	slices.SortFunc(out, func(a, b ShallowSource) int { return cmp.Compare(a.Source, b.Source) })
	return out, rows.Err()
}

// People lists identities, most commits first, with the directories they
// are the top owner of in window (biggest churn first).
func People(ctx context.Context, db *sql.DB, window string) ([]Person, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT i.id, i.display_name, i.confirmed, (SELECT COUNT(*) FROM identity_aliases a WHERE a.identity_id = i.id),
		       COUNT(c.sha), COALESCE(MAX(c.authored_at), '')
		FROM identities i LEFT JOIN commits c ON c.author_identity = i.id
		GROUP BY i.id ORDER BY COUNT(c.sha) DESC, i.id`)
	if err != nil {
		return nil, fmt.Errorf("people: %w", err)
	}
	defer rows.Close()
	out := []Person{}
	for rows.Next() {
		p := Person{Window: window, Areas: []Area{}}
		if err := rows.Scan(&p.ID, &p.DisplayName, &p.Confirmed, &p.Aliases, &p.Commits, &p.LastActive); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	areas, err := topAreas(ctx, db, window)
	if err != nil {
		return nil, err
	}
	for i := range out {
		a := areas[out[i].ID]
		slices.SortFunc(a, func(x, y Area) int { return cmp.Or(cmp.Compare(y.Churn, x.Churn), cmp.Compare(x.Path, y.Path)) })
		out[i].Areas = append(out[i].Areas, a[:min(MaxAreas, len(a))]...)
	}
	return out, nil
}

// topAreas maps identity → directories where it is the rank-1 owner in window.
func topAreas(ctx context.Context, db *sql.DB, window string) (map[string][]Area, error) {
	names, err := sourceNames(ctx, db)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
		SELECT o.subject_id, o.value, json_extract(o.params_json, '$.identity'), COALESCE(ch.value, 0)
		FROM metrics o LEFT JOIN metrics ch ON ch.subject_id = o.subject_id AND ch.window = o.window AND ch.name = 'churn'
		WHERE o.name = 'ownership' AND o.window = ? AND o.subject_kind = 'dir' AND json_extract(o.params_json, '$.rank') = 1`, window)
	if err != nil {
		return nil, fmt.Errorf("areas: %w", err)
	}
	defer rows.Close()
	out := map[string][]Area{}
	for rows.Next() {
		var subj, identity string
		var a Area
		var churn float64
		if err := rows.Scan(&subj, &a.Share, &identity, &churn); err != nil {
			return nil, err
		}
		sid, p := splitSubject(subj)
		a.Source, a.Path, a.Churn = names[sid], p, int(churn)
		out[identity] = append(out[identity], a)
	}
	return out, rows.Err()
}

// Hotspots lists the files with the highest hotspot score in window.
func Hotspots(ctx context.Context, db *sql.DB, window string, limit int) ([]Hotspot, error) {
	names, err := sourceNames(ctx, db)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT subject_id, value, params_json FROM metrics WHERE name = 'hotspot' AND window = ?
		ORDER BY value DESC, subject_id LIMIT ?`, window, limit)
	if err != nil {
		return nil, fmt.Errorf("hotspots: %w", err)
	}
	defer rows.Close()
	out := []Hotspot{}
	for rows.Next() {
		var subj, params string
		var h Hotspot
		if err := rows.Scan(&subj, &h.Score, &params); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(params), &h); err != nil {
			return nil, fmt.Errorf("hotspot params: %w", err)
		}
		sid, p := splitSubject(subj)
		h.Source, h.Path = names[sid], p
		out = append(out, h)
	}
	return out, rows.Err()
}

// subjects are the metric subjects of path in the sources matching source
// (id or name; "" = every source).
func subjects(ctx context.Context, db *sql.DB, source, p string) ([]any, map[string]string, error) {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil, nil, ErrNoPath
	}
	names, err := sourceNames(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	var out []any
	for sid, name := range names {
		if source == "" || source == sid || source == name {
			out = append(out, subjectID(sid, p))
		}
	}
	if len(out) == 0 {
		return nil, nil, fmt.Errorf("%w: %s", ErrNoSource, source)
	}
	return out, names, nil
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }
