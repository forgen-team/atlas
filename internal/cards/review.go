package cards

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
)

// ErrNoUndo: the claim has no verdict to take back (none yet, the last one
// was already undone, or its status has moved on since, e.g. re-anchoring).
var ErrNoUndo = errors.New("no verdict to undo")

// Review records a person's verdict on a claim (reviews row with the
// snapshot group at review time and the status before it) and moves the
// claim's status through the state machine. unsure is recorded without a
// status change. Confirming or rejecting a needs_recheck claim resolves its
// open recheck events. undo takes back the last verdict (see undoVerdict).
func Review(ctx context.Context, db *sql.DB, claimID, verdict, note string) (Claim, error) {
	return ReviewFixed(ctx, db, claimID, verdict, note, "")
}

// ReviewFixed is Review with 고쳐서 승인 (design §2-5, policy 23 §4): a
// non-empty text with verdict confirmed replaces the claim's sentence (the
// claim is regraded against its evidence) and the original sentence stays
// in claim_edits; undoing that verdict puts the original back. text equal
// to the current sentence is a plain confirm; text with another verdict is
// ErrInvalid.
func ReviewFixed(ctx context.Context, db *sql.DB, claimID, verdict, note, text string) (Claim, error) {
	to, err := verdictStatus(verdict)
	if err != nil {
		return Claim{}, err
	}
	text = strings.TrimSpace(text)
	if text != "" && verdict != VerdictConfirmed {
		return Claim{}, fmt.Errorf("%w: a fixed sentence goes with verdict confirmed only", ErrInvalid)
	}
	err = inTx(ctx, db, func(tx *sql.Tx) error {
		var cardID, from, cur string
		err := tx.QueryRowContext(ctx, `SELECT card_id, status, text FROM claims WHERE id = ?`, claimID).Scan(&cardID, &from, &cur)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("claim %s: %w", claimID, ErrNotFound)
		}
		if err != nil {
			return err
		}
		now := id.Now()
		if verdict == VerdictUndo {
			err = undoVerdict(ctx, tx, cardID, claimID, from, now)
		} else {
			err = applyVerdict(ctx, tx, claimID, from, to, now)
		}
		if err != nil {
			return err
		}
		reviewID, err := insertReview(ctx, tx, claimID, verdict, note, from, now)
		if err != nil {
			return err
		}
		if text != "" && text != cur {
			if err := editClaim(ctx, tx, cardID, claimID, reviewID, cur, text, now); err != nil {
				return err
			}
		}
		return refreshCard(ctx, tx, cardID)
	})
	if err != nil {
		return Claim{}, err
	}
	return GetClaim(ctx, db, claimID)
}

func applyVerdict(ctx context.Context, tx *sql.Tx, claimID, from, to, now string) error {
	if to == "" {
		return nil
	}
	if err := setStatus(ctx, tx, claimID, from, to); err != nil {
		return err
	}
	if from == NeedsRecheck && (to == Confirmed || to == Rejected) {
		// resolved_at = the review's at, so undo can reopen exactly these events.
		if _, err := tx.ExecContext(ctx, `UPDATE recheck_events SET resolved_at = ? WHERE claim_id = ? AND resolved_at IS NULL`, now, claimID); err != nil {
			return err
		}
	}
	return nil
}

