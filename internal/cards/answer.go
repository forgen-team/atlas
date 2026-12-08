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

// ErrAnswered: the question card already has an answer.
var ErrAnswered = errors.New("this question is already answered")

// Answered is the result of AnswerQuestion: the question card (its body now
// carries the answer) and the tacit card made from the answer.
type Answered struct {
	Question Card `json:"question"`
	Card     Card `json:"card"`
}

// AnswerQuestion stores the answer a person got to a question card (지식 ›
// 물어볼 것 › 답 붙여넣기) and saves it as a tacit card (암묵지 카드로 저장):
// one claim — the answer — backed by human evidence (who answered), already
// confirmed by the person who pasted it. The question card keeps the answer
// in its body (answer, answeredBy, answeredAt, tacitCardId), which takes it
// off the open questions. One transaction.
func AnswerQuestion(ctx context.Context, db *sql.DB, questionID, answer, who string) (Answered, error) {
	answer, who = strings.TrimSpace(answer), strings.TrimSpace(who)
	if answer == "" {
		return Answered{}, fmt.Errorf("%w: the answer is empty", ErrInvalid)
	}
	var tacitID string
	err := inTx(ctx, db, func(tx *sql.Tx) error {
		q, body, err := openQuestion(ctx, tx, questionID)
		if err != nil {
			return err
		}
		question, _ := body["question"].(string)
		if strings.TrimSpace(question) == "" {
			question = q.Title
		}
		now := id.Now()
		if tacitID, err = insertTacit(ctx, tx, q, question, answer, who, now); err != nil {
			return err
		}
		body["answer"], body["answeredBy"], body["answeredAt"], body["tacitCardId"] = answer, who, now, tacitID
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE cards SET body_json = ?, updated_at = ? WHERE id = ?`, string(raw), now, questionID)
		return err
	})
	if err != nil {
		return Answered{}, err
	}
	var out Answered
	if out.Question, err = Get(ctx, db, questionID); err != nil {
		return Answered{}, err
	}
	out.Card, err = Get(ctx, db, tacitID)
	return out, err
}

// openQuestion reads an unanswered question card and its body.
func openQuestion(ctx context.Context, tx *sql.Tx, questionID string) (Card, map[string]any, error) {
	q, err := getCard(ctx, tx, questionID)
	if err != nil {
		return Card{}, nil, err
	}
	if q.Kind != "question" {
		return Card{}, nil, fmt.Errorf("%w: card %s is not a question card", ErrInvalid, questionID)
	}
	body := map[string]any{}
	if err := json.Unmarshal(q.Body, &body); err != nil {
		return Card{}, nil, fmt.Errorf("question card %s body: %w", questionID, err)
	}
	if a, _ := body["answer"].(string); strings.TrimSpace(a) != "" {
		return Card{}, nil, fmt.Errorf("question %s: %w", questionID, ErrAnswered)
	}
	return q, body, nil
}

// insertTacit stores the tacit card with the answer as its one claim and
// confirms that claim (a reviews row, note = who answered).
func insertTacit(ctx context.Context, tx *sql.Tx, q Card, question, answer, who, now string) (string, error) {
	ev := evidence.Evidence{WorkspaceID: q.WorkspaceID, Kind: evidence.KindHuman, Quote: answer,
		Anchor: evidence.Anchor{ContentVersion: now}, DerivedFrom: "human", CapturedAt: now}
	if err := evidence.Save(ctx, tx, &ev); err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]string{"from": "question", "questionId": q.ID, "question": question, "answeredBy": who})
	if err != nil {
		return "", err
	}
	in := NewCard{WorkspaceID: q.WorkspaceID, Kind: "tacit", Title: question, AreaID: q.AreaID, Body: body, Origin: "human", SnapshotGroup: q.SnapshotGroup}
	cardID, err := insertCard(ctx, tx, in)
	if err != nil {
		return "", err
	}
	if extra, err := addClaim(ctx, tx, cardID, in, NewClaim{Text: answer, EvidenceIDs: []string{ev.ID}}); err != nil || extra != nil {
		return "", errors.Join(err, errors.New("the answer could not be stored as a claim"))
	}
	var claimID string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM claims WHERE card_id = ?`, cardID).Scan(&claimID); err != nil {
		return "", err
	}
	if err := setStatus(ctx, tx, claimID, Unreviewed, Confirmed); err != nil {
		return "", err
	}
	if _, err := insertReview(ctx, tx, claimID, VerdictConfirmed, answerNote(who), Unreviewed, now); err != nil {
		return "", err
	}
	if err := refreshCard(ctx, tx, cardID); err != nil {
		return "", err
	}
	return cardID, ftsInsert(ctx, tx, cardID)
}

func answerNote(who string) string {
	if who == "" {
		return "물어볼 것의 답"
	}
	return "물어볼 것의 답(" + who + ")"
}
