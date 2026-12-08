package graph

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
)

// 서비스 구조도(GET /map?level=services): 저장소 하나가 노드, 저장소 사이의 http 호출과
// 같이 쓰는 표가 선이다. 읽기만 한다 — Witems 사본에서도 같은 값을 돌려준다.

// Service is one repository on the structure map.
type Service struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Role       string `json:"role"` // fe | be | lib | other (be > fe > lib > other over its components)
	Components int    `json:"components"`
	Files      int    `json:"files"`
}

// ServiceLink is http calls from one repository to another (kind http,
// count = calls) or tables both use (kind db, count = shared tables,
// From < To by id).
type ServiceLink struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// ServiceMap is the structure map: repositories and the links between them, most first.
type ServiceMap struct {
	Services []Service     `json:"services"`
	Links    []ServiceLink `json:"links"`
}

// ServiceCall is one API of a link: the method and route path, and how many calls.
type ServiceCall struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Count  int    `json:"count"`
}

// ServiceTable is one table both repositories of a db link use, with the uses in each.
type ServiceTable struct {
	Name string `json:"name"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

// ServiceLinkDetail is what one link is made of, most first: every API or table
// (ServiceLinkMax only guards against a runaway read).
type ServiceLinkDetail struct {
	Calls  []ServiceCall  `json:"calls"`
	Tables []ServiceTable `json:"tables"`
}

// ServiceLinkMax: the most rows of a link detail.
const ServiceLinkMax = 5000

var roleRank = map[string]int{"be": 4, "fe": 3, "lib": 2, "other": 1}

// Services reads the structure map.
func Services(ctx context.Context, db *sql.DB) (ServiceMap, error) {
	out := ServiceMap{Services: []Service{}, Links: []ServiceLink{}}
	rows, err := db.QueryContext(ctx, `SELECT c.source_id, COALESCE(src.name, ''), COALESCE(json_extract(c.detail_json, '$.role'), ''), COUNT(*), SUM(c.files)
		FROM components c LEFT JOIN sources src ON src.id = c.source_id
		WHERE c.source_id IS NOT NULL AND c.source_id != '' GROUP BY 1, 2, 3`)
	if err != nil {
		return out, fmt.Errorf("services: %w", err)
	}
	idx := map[string]int{}
	for rows.Next() {
		var s Service
		if err := rows.Scan(&s.ID, &s.Name, &s.Role, &s.Components, &s.Files); err != nil {
			rows.Close()
			return out, err
		}
		i, ok := idx[s.ID]
		if !ok {
			idx[s.ID] = len(out.Services)
			out.Services = append(out.Services, s)
			continue
		}
		at := &out.Services[i]
		at.Components += s.Components
		at.Files += s.Files
		if roleRank[s.Role] > roleRank[at.Role] {
			at.Role = s.Role
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	for i := range out.Services {
		if roleRank[out.Services[i].Role] == 0 {
			out.Services[i].Role = "other"
		}
	}
	slices.SortStableFunc(out.Services, func(x, y Service) int { return cmp.Compare(x.Name, y.Name) })
	if out.Links, err = httpLinks(ctx, db); err != nil {
		return out, err
	}
	tables, err := tableLinks(ctx, db)
	if err != nil {
		return out, err
	}
	out.Links = append(out.Links, tables...)
	slices.SortStableFunc(out.Links, func(x, y ServiceLink) int {
		return cmp.Or(cmp.Compare(y.Kind, x.Kind), cmp.Compare(y.Count, x.Count), cmp.Compare(x.From, y.From), cmp.Compare(x.To, y.To))
	})
	return out, nil
}

func httpLinks(ctx context.Context, db *sql.DB) ([]ServiceLink, error) {
	rows, err := db.QueryContext(ctx, `SELECT a.source_id, b.source_id, SUM(e.count)
		FROM component_edges e JOIN components a ON a.id = e.from_id JOIN components b ON b.id = e.to_id
		WHERE e.kind = 'http' AND a.source_id IS NOT NULL AND b.source_id IS NOT NULL AND a.source_id != b.source_id
		GROUP BY 1, 2`)
	if err != nil {
		return nil, fmt.Errorf("service links: %w", err)
	}
	defer rows.Close()
	out := []ServiceLink{}
	for rows.Next() {
		l := ServiceLink{Kind: "http"}
		if err := rows.Scan(&l.From, &l.To, &l.Count); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// tableUses: per repository and table name (lower case), the db edges of
// its latest snapshot.
const tableUses = `SELECT s.source_id AS src, LOWER(json_extract(e.detail_json, '$.table')) AS tb, COUNT(*) AS n
	FROM edges e JOIN files f ON f.id = e.from_file JOIN snapshots s ON s.id = f.snapshot_id
	WHERE e.kind = 'db' AND f.snapshot_id IN (` + latestExtracted + `) AND json_extract(e.detail_json, '$.table') IS NOT NULL
	GROUP BY 1, 2`

func tableLinks(ctx context.Context, db *sql.DB) ([]ServiceLink, error) {
	rows, err := db.QueryContext(ctx, `WITH t AS (`+tableUses+`)
		SELECT a.src, b.src, COUNT(*) FROM t a JOIN t b ON a.tb = b.tb AND a.src < b.src GROUP BY 1, 2`)
	if err != nil {
		return nil, fmt.Errorf("service tables: %w", err)
	}
	defer rows.Close()
	out := []ServiceLink{}
	for rows.Next() {
		l := ServiceLink{Kind: "db"}
		if err := rows.Scan(&l.From, &l.To, &l.Count); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ServiceLinkOf reads what one link is made of: the APIs from calls to
// (http, by method and route path) or the tables both use (db, either order).
func ServiceLinkOf(ctx context.Context, db *sql.DB, from, to, kind string) (ServiceLinkDetail, error) {
	out := ServiceLinkDetail{Calls: []ServiceCall{}, Tables: []ServiceTable{}}
	switch kind {
	case "db":
		rows, err := db.QueryContext(ctx, `WITH t AS (`+tableUses+`)
			SELECT a.tb, a.n, b.n FROM t a JOIN t b ON a.tb = b.tb WHERE a.src = ? AND b.src = ?
			ORDER BY a.n + b.n DESC, a.tb LIMIT ?`, from, to, ServiceLinkMax)
		if err != nil {
			return out, fmt.Errorf("service link tables: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var r ServiceTable
			if err := rows.Scan(&r.Name, &r.From, &r.To); err != nil {
				return out, err
			}
			out.Tables = append(out.Tables, r)
		}
		return out, rows.Err()
	case "http":
		rows, err := db.QueryContext(ctx, `SELECT COALESCE(json_extract(e.detail_json, '$.method'), ''),
			COALESCE(json_extract(e.detail_json, '$.pattern'), json_extract(e.detail_json, '$.url'), ''), COUNT(*)
			FROM edges e JOIN files f ON f.id = e.from_file JOIN snapshots s ON s.id = f.snapshot_id
			LEFT JOIN symbols y ON y.id = e.to_symbol JOIN files g ON g.id = COALESCE(e.to_file, y.file_id) JOIN snapshots s2 ON s2.id = g.snapshot_id
			WHERE e.kind = 'http' AND f.snapshot_id IN (`+latestExtracted+`) AND s.source_id = ? AND s2.source_id = ?
			GROUP BY 1, 2 ORDER BY 3 DESC, 2, 1 LIMIT ?`, from, to, ServiceLinkMax)
		if err != nil {
			return out, fmt.Errorf("service link calls: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var r ServiceCall
			if err := rows.Scan(&r.Method, &r.Path, &r.Count); err != nil {
				return out, err
			}
			out.Calls = append(out.Calls, r)
		}
		return out, rows.Err()
	}
	return out, ErrBadLinkKind
}

// ErrBadLinkKind: a link kind other than http or db.
var ErrBadLinkKind = errors.New("kind must be http or db")