func insertReview(ctx context.Context, tx *sql.Tx, claimID, verdict, note, from, now string) (int64, error) {
	group, err := CurrentSnapshotGroup(ctx, tx)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO reviews (target_kind, target_id, verdict, note, at, snapshot_group, from_status)
		VALUES ('claim', ?, ?, ?, ?, ?, ?)`, claimID, verdict, nullable(note), now, group, from)
	if err != nil {
		return 0, fmt.Errorf("insert review: %w", err)
	}
	return res.LastInsertId()
}

// lastVerdict is the claim's latest status-changing review (confirmed,
// rejected, asked or undo); ok is false when there is none.
type lastVerdict struct {
	id                int64
	verdict, at, from string
}

func latestVerdict(ctx context.Context, db evidence.DB, claimID string) (lastVerdict, bool, error) {
	var v lastVerdict
	err := db.QueryRowContext(ctx, `SELECT id, verdict, at, COALESCE(from_status,'') FROM reviews
		WHERE target_kind = 'claim' AND target_id = ? AND verdict IN ('confirmed','rejected','asked','undo') ORDER BY id DESC LIMIT 1`,
		claimID).Scan(&v.id, &v.verdict, &v.at, &v.from)
	if errors.Is(err, sql.ErrNoRows) {
		return v, false, nil
	}
	return v, err == nil, err
}

// canUndo: the last status-changing review is a verdict (not an undo) and
// the claim is still in the status it set.
func canUndo(last lastVerdict, ok bool, status string) bool {
	if !ok || last.verdict == VerdictUndo {
		return false
	}
	to, err := verdictStatus(last.verdict)
	return err == nil && to == status
}

// undoVerdict takes back the claim's last verdict: the claim returns to the
// status it had before it (unreviewed for reviews recorded before
// from_status existed), and recheck events that verdict resolved are open
// again, and a sentence that verdict fixed goes back to the original. Only
// the last verdict can be undone (an undo is not undone).
func undoVerdict(ctx context.Context, tx *sql.Tx, cardID, claimID, status, now string) error {
	last, ok, err := latestVerdict(ctx, tx, claimID)
	if err != nil {
		return err
	}
	if !canUndo(last, ok, status) {
		return fmt.Errorf("claim %s (%s): %w", claimID, status, ErrNoUndo)
	}
	prev := last.from
	if prev == "" {
		prev = Unreviewed
	}
	if _, err := tx.ExecContext(ctx, `UPDATE claims SET status = ? WHERE id = ?`, prev, claimID); err != nil {
		return err
	}
	if prev == NeedsRecheck {
		if _, err := tx.ExecContext(ctx, `UPDATE recheck_events SET resolved_at = NULL WHERE claim_id = ? AND resolved_at = ?`, claimID, last.at); err != nil {
			return err
		}
	}
	return undoEdit(ctx, tx, cardID, claimID, last.id, now)
}

// Undoable reports whether the claim's last verdict can be taken back.
func Undoable(ctx context.Context, db evidence.DB, claimID, status string) (bool, error) {
	last, ok, err := latestVerdict(ctx, db, claimID)
	if err != nil {
		return false, err
	}
	return canUndo(last, ok, status), nil
}

func verdictStatus(verdict string) (string, error) {
	switch verdict {
	case VerdictConfirmed:
		return Confirmed, nil
	case VerdictRejected:
		return Rejected, nil
	case VerdictAsked:
		return Asked, nil
	case VerdictUnsure, VerdictUndo:
		return "", nil
	}
	return "", fmt.Errorf("%w: unknown verdict %q", ErrInvalid, verdict)
}

// setStatus moves a claim from → to after checking the state machine.
func setStatus(ctx context.Context, tx *sql.Tx, claimID, from, to string) error {
	if err := Transition(from, to); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE claims SET status = ? WHERE id = ?`, to, claimID)
	return err
}

// ReviewRecord is one reviews row.
type ReviewRecord struct {
	ID            int64  `json:"id"`
	TargetKind    string `json:"targetKind"`
	TargetID      string `json:"targetId"`
	Verdict       string `json:"verdict"`
	Note          string `json:"note,omitempty"`
	At            string `json:"at"`
	SnapshotGroup string `json:"snapshotGroup"`
	FromStatus    string `json:"fromStatus,omitempty"` // claim status before the review
}

// Reviews lists the reviews of a claim or card, oldest first.
func Reviews(ctx context.Context, db evidence.DB, targetKind, targetID string) ([]ReviewRecord, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, target_kind, target_id, verdict, COALESCE(note,''), at, snapshot_group, COALESCE(from_status,'') FROM reviews
		WHERE target_kind = ? AND target_id = ? ORDER BY id`, targetKind, targetID)
	if err != nil {
		return nil, fmt.Errorf("list reviews: %w", err)
	}
	defer rows.Close()
	out := []ReviewRecord{}
	for rows.Next() {
		var r ReviewRecord
		if err := rows.Scan(&r.ID, &r.TargetKind, &r.TargetID, &r.Verdict, &r.Note, &r.At, &r.SnapshotGroup, &r.FromStatus); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
