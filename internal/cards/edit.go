package cards

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/evidence"
)

// editClaim replaces the claim's sentence (고쳐서 승인) and keeps the
// original in claim_edits under the confirming review. The search index is
// rewritten around the change (cards_fts is contentless).
func editClaim(ctx context.Context, tx *sql.Tx, cardID, claimID string, reviewID int64, before, after, now string) error {
	if err := setClaimText(ctx, tx, cardID, claimID, after); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO claim_edits (claim_id, review_id, before_text, after_text, at) VALUES (?, ?, ?, ?, ?)`,
		claimID, reviewID, before, after, now); err != nil {
		return fmt.Errorf("insert claim edit: %w", err)
	}
	return nil
}

// undoEdit puts back the sentence the review fixed, if it fixed one.
func undoEdit(ctx context.Context, tx *sql.Tx, cardID, claimID string, reviewID int64, now string) error {
	var editID int64
	var before string
	err := tx.QueryRowContext(ctx, `SELECT id, before_text FROM claim_edits WHERE claim_id = ? AND review_id = ? AND undone_at IS NULL`,
		claimID, reviewID).Scan(&editID, &before)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := setClaimText(ctx, tx, cardID, claimID, before); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE claim_edits SET undone_at = ? WHERE id = ?`, now, editID)
	return err
}

func setClaimText(ctx context.Context, tx *sql.Tx, cardID, claimID, text string) error {
	if err := ftsDelete(ctx, tx, cardID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE claims SET text = ? WHERE id = ?`, text, claimID); err != nil {
		return err
	}
	return ftsInsert(ctx, tx, cardID)
}

// ClaimEdit is one claim_edits row: a sentence a person fixed.
type ClaimEdit struct {
	ReviewID int64  `json:"reviewId"`
	Before   string `json:"before"`
	After    string `json:"after"`
	At       string `json:"at"`
	UndoneAt string `json:"undoneAt,omitempty"`
}

// ClaimEdits lists the sentence fixes of a claim, oldest first.
func ClaimEdits(ctx context.Context, db evidence.DB, claimID string) ([]ClaimEdit, error) {
	rows, err := db.QueryContext(ctx, `SELECT review_id, before_text, after_text, at, COALESCE(undone_at,'') FROM claim_edits WHERE claim_id = ? ORDER BY id`, claimID)
	if err != nil {
		return nil, fmt.Errorf("claim edits: %w", err)
	}
	defer rows.Close()
	out := []ClaimEdit{}
	for rows.Next() {
		var e ClaimEdit
		if err := rows.Scan(&e.ReviewID, &e.Before, &e.After, &e.At, &e.UndoneAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
