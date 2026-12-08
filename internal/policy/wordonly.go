package policy

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
)

// dropWordOnlyClaims takes off the value claims ('term' 관련 값: `code` 의 n,
// in English 'term' related value: n in `code`)
// an earlier run made from a document line that shares the term only
// (evidence.WordOnly): such a line is not a conflict, so the claim that
// compared it with the code goes and the card is regraded. Only untouched
// policy cards (no verdict, no detach, not archived) are changed, and a
// card keeps at least one claim. The card's conflict flag is not asked:
// such a line no longer makes a conflict (evidence.GradeClaim), and a flag
// stored by an earlier grading may still be set. It returns how many claims
// it took off.
func dropWordOnlyClaims(ctx context.Context, db *sql.DB, ws string) (int, error) {
	rows, err := db.QueryContext(ctx, `SELECT cl.id, cl.card_id, ce.verify_json, e.quote FROM claims cl
		JOIN cards c ON c.id = cl.card_id
		JOIN claim_evidence ce ON ce.claim_id = cl.id
		JOIN evidence e ON e.id = ce.evidence_id
		WHERE c.workspace_id = ? AND c.kind = 'policy' AND c.origin = 'extracted' AND c.archived_at IS NULL
			AND cl.status = 'unreviewed' AND (cl.text LIKE '''%'' 관련 값: %' OR cl.text LIKE '''%'' related value: %') AND e.kind <> ?
		ORDER BY cl.id`, ws, evidence.KindCodeSpan)
	if err != nil {
		return 0, fmt.Errorf("word-only claims: %w", err)
	}
	type hit struct{ claim, card string }
	var hits []hit
	for rows.Next() {
		var h hit
		var raw, quote string
		if err := rows.Scan(&h.claim, &h.card, &raw, &quote); err != nil {
			rows.Close()
			return 0, err
		}
		var v evidence.Verification
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			rows.Close()
			return 0, fmt.Errorf("claim %s verify: %w", h.claim, err)
		}
		if evidence.WordOnly(v, quote) {
			hits = append(hits, h)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, h := range hits {
		ok, err := untouched(ctx, db, h.card)
		if err != nil {
			return n, err
		}
		var claims int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM claims WHERE card_id = ?`, h.card).Scan(&claims); err != nil {
			return n, err
		}
		if !ok || claims < 2 {
			continue
		}
		if err := cards.DeleteClaim(ctx, db, h.claim); err != nil {
			return n, fmt.Errorf("drop word-only claim %s: %w", h.claim, err)
		}
		n++
	}
	return n, nil
}
