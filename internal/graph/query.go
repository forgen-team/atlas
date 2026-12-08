package graph

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/i18n"
)

// ErrNotFound is returned for an unknown component; ErrBadGroup for a map
// grouping other than repo or area.
var (
	ErrNotFound = errors.New("component not found")
	ErrBadGroup = errors.New("group must be repo or area")
)

// KindCount is how many cards of one kind a component has and how many are confirmed.
type KindCount struct {
	Cards     int `json:"cards"`
	Confirmed int `json:"confirmed"`
}

// Node is a component with its summary numbers (map tree and graph nodes).
type Node struct {
	Component
	Routes   int                  `json:"routes"`
	Tables   int                  `json:"tables"`
	Risk     Risk                 `json:"risk"`
	Unseen   int                  `json:"unseen"`
	Coverage map[string]KindCount `json:"coverage"` // card kind → counts (design §4.3; person and risk are not card kinds)
}

// MapGroup is one branch of the map tree: a repository or an area.
type MapGroup struct {
	Key        string `json:"key"` // source id / area id ("" = components without an area)
	Name       string `json:"name"`
	Rule       string `json:"rule,omitempty"`
	Role       string `json:"role,omitempty"`
	Confirmed  bool   `json:"confirmed,omitempty"`
	Band       string `json:"band,omitempty"` // area 묶음의 띠(foundation = 공통 기반 — 업무 영역이 아님)
	Components []Node `json:"components"`
	Totals     Totals `json:"totals"`
}

// Totals sums a group's (or the map's) components.
type Totals struct {
	Components int `json:"components"`
	Files      int `json:"files"`
	Routes     int `json:"routes"`
	Tables     int `json:"tables"`
	Risk       int `json:"risk"`
	Unseen     int `json:"unseen"`
	Cards      int `json:"cards"`
	Confirmed  int `json:"confirmed"`
}

func (t *Totals) add(n Node) {
	t.Components++
	t.Files += n.Files
	t.Routes += n.Routes
	t.Tables += n.Tables
	t.Risk += n.Risk.Total()
	t.Unseen += n.Unseen
	for _, k := range n.Coverage {
		t.Cards += k.Cards
		t.Confirmed += k.Confirmed
	}
}

// MapView is the map tree (design §3 S3).
type MapView struct {
	Group  string     `json:"group"`
	Groups []MapGroup `json:"groups"`
	Totals Totals     `json:"totals"`
	// Hidden counts the noise components left out (all 0 when the noise is included).
	Hidden Hidden `json:"hidden"`
	// NoiseIncluded: the read asked for the noise too (filerole.WithNoise).
	NoiseIncluded bool `json:"noiseIncluded"`
}

// Hidden counts noise components left out of a read, by reason.
type Hidden struct {
	Components int            `json:"components"`
	Files      int            `json:"files"`
	ByReason   map[string]int `json:"byReason"`
}

func (h *Hidden) add(n Node) {
	h.Components++
	h.Files += n.Files
	h.ByReason[n.Noise]++
}

// noiseOf is why a component is noise now: its repository's role, then the
// stored file-role majority, then the excluded paths covering all its paths.
func noiseOf(nf *filerole.Filter, n Node) string {
	if r := nf.RepoRole(n.SourceID); r != filerole.RepoCode {
		return filerole.RepoReason(r)
	}
	if n.Detail.Noise != "" {
		return n.Detail.Noise
	}
	if len(n.Paths) == 0 {
		return ""
	}
	if n.Detail.Roles == nil { // a graph built before file roles: judge its folders
		if r := pathsNoise(n.Paths); r != "" {
			return r
		}
	}
	for _, p := range n.Paths {
		if p == "" || p == "." || !nf.Excluded(p) {
			return ""
		}
	}
	return filerole.ReasonExcluded
}

// pathsNoise is the noise role every path of a component has as a folder ("" otherwise).
func pathsNoise(paths []string) string {
	role := ""
	for _, p := range paths {
		if p == "" || p == "." {
			return ""
		}
		r := filerole.Of(p + "/x")
		if !filerole.Noise(r) || (role != "" && r != role) {
			return ""
		}
		role = r
	}
	return role
}

// splitNoise marks every node's noise and, unless ctx asks for the noise,
// moves the noise nodes out (keep reports the ids that must stay anyway).
func splitNoise(ctx context.Context, db *sql.DB, nodes []Node, keep string) ([]Node, Hidden, error) {
	h := Hidden{ByReason: map[string]int{}}
	nf, err := filerole.LoadFilter(ctx, db)
	if err != nil {
		return nil, h, err
	}
	include := filerole.IncludeNoise(ctx)
	out := nodes[:0]
	for _, n := range nodes {
		n.Noise = noiseOf(nf, n)
		if n.Noise != "" && !include && n.ID != keep {
			h.add(n)
			continue
		}
		out = append(out, n)
	}
	return out, h, nil
}

const componentColumns = `c.id, COALESCE(c.source_id,''), COALESCE(src.name,''), c.name, c.kind, c.rule, c.paths_json, c.files, c.lines,
	c.cohesion, COALESCE(c.area_id,''), c.area_basis, c.detail_json`

