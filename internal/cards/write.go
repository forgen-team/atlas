package cards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
)

// regradeClaim re-checks the claim against its evidence's current quotes,
// rewrites verify_json and the claim's grade.
func regradeClaim(ctx context.Context, tx *sql.Tx, claimID string) (grade string, conflict bool, err error) {
	var text string
	if err := tx.QueryRowContext(ctx, `SELECT text FROM claims WHERE id = ?`, claimID).Scan(&text); err != nil {
		return "", false, fmt.Errorf("claim %s: %w", claimID, err)
	}
	evs, err := evidence.Query(ctx, tx, `id IN (SELECT evidence_id FROM claim_evidence WHERE claim_id = ?)`, claimID)
	if err != nil {
		return "", false, err
	}
	grade, conflict, checks := gradeFor(text, evs)
	for i, ev := range evs {
		raw, err := json.Marshal(checks[i])
		if err != nil {
			return "", false, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE claim_evidence SET verify_json = ? WHERE claim_id = ? AND evidence_id = ?`,
			string(raw), claimID, ev.ID); err != nil {
			return "", false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE claims SET grade = ? WHERE id = ?`, grade, claimID); err != nil {
		return "", false, err
	}
	return grade, conflict, nil
}

// refreshCard regrades every claim and sets the card's grade (weakest claim),
// conflict (any claim) and status (cardStatus); rejected claims do not count
// toward grade and conflict.
func refreshCard(ctx context.Context, tx *sql.Tx, cardID string) error {
	type row struct{ id, status string }
	rows, err := tx.QueryContext(ctx, `SELECT id, status FROM claims WHERE card_id = ? ORDER BY ord`, cardID)
	if err != nil {
		return err
	}
	var claims []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.status); err != nil {
			rows.Close()
			return err
		}
		claims = append(claims, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var grades, statuses []string
	conflict := false
	for _, c := range claims {
		g, cf, err := regradeClaim(ctx, tx, c.id)
		if err != nil {
			return err
		}
		statuses = append(statuses, c.status)
		if c.status != Rejected {
			grades, conflict = append(grades, g), conflict || cf
		}
	}
	var from string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM cards WHERE id = ?`, cardID).Scan(&from); err != nil {
		return err
	}
	to := cardStatus(statuses)
	if _, err := tx.ExecContext(ctx, `UPDATE cards SET grade = ?, conflict = ?, status = ?, updated_at = ? WHERE id = ?`,
		evidence.MinGrade(grades...), conflict, to, id.Now(), cardID); err != nil {
		return err
	}
	return runStatusHooks(ctx, tx, cardID, from, to)
}

// ftsText is what cards_fts indexes for a card: its title and claim sentences.
func ftsText(ctx context.Context, tx *sql.Tx, cardID string) (rowid int64, title, body string, err error) {
	if err = tx.QueryRowContext(ctx, `SELECT rowid, title FROM cards WHERE id = ?`, cardID).Scan(&rowid, &title); err != nil {
		return 0, "", "", fmt.Errorf("card %s: %w", cardID, err)
	}
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(group_concat(text, char(10)), '') FROM (SELECT text FROM claims WHERE card_id = ? ORDER BY ord)`,
		cardID).Scan(&body)
	return rowid, title, body, err
}

func ftsInsert(ctx context.Context, tx *sql.Tx, cardID string) error {
	rowid, title, body, err := ftsText(ctx, tx, cardID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO cards_fts (rowid, title, body) VALUES (?, ?, ?)`, rowid, title, body)
	return err
}

// ftsDelete removes the card's index entry; cards_fts is contentless, so
// the delete must repeat the indexed values — call it before changing them.
func ftsDelete(ctx context.Context, tx *sql.Tx, cardID string) error {
	rowid, title, body, err := ftsText(ctx, tx, cardID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO cards_fts (cards_fts, rowid, title, body) VALUES ('delete', ?, ?, ?)`, rowid, title, body)
	return err
}

// inTx runs fn in a transaction.
func inTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Patch changes a card's own fields; nil fields stay.
type Patch struct {
	Title  *string
	AreaID *string
	Body   json.RawMessage
}

