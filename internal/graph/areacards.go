package graph

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// CardRef is one card in a code target's rule list (link /knowledge?card=).
type CardRef struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Grade  string `json:"grade"`
}

// statusOrder lists confirmed cards first, then the ones to look at.
var statusOrder = map[string]int{"confirmed": 0, "needs_recheck": 1, "unreviewed": 2, "asked": 3, "orphaned": 4}

// CardRefs reads the live, not rejected cards among ids: confirmed first, then by title.
func CardRefs(ctx context.Context, db *sql.DB, ids []string) ([]CardRef, error) {
	out := []CardRef{}
	for chunk := range slices.Chunk(ids, 500) {
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := db.QueryContext(ctx, `SELECT id, title, kind, status, grade FROM cards
			WHERE archived_at IS NULL AND status != 'rejected' AND id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")+`)`, args...)
		if err != nil {
			return nil, fmt.Errorf("card refs: %w", err)
		}
		if out, err = appendCardRefs(rows, out); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b CardRef) int {
		return cmp.Or(cmp.Compare(statusOrder[a.Status], statusOrder[b.Status]), cmp.Compare(a.Title, b.Title), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func appendCardRefs(rows *sql.Rows, out []CardRef) ([]CardRef, error) {
	defer rows.Close()
	for rows.Next() {
		var c CardRef
		if err := rows.Scan(&c.ID, &c.Title, &c.Kind, &c.Status, &c.Grade); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AreaCards lists the rule cards of an area (영역 개요의 규칙 목록): cards
// whose area is the area, cards linked to or naming a component of the area,
// and extra (the policy cards the area flow counts — flow.AreaFlow.CardIDs).
// System cards (a component's own description) and questions are left out.
func AreaCards(ctx context.Context, db *sql.DB, areaID string, extra []string) ([]CardRef, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM cards WHERE area_id = ?1
		UNION SELECT l.from_id FROM links l JOIN components c ON c.id = l.to_id
			WHERE l.from_kind = 'card' AND l.to_kind = 'component' AND c.area_id = ?1
		UNION SELECT k.id FROM cards k JOIN components c ON c.id = json_extract(k.body_json, '$.component.id') WHERE c.area_id = ?1`, areaID)
	if err != nil {
		return nil, fmt.Errorf("area cards %s: %w", areaID, err)
	}
	ids := slices.Clone(extra)
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Sort(ids)
	refs, err := CardRefs(ctx, db, slices.Compact(ids))
	return slices.DeleteFunc(refs, func(c CardRef) bool { return c.Kind == "system" || c.Kind == "question" }), err
}
