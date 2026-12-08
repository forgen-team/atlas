package policy

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/id"
)

// Event kinds (policy_events.kind).
const (
	EventChanged  = "changed"
	EventGone     = "gone"
	EventReturned = "returned"
)

type storedCand struct {
	id, hash, state, cardID string
}

// Changes counts what a run did to the stored candidates.
type Changes struct {
	New      int `json:"new"`
	Changed  int `json:"changed"`
	Same     int `json:"same"`
	Gone     int `json:"gone"`
	Returned int `json:"returned"`
	Events   int `json:"events"`
	// Retired: unreviewed cards of gone document-rule candidates, archived.
	Retired int `json:"retired"`
}

// persist upserts the candidates of one kind by key, keeping ids and cards,
// marks the missing ones gone, and records events on candidates with a card.
func persist(ctx context.Context, db *sql.DB, workspaceID, group, kind string, cands []*Candidate) (Changes, error) {
	var ch Changes
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return ch, err
	}
	defer func() { _ = tx.Rollback() }()
	old, err := loadStored(ctx, tx, workspaceID, kind)
	if err != nil {
		return ch, err
	}
	now := id.Now()
	seen := map[string]bool{}
	for _, c := range cands {
		seen[c.Key] = true
		if err := upsert(ctx, tx, workspaceID, group, now, c, old, &ch); err != nil {
			return ch, err
		}
	}
	for key, o := range old {
		if seen[key] || o.state == StateGone {
			continue
		}
		ch.Gone++
		if _, err := tx.ExecContext(ctx, `UPDATE policy_candidates SET state = ?, updated_at = ? WHERE id = ?`, StateGone, now, o.id); err != nil {
			return ch, fmt.Errorf("mark candidate gone: %w", err)
		}
		if err := addEvent(ctx, tx, workspaceID, group, now, o.id, o.cardID, EventGone, &ch); err != nil {
			return ch, err
		}
		// an untouched card of a gone document rule or policy candidate goes
		// with it (a test-name card, a rule now grouped with its other places)
		if o.cardID != "" && (strings.HasPrefix(key, "doc:") || kind == KindPolicy) {
			if err := retireUntouched(ctx, tx, now, o.id, o.cardID, &ch); err != nil {
				return ch, err
			}
		}
	}
	return ch, tx.Commit()
}

