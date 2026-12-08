package cards

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/id"
)

// ErrLastEvidence: a claim keeps at least one evidence (with none it would be
// a question, not a claim).
var ErrLastEvidence = errors.New("the claim's last evidence cannot be detached")

// DetachEvidence takes one evidence off a claim (근거 떼기, atlas.md §9-5):
// the claim stays, its claim_evidence row moves to claim_evidence_detached
// and the card is regraded, so a conflict that evidence caused is gone. The
// claim's status does not change. UndoDetach puts it back.
func DetachEvidence(ctx context.Context, db *sql.DB, claimID, evidenceID string) (Claim, error) {
	err := inTx(ctx, db, func(tx *sql.Tx) error {
		cardID, err := claimCard(ctx, tx, claimID)
		if err != nil {
			return err
		}
		var verify string
		err = tx.QueryRowContext(ctx, `SELECT verify_json FROM claim_evidence WHERE claim_id = ? AND evidence_id = ?`, claimID, evidenceID).Scan(&verify)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("evidence %s of claim %s: %w", evidenceID, claimID, ErrNotFound)
		}
		if err != nil {
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM claim_evidence WHERE claim_id = ?`, claimID).Scan(&n); err != nil {
			return err
		}
		if n <= 1 {
			return fmt.Errorf("claim %s: %w", claimID, ErrLastEvidence)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO claim_evidence_detached (claim_id, evidence_id, verify_json, detached_at) VALUES (?, ?, ?, ?)`,
			claimID, evidenceID, verify, id.Now()); err != nil {
			return fmt.Errorf("detach evidence: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM claim_evidence WHERE claim_id = ? AND evidence_id = ?`, claimID, evidenceID); err != nil {
			return err
		}
		return refreshCard(ctx, tx, cardID)
	})
	if err != nil {
		return Claim{}, err
	}
	return GetClaim(ctx, db, claimID)
}

// UndoDetach puts back the evidence DetachEvidence took off the claim last
// (되돌리기). ErrNoUndo when it is not detached.
func UndoDetach(ctx context.Context, db *sql.DB, claimID, evidenceID string) (Claim, error) {
	err := inTx(ctx, db, func(tx *sql.Tx) error {
		cardID, err := claimCard(ctx, tx, claimID)
		if err != nil {
			return err
		}
		var rowID int64
		var verify string
		err = tx.QueryRowContext(ctx, `SELECT id, verify_json FROM claim_evidence_detached
			WHERE claim_id = ? AND evidence_id = ? AND undone_at IS NULL ORDER BY id DESC LIMIT 1`, claimID, evidenceID).Scan(&rowID, &verify)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("evidence %s of claim %s is not detached: %w", evidenceID, claimID, ErrNoUndo)
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO claim_evidence (claim_id, evidence_id, verify_json) VALUES (?, ?, ?)`,
			claimID, evidenceID, verify); err != nil {
			return fmt.Errorf("reattach evidence: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE claim_evidence_detached SET undone_at = ? WHERE id = ?`, id.Now(), rowID); err != nil {
			return err
		}
		return refreshCard(ctx, tx, cardID)
	})
	if err != nil {
		return Claim{}, err
	}
	return GetClaim(ctx, db, claimID)
}

func claimCard(ctx context.Context, tx *sql.Tx, claimID string) (string, error) {
	var cardID string
	err := tx.QueryRowContext(ctx, `SELECT card_id FROM claims WHERE id = ?`, claimID).Scan(&cardID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("claim %s: %w", claimID, ErrNotFound)
	}
	return cardID, err
}
