package narrate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
)

// narrate_outputs states.
const (
	stateDone   = "done"
	stateFailed = "failed"
)

// stored is a narrate_outputs row.
type stored struct {
	Point       llm.Point
	Target      string
	Hash        string
	Model       string
	State       string
	CardID      string
	ClaimIDs    []string
	QuestionIDs []string
	CallIDs     []string
	Result      outcome
	Error       string
}

// loadStored reads the row of (point, target), or nil when there is none.
func loadStored(ctx context.Context, db *sql.DB, point llm.Point, target string) (*stored, error) {
	s := stored{Point: point, Target: target}
	var claims, questions, calls, result string
	err := db.QueryRowContext(ctx, `SELECT input_hash, model, state, COALESCE(card_id,''), claim_ids_json, question_ids_json, call_ids_json,
		result_json, COALESCE(error,'') FROM narrate_outputs WHERE point = ? AND target_id = ?`, string(point), target).
		Scan(&s.Hash, &s.Model, &s.State, &s.CardID, &claims, &questions, &calls, &result, &s.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("narrate output %s %s: %w", point, target, err)
	}
	for _, f := range []struct {
		raw string
		dst any
	}{{claims, &s.ClaimIDs}, {questions, &s.QuestionIDs}, {calls, &s.CallIDs}, {result, &s.Result}} {
		if err := json.Unmarshal([]byte(f.raw), f.dst); err != nil {
			return nil, fmt.Errorf("narrate output %s %s: %w", point, target, err)
		}
	}
	return &s, nil
}

// saveStored upserts the row.
func saveStored(ctx context.Context, db *sql.DB, s stored) error {
	enc := func(v any, empty string) (string, error) {
		b, err := json.Marshal(v)
		if err != nil || string(b) == "null" {
			return empty, err
		}
		return string(b), nil
	}
	var vals [4]string
	for i, v := range []any{s.ClaimIDs, s.QuestionIDs, s.CallIDs} {
		var err error
		if vals[i], err = enc(v, "[]"); err != nil {
			return err
		}
	}
	res, err := enc(s.Result, "{}")
	if err != nil {
		return err
	}
	vals[3] = res
	_, err = db.ExecContext(ctx, `INSERT INTO narrate_outputs (point, target_id, input_hash, model, state, card_id, claim_ids_json, question_ids_json,
		result_json, call_ids_json, kept, dropped, unknowns, error, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (point, target_id) DO UPDATE SET input_hash = excluded.input_hash, model = excluded.model, state = excluded.state,
		card_id = excluded.card_id, claim_ids_json = excluded.claim_ids_json, question_ids_json = excluded.question_ids_json,
		result_json = excluded.result_json, call_ids_json = excluded.call_ids_json, kept = excluded.kept, dropped = excluded.dropped,
		unknowns = excluded.unknowns, error = excluded.error, updated_at = excluded.updated_at`,
		string(s.Point), s.Target, s.Hash, s.Model, s.State, nullable(s.CardID), vals[0], vals[1], vals[3], vals[2],
		s.Result.Kept, s.Result.Dropped, len(s.QuestionIDs), nullable(s.Error), id.Now())
	if err != nil {
		return fmt.Errorf("save narrate output: %w", err)
	}
	return nil
}

// present reports whether a stored result is still on its card: the card
// and every claim and question card it made exist.
func present(ctx context.Context, db *sql.DB, sp *spec, s *stored) (bool, error) {
	if sp.present != nil {
		return sp.present(ctx, db, s)
	}
	ids := append(append([]string{}, s.ClaimIDs...), s.QuestionIDs...)
	if s.CardID != "" {
		ok, err := rowExists(ctx, db, `SELECT 1 FROM cards WHERE id = ?`, s.CardID)
		if err != nil || !ok {
			return false, err
		}
	}
	for i, cid := range ids {
		q := `SELECT 1 FROM claims WHERE id = ?`
		if i >= len(s.ClaimIDs) {
			q = `SELECT 1 FROM cards WHERE id = ?`
		}
		ok, err := rowExists(ctx, db, q, cid)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

func rowExists(ctx context.Context, db *sql.DB, q string, arg any) (bool, error) {
	var one int
	err := db.QueryRowContext(ctx, q, arg).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
