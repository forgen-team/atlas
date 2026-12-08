package graph

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/filerole"
)

// MaxDepth and MaxNodes bound a neighbourhood read.
const (
	MaxDepth = 3
	MaxNodes = 200
)

// ComponentView is a component's full detail (design §3 S3 node panel).
type ComponentView struct {
	Node
	Detail       Detail `json:"detail"`
	Area         *Area  `json:"area,omitempty"`
	SystemCardID string `json:"systemCardId,omitempty"`
}

// Get returns one component with its detail, area and system card.
func Get(ctx context.Context, db *sql.DB, componentID string) (ComponentView, error) {
	nodes, err := loadNodes(ctx, db, "c.id = ?", componentID)
	if err != nil {
		return ComponentView{}, err
	}
	if len(nodes) == 0 {
		return ComponentView{}, fmt.Errorf("%w: %s", ErrNotFound, componentID)
	}
	if nodes, _, err = splitNoise(filerole.WithNoise(ctx, true), db, nodes, componentID); err != nil {
		return ComponentView{}, err
	}
	v := ComponentView{Node: nodes[0], Detail: nodes[0].Detail}
	if v.AreaID != "" {
		var a Area
		err := db.QueryRowContext(ctx, `SELECT id, name, rule, confirmed FROM areas WHERE id = ?`, v.AreaID).Scan(&a.ID, &a.Name, &a.Rule, &a.Confirmed)
		switch {
		case err == nil:
			v.Area = &a
		case !errors.Is(err, sql.ErrNoRows):
			return v, err
		}
	}
	err = db.QueryRowContext(ctx, `SELECT id FROM cards WHERE kind = 'system' AND origin = 'extracted' AND archived_at IS NULL
		AND json_extract(body_json, '$.component.id') = ? ORDER BY created_at LIMIT 1`, componentID).Scan(&v.SystemCardID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return v, err
	}
	return v, nil
}

// GraphEdge is a component edge with its counts per kind.
type GraphEdge struct {
	From      string         `json:"from"`
	To        string         `json:"to"`
	Weights   map[string]int `json:"weights"`
	Certainty map[string]int `json:"certainty"`
	Total     int            `json:"total"`
}

// Neighborhood is the component, its neighbours up to a depth and the edges among them.
type Neighborhood struct {
	Center    string      `json:"center"`
	Depth     int         `json:"depth"`
	Nodes     []Node      `json:"nodes"`
	Edges     []GraphEdge `json:"edges"`
	Truncated bool        `json:"truncated"`
	// Hidden counts the noise neighbours left out (the center always stays).
	Hidden Hidden `json:"hidden"`
}

// Neighbors walks component edges in both directions from componentID.
func Neighbors(ctx context.Context, db *sql.DB, componentID string, depth int) (Neighborhood, error) {
	depth = max(1, min(depth, MaxDepth))
	edges, err := allEdges(ctx, db)
	if err != nil {
		return Neighborhood{}, err
	}
	out := Neighborhood{Center: componentID, Depth: depth, Nodes: []Node{}, Edges: []GraphEdge{}}
	seen := map[string]bool{componentID: true}
	frontier := map[string]bool{componentID: true}
	for d := 0; d < depth && len(frontier) > 0; d++ {
		next := map[string]bool{}
		for _, e := range edges {
			for _, pair := range [][2]string{{e.From, e.To}, {e.To, e.From}} {
				if !frontier[pair[0]] || seen[pair[1]] {
					continue
				}
				if len(seen) >= MaxNodes {
					out.Truncated = true
					continue
				}
				seen[pair[1]], next[pair[1]] = true, true
			}
		}
		frontier = next
	}
	ids := sortedKeys(seen)
	nodes, err := loadNodes(ctx, db, "c.id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+")", anySlice(ids)...)
	if err != nil {
		return out, err
	}
	if !slices.ContainsFunc(nodes, func(n Node) bool { return n.ID == componentID }) {
		return out, fmt.Errorf("%w: %s", ErrNotFound, componentID)
	}
	if out.Nodes, out.Hidden, err = splitNoise(ctx, db, nodes, componentID); err != nil {
		return out, err
	}
	shown := map[string]bool{}
	for _, n := range out.Nodes {
		shown[n.ID] = true
	}
	for _, e := range edges {
		if shown[e.From] && shown[e.To] {
			out.Edges = append(out.Edges, e)
		}
	}
	return out, nil
}

