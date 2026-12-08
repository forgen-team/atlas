package policy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/cards"
)

// ErrNotFound is returned for an unknown candidate id.
var ErrNotFound = errors.New("candidate not found")

// Filter selects candidates for List.
type Filter struct {
	Kind     string  // policy (default) | term | question
	Limit    int     // default 50, at most 1000
	MinScore float64 // score ≥ this
	All      bool    // include gone candidates
	Carded   bool    // only candidates that have a card (what the card list shows)
}

const candColumns = `id, kind, cand_key, title, COALESCE(source,''), COALESCE(path,''), COALESCE(symbol_path,''), COALESCE(primary_symbol,0),
	score, score_json, signals_json, docs_json, state, COALESCE(card_id,''), input_hash, created_at, updated_at`

func scanCand(row interface{ Scan(...any) error }) (Candidate, error) {
	var c Candidate
	var sc, sig, docs string
	if err := row.Scan(&c.ID, &c.Kind, &c.Key, &c.Title, &c.Source, &c.Path, &c.Symbol, &c.SymbolID, &c.Score, &sc, &sig, &docs,
		&c.State, &c.CardID, &c.InputHash, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return c, err
	}
	if err := json.Unmarshal([]byte(sc), &c.Breakdown); err != nil {
		return c, fmt.Errorf("candidate %s score: %w", c.ID, err)
	}
	if err := json.Unmarshal([]byte(sig), &c.Signals); err != nil {
		return c, fmt.Errorf("candidate %s signals: %w", c.ID, err)
	}
	if err := json.Unmarshal([]byte(docs), &c.Docs); err != nil {
		return c, fmt.Errorf("candidate %s docs: %w", c.ID, err)
	}
	return c, nil
}

// List returns candidates best first.
func List(ctx context.Context, db *sql.DB, workspaceID string, f Filter) ([]Candidate, error) {
	if f.Kind == "" {
		f.Kind = KindPolicy
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 50
	}
	q := `SELECT ` + candColumns + ` FROM policy_candidates WHERE workspace_id = ? AND kind = ? AND score >= ?`
	if !f.All {
		q += ` AND state = 'live'`
	}
	if f.Carded {
		q += ` AND card_id IS NOT NULL AND card_id <> ''`
	}
	rows, err := db.QueryContext(ctx, q+` ORDER BY score DESC, cand_key LIMIT ?`, workspaceID, f.Kind, f.MinScore, f.Limit)
	if err != nil {
		return nil, fmt.Errorf("list candidates: %w", err)
	}
	defer rows.Close()
	out := []Candidate{}
	for rows.Next() {
		c, err := scanCand(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Event is one policy_events row.
type Event struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	CardID    string `json:"cardId,omitempty"`
	Group     string `json:"snapshotGroup"`
	CreatedAt string `json:"createdAt"`
}

// Detail is a candidate with its card (claims, evidence), links and events.
type Detail struct {
	Candidate Candidate    `json:"candidate"`
	Card      *cards.Card  `json:"card,omitempty"`
	Links     []cards.Link `json:"links"`
	Events    []Event      `json:"events"`
}

// Get reads one candidate of the workspace with its card and events.
func Get(ctx context.Context, db *sql.DB, workspaceID, candID string) (Detail, error) {
	c, err := scanCand(db.QueryRowContext(ctx, `SELECT `+candColumns+` FROM policy_candidates WHERE id = ? AND workspace_id = ?`, candID, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return Detail{}, fmt.Errorf("%s: %w", candID, ErrNotFound)
	}
	if err != nil {
		return Detail{}, err
	}
	d := Detail{Candidate: c, Links: []cards.Link{}}
	if c.CardID != "" {
		card, err := cards.Get(ctx, db, c.CardID)
		switch {
		case err == nil:
			d.Card = &card
			if d.Links, err = cards.Links(ctx, db, "card", c.CardID); err != nil {
				return Detail{}, err
			}
		case !errors.Is(err, cards.ErrNotFound): // a deleted card leaves the candidate without one
			return Detail{}, err
		}
	}
	d.Events, err = events(ctx, db, candID)
	return d, err
}

func events(ctx context.Context, db *sql.DB, candID string) ([]Event, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, kind, COALESCE(card_id,''), snapshot_group, created_at FROM policy_events WHERE candidate_id = ? ORDER BY id`, candID)
	if err != nil {
		return nil, fmt.Errorf("policy events: %w", err)
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Kind, &e.CardID, &e.Group, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
