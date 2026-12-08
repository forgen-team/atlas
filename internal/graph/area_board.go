package graph

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
)

// 영역 정하기의 읽기(재설계 atlas.md §8-5): 영역마다 이름·역할·띠·순서·확정 여부와
// 그 근거(컴포넌트 수 · 저장소별 수 · 폴더 · 배정 근거 · 규칙 수), 영역 없는
// 컴포넌트(폴더 낱말로 묶은 것), 영역 사이 호출·표 공유. 제품 지도도 같은 값을 읽는다.

// Board is the read of 영역 정하기.
type Board struct {
	Areas      []BoardArea      `json:"areas"`
	Unassigned []UnassignedComp `json:"unassigned"`
	Relations  []AreaRelation   `json:"relations"`
	// Hidden counts the noise components (tests, generated code) left out.
	Hidden Hidden `json:"hidden"`
}

// BoardArea is one area with what backs it.
type BoardArea struct {
	Area
	Components int            `json:"components"`
	Files      int            `json:"files"`
	Repos      []RepoCount    `json:"repos"`
	Folders    []string       `json:"folders"` // component folders, largest first (at most boardFolders)
	Basis      map[string]int `json:"basis"`   // components by area basis (token, route, http, repo, pin)
	Rules      RuleCount      `json:"rules"`
}

// RepoCount is how many of an area's components one repository holds.
type RepoCount struct {
	SourceID   string `json:"sourceId"`
	Source     string `json:"source"`
	Role       string `json:"role"` // fe | be | other
	Components int    `json:"components"`
}

// RuleCount: an area's policy cards a person confirmed, and the ones waiting.
type RuleCount struct {
	Confirmed int `json:"confirmed"`
	Waiting   int `json:"waiting"`
}

// UnassignedComp is a component without an area; Group is its folder word
// ("" = only layer words, like components or utils — a shared-base candidate).
type UnassignedComp struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source"`
	Files  int    `json:"files"`
	Group  string `json:"group"`
}

// AreaRelation is what two areas exchange in code: calls from From to To and
// table use between them (component_edges http · db).
type AreaRelation struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Calls  int    `json:"calls"`
	Tables int    `json:"tables"`
}

const boardFolders = 6

// AreaNodes are the components the map reads (noise left out), with the count left out.
func AreaNodes(ctx context.Context, db *sql.DB) ([]Node, error) {
	nodes, _, err := areaNodes(ctx, db)
	return nodes, err
}

func areaNodes(ctx context.Context, db *sql.DB) ([]Node, Hidden, error) {
	nodes, err := loadNodes(ctx, db, "1 = 1")
	if err != nil {
		return nil, Hidden{}, err
	}
	return splitNoise(ctx, db, nodes, "")
}

// AreaBoard reads 영역 정하기: areas by band (core in order, then helping,
// then not yet placed, then the shared base), each by size.
func AreaBoard(ctx context.Context, db *sql.DB) (Board, error) {
	areas, err := Areas(ctx, db)
	if err != nil {
		return Board{}, err
	}
	nodes, hidden, err := areaNodes(ctx, db)
	if err != nil {
		return Board{}, err
	}
	rules, err := areaRules(ctx, db)
	if err != nil {
		return Board{}, err
	}
	b := Board{Areas: make([]BoardArea, 0, len(areas)), Unassigned: []UnassignedComp{}, Hidden: hidden}
	idx := map[string]int{}
	for _, a := range areas {
		idx[a.ID] = len(b.Areas)
		b.Areas = append(b.Areas, BoardArea{Area: a, Repos: []RepoCount{}, Folders: []string{}, Basis: map[string]int{}, Rules: rules[a.ID]})
	}
	byArea := map[string][]Node{}
	for _, n := range nodes {
		i, ok := idx[n.AreaID]
		if !ok {
			b.Unassigned = append(b.Unassigned, UnassignedComp{ID: n.ID, Name: n.Name, Source: n.Source, Files: n.Files, Group: firstToken(n)})
			continue
		}
		byArea[n.AreaID] = append(byArea[n.AreaID], n)
		a := &b.Areas[i]
		a.Components++
		a.Files += n.Files
		a.Basis[n.AreaBasis]++
	}
	for i := range b.Areas {
		fillRepos(&b.Areas[i], byArea[b.Areas[i].ID])
	}
	slices.SortStableFunc(b.Areas, boardOrder)
	slices.SortStableFunc(b.Unassigned, func(x, y UnassignedComp) int {
		return cmp.Or(cmp.Compare(x.Group, y.Group), cmp.Compare(y.Files, x.Files), cmp.Compare(x.Name, y.Name))
	})
	b.Relations, err = AreaRelations(ctx, db)
	return b, err
}

