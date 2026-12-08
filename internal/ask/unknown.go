package ask

import (
	"context"
	"fmt"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
)

// recordAsked notes that unknown idx of a turn became question card cardID
// (카드로 저장). Rows put in by the removed one-by-one action stay as they are.
func recordAsked(ctx context.Context, db evidence.DB, turnID string, idx int, cardID string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO ask_unknown_cards (turn_id, idx, card_id, created_at) VALUES (?, ?, ?, ?)`,
		turnID, idx, cardID, id.Now())
	if err != nil {
		return fmt.Errorf("record asked unknown: %w", err)
	}
	return nil
}

// askedUnknowns lists the unknown indexes of a turn already put into the questions.
func askedUnknowns(ctx context.Context, db evidence.DB, turnID string) ([]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT idx FROM ask_unknown_cards WHERE turn_id = ? ORDER BY idx`, turnID)
	if err != nil {
		return nil, fmt.Errorf("asked unknowns: %w", err)
	}
	defer rows.Close()
	out := []int{}
	for rows.Next() {
		var i int
		if err := rows.Scan(&i); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