func anySlice(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// allEdges reads component_edges merged per (from, to), heaviest first.
func allEdges(ctx context.Context, db *sql.DB) ([]GraphEdge, error) {
	rows, err := db.QueryContext(ctx, `SELECT from_id, to_id, kind, certainty, count FROM component_edges ORDER BY from_id, to_id, kind, certainty`)
	if err != nil {
		return nil, fmt.Errorf("component edges: %w", err)
	}
	defer rows.Close()
	idx := map[[2]string]int{}
	var out []GraphEdge
	for rows.Next() {
		var from, to, kind, cert string
		var n int
		if err := rows.Scan(&from, &to, &kind, &cert, &n); err != nil {
			return nil, err
		}
		i, ok := idx[[2]string{from, to}]
		if !ok {
			i = len(out)
			idx[[2]string{from, to}] = i
			out = append(out, GraphEdge{From: from, To: to, Weights: map[string]int{}, Certainty: map[string]int{}})
		}
		out[i].Weights[kind] += n
		out[i].Certainty[cert] += n
		out[i].Total += n
	}
	return out, rows.Err()
}

// SourceScope is one repository's analysed snapshot.
type SourceScope struct {
	Source      string `json:"source"`
	SnapshotID  string `json:"snapshotId"`
	Commit      string `json:"commit"`
	CommittedAt string `json:"committedAt,omitempty"`
	TakenAt     string `json:"takenAt"`
	Components  int    `json:"components"`
	Files       int    `json:"files"`
}

// Scope is the analysis scope (design §3 S3 footer: commit, date, what was not seen).
type Scope struct {
	Sources    []SourceScope  `json:"sources"`
	Unseen     map[string]int `json:"unseen"`
	UnseenAll  int            `json:"unseenTotal"`
	GraphAt    string         `json:"graphAt,omitempty"`
	Components int            `json:"components"`
	Areas      int            `json:"areas"`
}

// Coverage reports the analysed snapshots and the unseen totals.
func Coverage(ctx context.Context, db *sql.DB) (Scope, error) {
	out := Scope{Sources: []SourceScope{}, Unseen: map[string]int{}}
	snaps, err := loadSnaps(ctx, db)
	if err != nil {
		return out, err
	}
	for _, s := range snaps {
		sc := SourceScope{Source: s.sourceName, SnapshotID: s.id, Commit: s.commit, CommittedAt: s.committedAt, TakenAt: s.takenAt}
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(files), 0) FROM components WHERE source_id = ?`, s.sourceID).
			Scan(&sc.Components, &sc.Files); err != nil {
			return out, err
		}
		out.Sources = append(out.Sources, sc)
	}
	rows, err := db.QueryContext(ctx, `SELECT kind, COUNT(*) FROM unseen WHERE snapshot_id IN (`+latestExtracted+`) GROUP BY kind`)
	if err != nil {
		return out, fmt.Errorf("unseen totals: %w", err)
	}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			rows.Close()
			return out, err
		}
		out.Unseen[k], out.UnseenAll = n, out.UnseenAll+n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	err = db.QueryRowContext(ctx, `SELECT COALESCE((SELECT MAX(finished_at) FROM graph_runs), ''), (SELECT COUNT(*) FROM components),
		(SELECT COUNT(*) FROM areas)`).Scan(&out.GraphAt, &out.Components, &out.Areas)
	return out, err
}