// retireUntouched archives the card of a gone document-rule or policy candidate when
// nobody reviewed it (still unreviewed, no review of the card or its claims)
// and unlinks it, so a returning candidate gets a fresh card. A card a person
// looked at stays as it is.
func retireUntouched(ctx context.Context, tx *sql.Tx, now, candID, cardID string, ch *Changes) error {
	res, err := tx.ExecContext(ctx, `UPDATE cards SET archived_at = ? WHERE id = ? AND archived_at IS NULL AND status = 'unreviewed'
		AND NOT EXISTS (SELECT 1 FROM reviews r WHERE (r.target_kind = 'card' AND r.target_id = cards.id)
			OR (r.target_kind = 'claim' AND r.target_id IN (SELECT id FROM claims WHERE card_id = cards.id)))`, now, cardID)
	if err != nil {
		return fmt.Errorf("retire card: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	ch.Retired++
	_, err = tx.ExecContext(ctx, `UPDATE policy_candidates SET card_id = NULL WHERE id = ?`, candID)
	return err
}

// retireNonRules archives the untouched cards earlier runs made for
// candidates that state no rule (ruleShaped); a card a person looked at stays.
func retireNonRules(ctx context.Context, db *sql.DB, list []*Candidate) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var ch Changes
	now := id.Now()
	for _, c := range list {
		if c.CardID == "" || c.ID == "" {
			continue
		}
		before := ch.Retired
		if err := retireUntouched(ctx, tx, now, c.ID, c.CardID, &ch); err != nil {
			return 0, err
		}
		if ch.Retired > before {
			c.CardID = ""
		}
	}
	return ch.Retired, tx.Commit()
}

// retireOrphanDocCards archives the untouched cards made from a document-rule
// candidate that is gone or now points at another card (cards left behind by
// earlier rules); cards a person reviewed stay.
func retireOrphanDocCards(ctx context.Context, db *sql.DB, workspaceID string, ch *Changes) error {
	res, err := db.ExecContext(ctx, `UPDATE cards SET archived_at = ? WHERE workspace_id = ? AND kind = 'question' AND origin = 'extracted'
		AND archived_at IS NULL AND status = 'unreviewed'
		AND EXISTS (SELECT 1 FROM policy_candidates p WHERE p.id = json_extract(cards.body_json, '$.candidateId') AND p.cand_key LIKE 'doc:%'
			AND (p.state = ? OR COALESCE(p.card_id, '') <> cards.id))
		AND NOT EXISTS (SELECT 1 FROM reviews r WHERE (r.target_kind = 'card' AND r.target_id = cards.id)
			OR (r.target_kind = 'claim' AND r.target_id IN (SELECT id FROM claims WHERE card_id = cards.id)))`, id.Now(), workspaceID, StateGone)
	if err != nil {
		return fmt.Errorf("retire orphan doc cards: %w", err)
	}
	n, _ := res.RowsAffected()
	ch.Retired += int(n)
	return nil
}

func loadStored(ctx context.Context, tx *sql.Tx, workspaceID, kind string) (map[string]storedCand, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, cand_key, input_hash, state, COALESCE(card_id,'') FROM policy_candidates WHERE workspace_id = ? AND kind = ?`, workspaceID, kind)
	if err != nil {
		return nil, fmt.Errorf("load candidates: %w", err)
	}
	defer rows.Close()
	out := map[string]storedCand{}
	for rows.Next() {
		var key string
		var s storedCand
		if err := rows.Scan(&s.id, &key, &s.hash, &s.state, &s.cardID); err != nil {
			return nil, err
		}
		out[key] = s
	}
	return out, rows.Err()
}

func upsert(ctx context.Context, tx *sql.Tx, workspaceID, group, now string, c *Candidate, old map[string]storedCand, ch *Changes) error {
	sig, err := json.Marshal(c.Signals)
	if err != nil {
		return err
	}
	sc, err := json.Marshal(c.Breakdown)
	if err != nil {
		return err
	}
	o, ok := old[c.Key]
	if !ok {
		ch.New++
		c.ID, c.CreatedAt = id.New(), now
		_, err := tx.ExecContext(ctx, `INSERT INTO policy_candidates (id, workspace_id, snapshot_group, signals_json, primary_symbol, score, input_hash,
			state, kind, cand_key, title, source, path, symbol_path, score_json, docs_json, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, COALESCE(?, '{}'), ?, ?)`,
			c.ID, workspaceID, group, string(sig), nullInt(c.SymbolID), c.Score, c.InputHash, StateLive, c.Kind, c.Key, c.Title,
			nullStr(c.Source), nullStr(c.Path), nullStr(c.Symbol), string(sc), docsJSON(c), now, now)
		if err != nil {
			return fmt.Errorf("insert candidate: %w", err)
		}
		return nil
	}
	c.ID, c.CardID = o.id, o.cardID
	event := ""
	switch {
	case o.state == StateGone:
		ch.Returned++
		event = EventReturned
	case o.hash != c.InputHash:
		ch.Changed++
		event = EventChanged
	default:
		ch.Same++
	}
	_, err = tx.ExecContext(ctx, `UPDATE policy_candidates SET snapshot_group = ?, signals_json = ?, primary_symbol = ?, score = ?, input_hash = ?,
		state = ?, title = ?, source = ?, path = ?, symbol_path = ?, score_json = ?, updated_at = ?,
		docs_json = COALESCE(?, docs_json) WHERE id = ?`,
		group, string(sig), nullInt(c.SymbolID), c.Score, c.InputHash, StateLive, c.Title, nullStr(c.Source), nullStr(c.Path), nullStr(c.Symbol),
		string(sc), now, docsJSON(c), c.ID)
	if err != nil {
		return fmt.Errorf("update candidate: %w", err)
	}
	if event == "" {
		return nil
	}
	return addEvent(ctx, tx, workspaceID, group, now, c.ID, c.CardID, event, ch)
}

// addEvent records a candidate change on a candidate that has a card.
func addEvent(ctx context.Context, tx *sql.Tx, workspaceID, group, now, candID, cardID, kind string, ch *Changes) error {
	if cardID == "" {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO policy_events (workspace_id, candidate_id, card_id, kind, snapshot_group, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, workspaceID, candID, cardID, kind, group, now); err != nil {
		return fmt.Errorf("insert policy event: %w", err)
	}
	ch.Events++
	return nil
}

// setCard links a candidate to the card made from it, with its doc check.
func setCard(ctx context.Context, db *sql.DB, c *Candidate) error {
	docs, err := json.Marshal(c.Docs)
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `UPDATE policy_candidates SET card_id = ?, docs_json = ? WHERE id = ?`, nullStr(c.CardID), string(docs), c.ID); err != nil {
		return fmt.Errorf("set candidate card: %w", err)
	}
	return nil
}

// docsJSON is the document check of a candidate checked this run, or nil
// (keep what is stored).
func docsJSON(c *Candidate) any {
	if c.Docs.Matches == nil {
		return nil
	}
	raw, err := json.Marshal(c.Docs)
	if err != nil {
		return nil
	}
	return string(raw)
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}