var bandRank = map[string]int{BandCore: 0, BandSupport: 1, BandNone: 2, BandFoundation: 3}

func boardOrder(x, y BoardArea) int {
	return cmp.Or(cmp.Compare(bandRank[x.Band], bandRank[y.Band]), cmp.Compare(x.Order, y.Order),
		cmp.Compare(y.Components, x.Components), cmp.Compare(x.Name, y.Name))
}

// fillRepos counts an area's components per repository and keeps its largest folders.
func fillRepos(a *BoardArea, nodes []Node) {
	slices.SortStableFunc(nodes, func(x, y Node) int { return cmp.Compare(y.Files, x.Files) })
	at := map[string]int{}
	for _, n := range nodes {
		if len(a.Folders) < boardFolders && !slices.Contains(a.Folders, n.Name) {
			a.Folders = append(a.Folders, n.Name)
		}
		i, ok := at[n.SourceID]
		if !ok {
			i = len(a.Repos)
			at[n.SourceID] = i
			a.Repos = append(a.Repos, RepoCount{SourceID: n.SourceID, Source: n.Source, Role: n.Role})
		}
		a.Repos[i].Components++
	}
	slices.SortStableFunc(a.Repos, func(x, y RepoCount) int {
		return cmp.Or(cmp.Compare(y.Components, x.Components), cmp.Compare(x.Source, y.Source))
	})
}

func firstToken(n Node) string {
	if len(n.Paths) == 0 {
		return ""
	}
	if t := areaTokens(&n.Component); len(t) > 0 {
		return t[0]
	}
	return ""
}

// areaRules counts the live policy cards of each area (cards.area_id, set by cards.LinkAreas).
func areaRules(ctx context.Context, db *sql.DB) (map[string]RuleCount, error) {
	rows, err := db.QueryContext(ctx, `SELECT area_id, SUM(status = 'confirmed'), SUM(status != 'confirmed') FROM cards
		WHERE kind = 'policy' AND archived_at IS NULL AND status != 'rejected' AND area_id IS NOT NULL GROUP BY area_id`)
	if err != nil {
		return nil, fmt.Errorf("area rules: %w", err)
	}
	defer rows.Close()
	out := map[string]RuleCount{}
	for rows.Next() {
		var id string
		var r RuleCount
		if err := rows.Scan(&id, &r.Confirmed, &r.Waiting); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

// AreaRelations sums the http and db edges between components of two
// different areas, most first.
func AreaRelations(ctx context.Context, db *sql.DB) ([]AreaRelation, error) {
	rows, err := db.QueryContext(ctx, `SELECT a.area_id, b.area_id, SUM(CASE e.kind WHEN 'http' THEN e.count ELSE 0 END),
		SUM(CASE e.kind WHEN 'db' THEN e.count ELSE 0 END)
		FROM component_edges e JOIN components a ON a.id = e.from_id JOIN components b ON b.id = e.to_id
		WHERE e.kind IN ('http', 'db') AND a.area_id IS NOT NULL AND b.area_id IS NOT NULL AND a.area_id != b.area_id
		GROUP BY a.area_id, b.area_id`)
	if err != nil {
		return nil, fmt.Errorf("area relations: %w", err)
	}
	defer rows.Close()
	out := []AreaRelation{}
	for rows.Next() {
		var r AreaRelation
		if err := rows.Scan(&r.From, &r.To, &r.Calls, &r.Tables); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(x, y AreaRelation) int {
		return cmp.Or(cmp.Compare(y.Calls+y.Tables, x.Calls+x.Tables), cmp.Compare(x.From, y.From), cmp.Compare(x.To, y.To))
	})
	return out, rows.Err()
}
