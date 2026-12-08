//go:build punisher

package export

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
)

// StaleJobKind is the jobs.kind that sends an exported card's stale flag to punisher.
const StaleJobKind = "export_stale"

func init() { cards.OnStatusChange(cardStatusChanged) }

// Sent is the outcome of sending one card.
type Sent struct {
	CardID    string `json:"cardId"`
	RemoteID  string `json:"remoteId"`
	Unchanged bool   `json:"unchanged"` // same text as last time: nothing was sent
}

// Failure is one card that could not be sent.
type Failure struct {
	CardID string `json:"cardId"`
	Error  string `json:"error"`
}

// Result is the outcome of ExportAll.
type Result struct {
	Sent        int       `json:"sent"`
	Unchanged   int       `json:"unchanged"`
	StaleSynced int       `json:"staleSynced"`
	Failed      []Failure `json:"failed"`
}

type exportRow struct {
	hash, remoteID   string
	stale, sentStale bool
}

func readExport(ctx context.Context, db *sql.DB, cardID string) (exportRow, bool, error) {
	var r exportRow
	err := db.QueryRowContext(ctx, `SELECT COALESCE(content_hash, ''), COALESCE(remote_id, ''), stale, sent_stale FROM exports WHERE card_id = ? AND target = ?`,
		cardID, TargetPunisher).Scan(&r.hash, &r.remoteID, &r.stale, &r.sentStale)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

func contentHash(o Out) string {
	sum := sha256.Sum256([]byte(o.Front + "\x00" + o.Back + "\x00" + o.SourceURL))
	return hex.EncodeToString(sum[:])
}

// Send exports one card. Unless force, a card already sent with the same
// text (and not marked stale there) is not sent again.
func Send(ctx context.Context, db *sql.DB, t Target, cardID string, force bool) (Sent, error) {
	o, err := LoadOptions(ctx, db)
	if err != nil {
		return Sent{}, err
	}
	out, err := load(ctx, db, cardID, o)
	if err != nil {
		return Sent{}, err
	}
	return send(ctx, db, t, out, force)
}

func send(ctx context.Context, db *sql.DB, t Target, out Out, force bool) (Sent, error) {
	hash := contentHash(out)
	prev, ok, err := readExport(ctx, db, out.CardID)
	if err != nil {
		return Sent{}, err
	}
	if ok && !force && prev.hash == hash && !prev.sentStale {
		return Sent{CardID: out.CardID, RemoteID: prev.remoteID, Unchanged: true}, nil
	}
	rc, err := postCard(ctx, t, out)
	if err != nil {
		recordError(ctx, db, out.CardID, err)
		return Sent{}, err
	}
	return Sent{CardID: out.CardID, RemoteID: rc.ID}, record(ctx, db, out, rc.ID, hash)
}

// record stores the export (confirmed card: stale off on both sides) and a card_exported learning event.
func record(ctx context.Context, db *sql.DB, out Out, remoteID, hash string) error {
	now := id.Now()
	if _, err := db.ExecContext(ctx, `INSERT INTO exports (card_id, target, remote_id, exported_at, stale, sent_stale, content_hash, last_error)
		VALUES (?, ?, ?, ?, 0, 0, ?, NULL)
		ON CONFLICT (card_id) DO UPDATE SET target = excluded.target, remote_id = excluded.remote_id, exported_at = excluded.exported_at,
			stale = 0, sent_stale = 0, content_hash = excluded.content_hash, last_error = NULL`,
		out.CardID, TargetPunisher, remoteID, now, hash); err != nil {
		return fmt.Errorf("record export: %w", err)
	}
	payload, err := json.Marshal(map[string]string{"target": TargetPunisher, "remoteId": remoteID, "externalId": out.ExternalID})
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO learning_events (workspace_id, kind, ref_id, payload_json, at)
		SELECT workspace_id, 'card_exported', id, ?, ? FROM cards WHERE id = ?`, string(payload), now, out.CardID)
	return err
}

// recordError keeps the last failure on an existing export row (a first send that fails leaves no row).
func recordError(ctx context.Context, db *sql.DB, cardID string, cause error) {
	if _, err := db.ExecContext(ctx, `UPDATE exports SET last_error = ? WHERE card_id = ?`, cause.Error(), cardID); err != nil {
		// 실패 기록 자체가 실패해도 원래 오류를 돌려주는 쪽이 중요하다 — 로그만 남긴다.
		log.Printf("export: record error of %s: %v", cardID, err)
	}
}

// ExportAll sends every eligible card that changed since its last export and
// pushes pending stale flags. One card failing does not stop the others.
func ExportAll(ctx context.Context, db *sql.DB, t Target) (Result, error) {
	o, err := LoadOptions(ctx, db)
	if err != nil {
		return Result{}, err
	}
	outs, err := Eligible(ctx, db, o)
	if err != nil {
		return Result{}, err
	}
	res := Result{Failed: []Failure{}}
	for _, out := range outs {
		s, err := send(ctx, db, t, out, false)
		switch {
		case err != nil:
			res.Failed = append(res.Failed, Failure{CardID: out.CardID, Error: err.Error()})
		case s.Unchanged:
			res.Unchanged++
		default:
			res.Sent++
		}
	}
	pending, err := pendingStale(ctx, db)
	if err != nil {
		return res, err
	}
	for _, cardID := range pending {
		if err := SyncStale(ctx, db, t, cardID); err != nil {
			res.Failed = append(res.Failed, Failure{CardID: cardID, Error: err.Error()})
			continue
		}
		res.StaleSynced++
	}
	return res, nil
}

func pendingStale(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT card_id FROM exports WHERE target = ? AND stale != sent_stale ORDER BY card_id`, TargetPunisher)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SyncStale PATCHes the card's wanted stale flag to punisher when it differs
// from the last one sent. A card deleted in punisher is recorded and not retried.
func SyncStale(ctx context.Context, db *sql.DB, t Target, cardID string) error {
	r, ok, err := readExport(ctx, db, cardID)
	if err != nil || !ok || r.stale == r.sentStale {
		return err
	}
	_, err = patchStale(ctx, t, ExternalID(cardID), r.stale)
	switch {
	case errors.Is(err, errRemoteMissing):
		_, err = db.ExecContext(ctx, `UPDATE exports SET sent_stale = ?, last_error = ? WHERE card_id = ?`, r.stale, err.Error(), cardID)
		return err
	case err != nil:
		recordError(ctx, db, cardID, err)
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE exports SET sent_stale = ?, last_error = NULL WHERE card_id = ?`, r.stale, cardID)
	return err
}

// cardStatusChanged (cards status hook): an exported card is stale whenever it
// is not confirmed; a change of that queues a StaleJobKind job in the same transaction.
func cardStatusChanged(ctx context.Context, tx *sql.Tx, cardID, _, to string) error {
	stale := to != cards.Confirmed
	res, err := tx.ExecContext(ctx, `UPDATE exports SET stale = ? WHERE card_id = ? AND target = ? AND stale != ?`, stale, cardID, TargetPunisher, stale)
	if err != nil {
		return fmt.Errorf("mark export stale: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	return enqueueStale(ctx, tx, cardID)
}

// staleInput is the input of a StaleJobKind job.
type staleInput struct {
	CardID string `json:"cardId"`
}

// enqueueStale adds a queued StaleJobKind job for the card unless one is
// already queued. It writes the jobs row in the caller's transaction (the
// runner's Enqueue uses its own connection); the runner picks it up on its next poll.
func enqueueStale(ctx context.Context, tx *sql.Tx, cardID string) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE kind = ? AND state = ? AND json_extract(input_json, '$.cardId') = ?`,
		StaleJobKind, jobs.Queued, cardID).Scan(&n); err != nil || n > 0 {
		return err
	}
	raw, err := json.Marshal(staleInput{CardID: cardID})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO jobs (id, kind, workspace_id, state, created_at, input_json)
		SELECT ?, ?, workspace_id, ?, ?, ? FROM cards WHERE id = ?`, id.New(), StaleJobKind, jobs.Queued, id.Now(), string(raw), cardID)
	return err
}

// StaleJob is the jobs handler of StaleJobKind. With no punisher address the
// flag stays pending (the next export run sends it); a failed PATCH is an
// error, so the runner retries it (jobs.MaxAttempts).
func StaleJob(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
	var in staleInput
	if err := json.Unmarshal(job.Input, &in); err != nil {
		return nil, fmt.Errorf("export stale job input: %w", err)
	}
	if in.CardID == "" {
		return nil, errors.New("export stale job needs cardId")
	}
	t, err := ResolveTarget(ctx, db)
	if errors.Is(err, ErrNoTarget) {
		return map[string]any{"cardId": in.CardID, "skipped": "no punisher address"}, nil
	}
	if err != nil {
		return nil, err
	}
	if err := SyncStale(ctx, db, t, in.CardID); err != nil {
		return nil, err
	}
	return map[string]any{"cardId": in.CardID}, nil
}
