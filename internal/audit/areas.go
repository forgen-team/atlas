package audit

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/forgen-team/atlas/internal/i18n"
)

// areaRow is one area with its name token's spread.
type areaRow struct {
	Name       string  `json:"name"`
	Components int     `json:"components"`
	TokenFiles int     `json:"tokenFiles"` // files in some area whose path holds the token
	OwnShare   float64 `json:"ownShare"`   // … of them inside this area
	Areas      int     `json:"areas"`      // areas the token appears in
	Repos      int     `json:"repos"`      // repositories the token appears in
	Generic    bool    `json:"generic"`
}

// A name token is generic when it is spread over the code rather than
// concentrated in its own area: most files that carry it belong to other
// areas, and it shows up in several areas and repositories.
const (
	genericOwnShare = 0.5
	genericMinAreas = 3
	genericMinRepos = 2
)

// areaQuality: share of business-area candidates named by a generic token,
// and the size of the largest area.
func areaQuality(ctx context.Context, e *env) Metric {
	m := Metric{Key: MAreas, Label: i18n.T("srv.audit.areas.label"), HigherIsBetter: false,
		Definition: i18n.T("srv.audit.areas.definition"),
		Condition:  i18n.T("srv.audit.areas.condition")}
	areas, err := loadAreas(ctx, e.db)
	if err != nil {
		return failed(m, err)
	}
	if len(areas) == 0 {
		return noData(m, i18n.T("srv.audit.areas.no_cands"))
	}
	files, err := areaFiles(ctx, e.db)
	if err != nil {
		return failed(m, err)
	}
	rows, generic, largest, inAreas := spread(areas, files)
	m = okMetric(m, generic, len(rows))
	m.Sample = rows
	share := 0.0
	if inAreas > 0 {
		share = float64(largest.Components) / float64(inAreas)
	}
	var names []string
	for _, r := range rows {
		if r.Generic {
			names = append(names, r.Name)
		}
	}
	m.Extra = map[string]any{"largestArea": largest.Name, "largestShare": share, "componentsInAreas": inAreas, "genericNames": names}
	m.Display += i18n.T("srv.audit.areas.largest", largest.Name, pct(share))
	return m
}

type area struct {
	id, name   string
	components int
	prefixes   map[string][]string // source id → component path prefixes
}

type areaFile struct {
	sourceID, path string
}

func loadAreas(ctx context.Context, db *sql.DB) ([]*area, error) {
	rows, err := db.QueryContext(ctx, `SELECT a.id, a.name, c.id, COALESCE(cf.source_id,''), COALESCE(cf.path_prefix,'')
		FROM areas a JOIN components c ON c.area_id = a.id LEFT JOIN component_files cf ON cf.component_id = c.id
		ORDER BY a.name, a.id, c.id, cf.source_id, cf.path_prefix`)
	if err != nil {
		return nil, fmt.Errorf("areas: %w", err)
	}
	defer rows.Close()
	var out []*area
	byID := map[string]*area{}
	comps := map[string]bool{}
	for rows.Next() {
		var aid, name, cid, src, prefix string
		if err := rows.Scan(&aid, &name, &cid, &src, &prefix); err != nil {
			return nil, err
		}
		a := byID[aid]
		if a == nil {
			a = &area{id: aid, name: name, prefixes: map[string][]string{}}
			byID[aid] = a
			out = append(out, a)
		}
		if !comps[cid] {
			comps[cid] = true
			a.components++
		}
		if src != "" {
			a.prefixes[src] = append(a.prefixes[src], prefix)
		}
	}
	return out, rows.Err()
}

func areaFiles(ctx context.Context, db *sql.DB) ([]areaFile, error) {
	snaps, err := latestSnapshots(ctx, db)
	if err != nil {
		return nil, err
	}
	var out []areaFile
	for _, s := range snaps {
		rows, err := db.QueryContext(ctx, `SELECT path FROM files WHERE snapshot_id = ? AND excluded_reason IS NULL ORDER BY path`, s.id)
		if err != nil {
			return nil, fmt.Errorf("files: %w", err)
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, areaFile{s.sourceID, p})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// fileArea is the area whose component prefix is the longest match of the file.
func fileArea(areas []*area, f areaFile) *area {
	var best *area
	bestLen := -1
	for _, a := range areas {
		for _, p := range a.prefixes[f.sourceID] {
			if (p == "" || f.path == p || strings.HasPrefix(f.path, p+"/")) && len(p) > bestLen {
				best, bestLen = a, len(p)
			}
		}
	}
	return best
}

func spread(areas []*area, files []areaFile) (rows []areaRow, generic int, largest areaRow, inAreas int) {
	type where struct{ area, repo string }
	tokenHits := map[string]map[where]int{}
	want := map[string]bool{}
	for _, a := range areas {
		want[normToken(a.name)] = true
		inAreas += a.components
	}
	for _, f := range files {
		a := fileArea(areas, f)
		if a == nil {
			continue
		}
		for _, t := range pathWords(f.path) {
			if !want[t] {
				continue
			}
			if tokenHits[t] == nil {
				tokenHits[t] = map[where]int{}
			}
			tokenHits[t][where{a.id, f.sourceID}]++
		}
	}
	for _, a := range areas {
		t := normToken(a.name)
		r := areaRow{Name: a.name, Components: a.components}
		areaSet, repoSet := map[string]bool{}, map[string]bool{}
		own := 0
		for w, n := range tokenHits[t] {
			r.TokenFiles += n
			areaSet[w.area], repoSet[w.repo] = true, true
			if w.area == a.id {
				own += n
			}
		}
		r.Areas, r.Repos = len(areaSet), len(repoSet)
		if r.TokenFiles > 0 {
			r.OwnShare = float64(own) / float64(r.TokenFiles)
		}
		r.Generic = r.TokenFiles > 0 && r.OwnShare < genericOwnShare && r.Areas >= genericMinAreas && r.Repos >= genericMinRepos
		if r.Generic {
			generic++
		}
		if r.Components > largest.Components {
			largest = r
		}
		rows = append(rows, r)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Components > rows[j].Components })
	return rows, generic, largest, inAreas
}

// pathWords splits a path into lower-case singular words (kebab, snake,
// camel case, Hangul runs).
func pathWords(p string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, normToken(string(cur)))
			cur = cur[:0]
		}
	}
	var prev rune
	for _, r := range p {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
		case unicode.IsUpper(r) && unicode.IsLower(prev):
			flush()
			cur = append(cur, r)
		case len(cur) > 0 && unicode.Is(unicode.Hangul, r) != unicode.Is(unicode.Hangul, prev):
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
		prev = r
	}
	flush()
	return out
}

// normToken lower-cases and drops a plural "s" ("customers" → "customer").
func normToken(t string) string {
	t = strings.ToLower(t)
	if strings.HasSuffix(t, "ies") && len(t) > 4 {
		return t[:len(t)-3] + "y"
	}
	if strings.HasSuffix(t, "s") && !strings.HasSuffix(t, "ss") && len(t) > 3 {
		return t[:len(t)-1]
	}
	return t
}