// loadNodes reads components (where = extra filter on c) with their coverage.
func loadNodes(ctx context.Context, db *sql.DB, where string, args ...any) ([]Node, error) {
	cov, err := coverage(ctx, db)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT `+componentColumns+` FROM components c LEFT JOIN sources src ON src.id = c.source_id
		WHERE `+where+` ORDER BY src.name, c.name, c.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list components: %w", err)
	}
	defer rows.Close()
	out := []Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		n.Coverage = cov[n.ID]
		if n.Coverage == nil {
			n.Coverage = map[string]KindCount{}
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func scanNode(row interface{ Scan(...any) error }) (Node, error) {
	var n Node
	var paths, detail string
	var cohesion sql.NullFloat64
	if err := row.Scan(&n.ID, &n.SourceID, &n.Source, &n.Name, &n.Kind, &n.Rule, &paths, &n.Files, &n.Lines, &cohesion, &n.AreaID, &n.AreaBasis, &detail); err != nil {
		return n, err
	}
	if err := json.Unmarshal([]byte(paths), &n.Paths); err != nil {
		return n, fmt.Errorf("component paths: %w", err)
	}
	if err := json.Unmarshal([]byte(detail), &n.Detail); err != nil {
		return n, fmt.Errorf("component detail: %w", err)
	}
	if cohesion.Valid {
		n.Cohesion = &cohesion.Float64
	}
	n.Role, n.Routes, n.Tables, n.Risk = n.Detail.Role, n.Detail.RouteCount, n.Detail.TableCount, n.Detail.Risk
	for _, v := range n.Detail.Unseen {
		n.Unseen += v
	}
	return n, nil
}

// coverage counts live cards per component and kind, each card once: cards
// whose body names the component and cards linked to it (links to_kind component).
func coverage(ctx context.Context, db *sql.DB) (map[string]map[string]KindCount, error) {
	// UNION (not ALL) over (component, card): a card both naming and linking the component counts once.
	rows, err := db.QueryContext(ctx, `SELECT u.comp, c.kind, COUNT(*), COALESCE(SUM(c.status = 'confirmed'), 0) FROM (
		SELECT json_extract(body_json, '$.component.id') AS comp, id AS card FROM cards
			WHERE archived_at IS NULL AND json_extract(body_json, '$.component.id') IS NOT NULL
		UNION
		SELECT l.to_id, l.from_id FROM links l WHERE l.from_kind = 'card' AND l.to_kind = 'component') u
		JOIN cards c ON c.id = u.card WHERE c.archived_at IS NULL
		GROUP BY 1, 2`)
	if err != nil {
		return nil, fmt.Errorf("coverage: %w", err)
	}
	defer rows.Close()
	out := map[string]map[string]KindCount{}
	for rows.Next() {
		var comp, kind string
		var k KindCount
		if err := rows.Scan(&comp, &kind, &k.Cards, &k.Confirmed); err != nil {
			return nil, err
		}
		if out[comp] == nil {
			out[comp] = map[string]KindCount{}
		}
		out[comp][kind] = k
	}
	return out, rows.Err()
}

// Map returns the component tree grouped by repository or by area candidate.
func Map(ctx context.Context, db *sql.DB, group string) (MapView, error) {
	if group == "" {
		group = "repo"
	}
	if group != "repo" && group != "area" {
		return MapView{}, ErrBadGroup
	}
	nodes, err := loadNodes(ctx, db, "1 = 1")
	if err != nil {
		return MapView{}, err
	}
	nodes, hidden, err := splitNoise(ctx, db, nodes, "")
	if err != nil {
		return MapView{}, err
	}
	var groups []MapGroup
	if group == "repo" {
		groups = byRepo(nodes)
	} else if groups, err = byArea(ctx, db, nodes); err != nil {
		return MapView{}, err
	}
	out := MapView{Group: group, Groups: groups, Hidden: hidden, NoiseIncluded: filerole.IncludeNoise(ctx)}
	for _, n := range nodes {
		out.Totals.add(n)
	}
	return out, nil
}

func byRepo(nodes []Node) []MapGroup {
	idx := map[string]int{}
	var out []MapGroup
	for _, n := range nodes {
		i, ok := idx[n.SourceID]
		if !ok {
			i = len(out)
			idx[n.SourceID] = i
			out = append(out, MapGroup{Key: n.SourceID, Name: n.Source, Role: n.Role})
		}
		out[i].Components = append(out[i].Components, n)
		out[i].Totals.add(n)
	}
	return out
}

func byArea(ctx context.Context, db *sql.DB, nodes []Node) ([]MapGroup, error) {
	areas, err := Areas(ctx, db)
	if err != nil {
		return nil, err
	}
	idx := map[string]int{}
	out := make([]MapGroup, 0, len(areas)+1)
	for _, a := range areas {
		idx[a.ID] = len(out)
		out = append(out, MapGroup{Key: a.ID, Name: a.Name, Rule: a.Rule, Confirmed: a.Confirmed, Band: a.Band, Components: []Node{}})
	}
	rest := MapGroup{Name: i18n.T("srv.graph.no_area"), Components: []Node{}}
	for _, n := range nodes {
		i, ok := idx[n.AreaID]
		if !ok {
			rest.Components = append(rest.Components, n)
			rest.Totals.add(n)
			continue
		}
		out[i].Components = append(out[i].Components, n)
		out[i].Totals.add(n)
	}
	slices.SortStableFunc(out, func(a, b MapGroup) int {
		return cmp.Or(cmp.Compare(b.Totals.Components, a.Totals.Components), cmp.Compare(a.Name, b.Name))
	})
	return append(out, rest), nil
}

// Areas lists the workspace's area candidates and confirmed areas, by name.
func Areas(ctx context.Context, db *sql.DB) ([]Area, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+areaColumns+` FROM areas ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("list areas: %w", err)
	}
	defer rows.Close()
	out := []Area{}
	for rows.Next() {
		var a Area
		a, err := scanArea(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