// Update applies p to the card.
func Update(ctx context.Context, db *sql.DB, cardID string, p Patch) (Card, error) {
	if p.Title != nil && strings.TrimSpace(*p.Title) == "" {
		return Card{}, errors.New("card title is empty")
	}
	if len(p.Body) > 0 && !json.Valid(p.Body) {
		return Card{}, errors.New("card body is not valid JSON")
	}
	err := inTx(ctx, db, func(tx *sql.Tx) error {
		cur, err := getCard(ctx, tx, cardID)
		if err != nil {
			return err
		}
		if err := ftsDelete(ctx, tx, cardID); err != nil {
			return err
		}
		if p.Title != nil {
			cur.Title = *p.Title
		}
		if p.AreaID != nil {
			cur.AreaID = *p.AreaID
		}
		if len(p.Body) > 0 {
			cur.Body = p.Body
		}
		if _, err := tx.ExecContext(ctx, `UPDATE cards SET title = ?, area_id = ?, body_json = ?, updated_at = ? WHERE id = ?`,
			cur.Title, nullable(cur.AreaID), string(cur.Body), id.Now(), cardID); err != nil {
			return err
		}
		return ftsInsert(ctx, tx, cardID)
	})
	if err != nil {
		return Card{}, err
	}
	return Get(ctx, db, cardID)
}

// SetSummary writes the card's one business-word sentence (review.Headline
// reads it first). The card's place in the lists (updated_at) stays.
func SetSummary(ctx context.Context, db *sql.DB, cardID, summary string) error {
	res, err := db.ExecContext(ctx, `UPDATE cards SET summary = ? WHERE id = ?`, strings.TrimSpace(summary), cardID)
	if err != nil {
		return fmt.Errorf("card %s summary: %w", cardID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete removes a card, its claims and their claim_evidence rows (evidence rows stay).
func Delete(ctx context.Context, db *sql.DB, cardID string) error {
	return inTx(ctx, db, func(tx *sql.Tx) error {
		if err := ftsDelete(ctx, tx, cardID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM cards WHERE id = ?`, cardID)
		return err
	})
}

// AddClaim adds a claim to the card. A claim with grade unknown is not
// added: a question card is made and returned instead.
func AddClaim(ctx context.Context, db *sql.DB, cardID string, c NewClaim) (Card, *Card, error) {
	var question *Card
	err := inTx(ctx, db, func(tx *sql.Tx) error {
		cur, err := getCard(ctx, tx, cardID)
		if err != nil {
			return err
		}
		if err := ftsDelete(ctx, tx, cardID); err != nil {
			return err
		}
		in := NewCard{WorkspaceID: cur.WorkspaceID, Kind: cur.Kind, Title: cur.Title, AreaID: cur.AreaID, Origin: cur.Origin, SnapshotGroup: cur.SnapshotGroup}
		if question, err = addClaim(ctx, tx, cardID, in, c); err != nil {
			return err
		}
		if err := refreshCard(ctx, tx, cardID); err != nil {
			return err
		}
		return ftsInsert(ctx, tx, cardID)
	})
	if err != nil {
		return Card{}, nil, err
	}
	card, err := Get(ctx, db, cardID)
	return card, question, err
}

// DeleteClaim removes a claim and refreshes its card.
func DeleteClaim(ctx context.Context, db *sql.DB, claimID string) error {
	return inTx(ctx, db, func(tx *sql.Tx) error {
		var cardID string
		if err := tx.QueryRowContext(ctx, `SELECT card_id FROM claims WHERE id = ?`, claimID).Scan(&cardID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("claim %s: %w", claimID, ErrNotFound)
			}
			return err
		}
		if err := ftsDelete(ctx, tx, cardID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM claims WHERE id = ?`, claimID); err != nil {
			return err
		}
		if err := refreshCard(ctx, tx, cardID); err != nil {
			return err
		}
		return ftsInsert(ctx, tx, cardID)
	})
}

// CurrentSnapshotGroup names the workspace's current code state: the newest
// done snapshot id of each enabled source, ordered by source id, joined with
// ",". A source turned off is left out, as extract.LatestCodeSnapshots does
// (2026-12-10: answers quoted a retired repository the user had turned off).
// It is "" before the first snapshot.
func CurrentSnapshotGroup(ctx context.Context, db evidence.DB) (string, error) {
	var group string
	err := db.QueryRowContext(ctx, `SELECT COALESCE(group_concat(id, ','), '') FROM (
		SELECT s.id FROM snapshots s JOIN sources src ON src.id = s.source_id AND src.enabled = 1
		WHERE s.status = 'done' AND s.id = (
			SELECT t.id FROM snapshots t WHERE t.source_id = s.source_id AND t.status = 'done' ORDER BY t.taken_at DESC, t.id DESC LIMIT 1)
		ORDER BY s.source_id)`).Scan(&group)
	if err != nil {
		return "", fmt.Errorf("snapshot group: %w", err)
	}
	return group, nil
}
