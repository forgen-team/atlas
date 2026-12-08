package ask

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
)

// Save-card errors.
var (
	ErrAlreadySaved  = errors.New("this answer is already saved as a card")
	ErrNothingToSave = errors.New("this answer has no verified claims to save")
)

// SaveCard stores a turn's verified claims as one narrated card (design §9.3
// "카드로 저장") and its unknowns as question cards. The cited pack items
// become evidence rows; card evidence is reused. kind defaults to system.
// Unknowns already recorded in ask_unknown_cards (put in one by one before
// that action was removed) are skipped.
func SaveCard(ctx context.Context, db *sql.DB, workspaceID, turnID, kind string) (cards.Created, error) {
	t, err := GetTurn(ctx, db, workspaceID, turnID)
	if err != nil {
		return cards.Created{}, err
	}
	if t.CardID != "" {
		return cards.Created{}, ErrAlreadySaved
	}
	if t.Answer == nil || len(t.Answer.Claims) == 0 {
		return cards.Created{}, ErrNothingToSave
	}
	if kind == "" {
		kind = "system"
	}
	if kind == "question" {
		return cards.Created{}, fmt.Errorf("%w: an answer cannot be saved as a question card", ErrInvalid)
	}
	claims, saved, err := saveEvidence(ctx, db, t)
	if err != nil {
		return cards.Created{}, errors.Join(err, dropEvidence(ctx, db, saved))
	}
	body, err := json.Marshal(map[string]string{"from": "ask", "question": t.Question, "threadId": t.ThreadID, "turnId": t.ID})
	if err != nil {
		return cards.Created{}, err
	}
	created, err := cards.Create(ctx, db, cards.NewCard{WorkspaceID: workspaceID, Kind: kind, Title: threadTitle(t.Question),
		Body: body, Origin: "narrated", SnapshotGroup: t.Pack.SnapshotGroup, Claims: claims})
	if err != nil {
		return cards.Created{}, errors.Join(err, dropEvidence(ctx, db, saved))
	}
	for i, u := range t.Answer.Unknowns {
		if containsInt(t.AskedUnknowns, i) {
			continue // already put into the questions one by one
		}
		q, err := cards.ToQuestion(ctx, db, workspaceID, "narrated", u.Question, u.Why)
		if err != nil {
			return created, err
		}
		created.Questions = append(created.Questions, q)
		if err := recordAsked(ctx, db, t.ID, i, q.ID); err != nil {
			return created, err
		}
	}
	_, err = db.ExecContext(ctx, `UPDATE ask_turns SET card_id = ? WHERE id = ?`, created.Card.ID, t.ID)
	return created, err
}

// saveEvidence saves each cited item once and returns the claims to store
// plus the ids it created (to undo on failure).
func saveEvidence(ctx context.Context, db *sql.DB, t Turn) ([]cards.NewClaim, []string, error) {
	ids := map[string]string{} // ref → evidence id
	var created []string
	var claims []cards.NewClaim
	for _, c := range t.Answer.Claims {
		nc := cards.NewClaim{Text: c.Text}
		for _, ce := range c.Evidence {
			if _, done := ids[ce.Ref]; !done {
				it, ok := t.Pack.Find(ce.Ref)
				if !ok {
					return nil, created, fmt.Errorf("turn %s: cited %s is not in its pack", t.ID, ce.Ref)
				}
				ev := it.Evidence
				if ev.ID == "" {
					if err := evidence.Save(ctx, db, &ev); err != nil {
						return nil, created, err
					}
					created = append(created, ev.ID)
				}
				ids[ce.Ref] = ev.ID
			}
			nc.EvidenceIDs = append(nc.EvidenceIDs, ids[ce.Ref])
		}
		claims = append(claims, nc)
	}
	return claims, created, nil
}

func dropEvidence(ctx context.Context, db *sql.DB, ids []string) error {
	for _, eid := range ids {
		if _, err := db.ExecContext(ctx, `DELETE FROM evidence WHERE id = ?`, eid); err != nil {
			return err
		}
	}
	return nil
}
