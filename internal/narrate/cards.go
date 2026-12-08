package narrate

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/verify"
)

// MaxEvidence bounds the evidence of one target in a pack.
const MaxEvidence = 12

// cardRow is a card a point narrates.
type cardRow struct {
	id, title string
	body      map[string]any
}

// loadCards reads the cards matching where (on cards), in order, at most
// limit (0 = all), and builds a unit for each from its extracted claims' evidence.
func loadCards(ctx context.Context, db *sql.DB, where, order string, limit int, build func(c cardRow) (label, context string)) ([]*unit, error) {
	if limit <= 0 {
		limit = -1
	}
	var args []any
	if ids := cardsOf(ctx); len(ids) > 0 {
		where = "(" + where + ") AND id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
		for _, id := range ids {
			args = append(args, id)
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT id, title, body_json FROM cards WHERE `+where+` ORDER BY `+order+` LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("narrate targets: %w", err)
	}
	var list []cardRow
	for rows.Next() {
		var c cardRow
		var body string
		if err := rows.Scan(&c.id, &c.title, &body); err != nil {
			rows.Close()
			return nil, err
		}
		if c.body, err = bodyMap(json.RawMessage(body)); err != nil {
			rows.Close()
			return nil, fmt.Errorf("card %s: %w", c.id, err)
		}
		list = append(list, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]*unit, 0, len(list))
	for _, c := range list {
		evs, err := cardEvidence(ctx, db, c.id)
		if err != nil {
			return nil, err
		}
		label, context := build(c)
		out = append(out, &unit{target: c.id, cardID: c.id, label: label, context: context, evidence: evs})
	}
	return out, nil
}

// cardEvidence is the live evidence of the card's claims that narration did
// not add (so a run's own claims never change the next run's input).
func cardEvidence(ctx context.Context, db *sql.DB, cardID string) ([]evidence.Evidence, error) {
	evs, err := evidence.Query(ctx, db, `state != 'orphaned' AND id IN (SELECT ce.evidence_id FROM claim_evidence ce JOIN claims c ON c.id = ce.claim_id
		WHERE c.card_id = ? AND c.id NOT IN (SELECT j.value FROM narrate_outputs o, json_each(o.claim_ids_json) j WHERE o.card_id = ?))`, cardID, cardID)
	if err != nil {
		return nil, err
	}
	if len(evs) > MaxEvidence {
		evs = evs[:MaxEvidence]
	}
	return evs, nil
}

// writeCard applies an outcome to an existing card: patch edits the body
// (and may return a new title), claims and question cards are synced.
func writeCard(ctx context.Context, r *runner, u *unit, o outcome, claims []verify.Kept,
	patch func(c cards.Card, body map[string]any) (title *string, changed bool)) (written, error) {
	card, err := cards.Get(ctx, r.db, u.cardID)
	if err != nil {
		return written{}, err
	}
	body, err := bodyMap(card.Body)
	if err != nil {
		return written{}, err
	}
	if title, changed := patch(card, body); changed {
		raw, err := json.Marshal(body)
		if err != nil {
			return written{}, err
		}
		if _, err := cards.Update(ctx, r.db, card.ID, cards.Patch{Title: title, Body: raw}); err != nil {
			return written{}, err
		}
	}
	return syncAll(ctx, r, u, card.ID, claims, o.Unknowns)
}

// syncAll syncs the narrated claims and question cards of cardID.
func syncAll(ctx context.Context, r *runner, u *unit, cardID string, claims []verify.Kept, unknowns []verify.Unknown) (written, error) {
	var prevClaims, prevQuestions []string
	if u.prev != nil {
		prevClaims, prevQuestions = u.prev.ClaimIDs, u.prev.QuestionIDs
	}
	ids, qs, err := syncClaims(ctx, r.db, cardID, prevClaims, claims)
	if err != nil {
		return written{}, err
	}
	qids, err := syncQuestions(ctx, r.db, r.ws, prevQuestions, unknowns)
	if err != nil {
		return written{}, err
	}
	return written{cardID: cardID, claimIDs: nonNilList(ids), questionIDs: nonNilList(append(qids, qs...))}, nil
}

func nonNilList(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

type cardsKey struct{}

// WithCards narrows the card points of a run to ids (none = every card).
func WithCards(ctx context.Context, ids []string) context.Context {
	if len(ids) == 0 {
		return ctx
	}
	return context.WithValue(ctx, cardsKey{}, ids)
}

func cardsOf(ctx context.Context) []string {
	ids, _ := ctx.Value(cardsKey{}).([]string)
	return ids
}
