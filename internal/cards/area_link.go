package cards

import (
	"context"
	"database/sql"
	"fmt"
)

// 정책 카드의 업무 영역(재설계 atlas.md §10-5): 규칙 카드는 만들 때 영역을 모른다
// (cards.area_id 가 비어 있음). 근거 코드 경로 → 그 경로를 가진 컴포넌트(가장 긴
// 접두) → 컴포넌트의 영역으로 이어 붙인다. 근거 경로로 못 이으면 카드 본문의
// 컴포넌트(component.id)의 영역. graph 가 컴포넌트·영역을 다시 만든 뒤와 policy 가
// 카드를 만든 뒤에 돈다(LinkAreas).

// ruleAreaSQL: per policy card, the area of the first code evidence (claim
// order, then evidence id) whose most specific component has an area.
const ruleAreaSQL = `
WITH ev AS (
  SELECT k.id AS card_id, cl.ord, e.id AS eid, e.source_id AS src, json_extract(e.locator_json, '$.path') AS path
  FROM cards k JOIN claims cl ON cl.card_id = k.id AND cl.status != 'rejected'
  JOIN claim_evidence ce ON ce.claim_id = cl.id JOIN evidence e ON e.id = ce.evidence_id AND e.kind = 'code_span'
  WHERE k.kind = 'policy' AND k.archived_at IS NULL AND k.origin != 'human'
), hit AS (
  SELECT ev.card_id, ev.ord, ev.eid, co.area_id,
    ROW_NUMBER() OVER (PARTITION BY ev.card_id, ev.eid ORDER BY length(cf.path_prefix) DESC) AS rn
  FROM ev JOIN component_files cf ON cf.source_id = ev.src AND (cf.path_prefix = '' OR ev.path = cf.path_prefix
    OR substr(ev.path, 1, length(cf.path_prefix) + 1) = cf.path_prefix || '/')
  JOIN components co ON co.id = cf.component_id
), pick AS (
  SELECT card_id, area_id, ROW_NUMBER() OVER (PARTITION BY card_id ORDER BY ord, eid) AS rn
  FROM hit WHERE rn = 1 AND area_id IS NOT NULL
)
SELECT card_id, area_id FROM pick WHERE rn = 1
UNION ALL
SELECT k.id, co.area_id FROM cards k JOIN components co ON co.id = json_extract(k.body_json, '$.component.id')
WHERE k.kind = 'policy' AND k.archived_at IS NULL AND k.origin != 'human' AND co.area_id IS NOT NULL
  AND k.id NOT IN (SELECT card_id FROM pick WHERE rn = 1)`

// AreaLinks is what LinkAreas did.
type AreaLinks struct {
	Linked  int `json:"linked"`  // policy cards with an area after the run
	Changed int `json:"changed"` // cards whose area changed
	Cleared int `json:"cleared"` // cards whose area was gone and nothing else was found
}

// LinkAreas gives each extracted policy card the area of its code evidence
// (or its component). A card keeps an area that still exists when nothing
// is found now; an area that is gone is cleared. People's cards are left alone.
func LinkAreas(ctx context.Context, db *sql.DB) (AreaLinks, error) {
	found, err := ruleAreas(ctx, db)
	if err != nil {
		return AreaLinks{}, err
	}
	var res AreaLinks
	err = inTx(ctx, db, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT k.id, COALESCE(k.area_id, ''), a.id IS NOT NULL FROM cards k LEFT JOIN areas a ON a.id = k.area_id
			WHERE k.kind = 'policy' AND k.archived_at IS NULL AND k.origin != 'human'`)
		if err != nil {
			return fmt.Errorf("policy card areas: %w", err)
		}
		type change struct{ id, area string }
		var changes []change
		for rows.Next() {
			var id, cur string
			var exists bool
			if err := rows.Scan(&id, &cur, &exists); err != nil {
				rows.Close()
				return err
			}
			next := found[id]
			switch {
			case next != "" && next != cur:
				changes = append(changes, change{id, next})
				res.Changed++
			case next == "" && cur != "" && !exists:
				changes = append(changes, change{id, ""})
				res.Cleared++
			}
			if next != "" || (cur != "" && exists) {
				res.Linked++
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, c := range changes {
			if _, err := tx.ExecContext(ctx, `UPDATE cards SET area_id = ? WHERE id = ?`, nullable(c.area), c.id); err != nil {
				return fmt.Errorf("link card area: %w", err)
			}
		}
		return nil
	})
	return res, err
}

func ruleAreas(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, ruleAreaSQL)
	if err != nil {
		return nil, fmt.Errorf("rule areas: %w", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var card, area string
		if err := rows.Scan(&card, &area); err != nil {
			return nil, err
		}
		out[card] = area
	}
	return out, rows.Err()
}
