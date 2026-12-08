// Package codeview keeps the code targets a person opened (이어 보기의
// "최근 본 코드", atlas.md §3-1): one row per target, the newest first, at
// most Max rows. It is the standalone app's record — the Witems app never
// writes it (the screen does not send it and the server refuses the path).
package codeview

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Max is how many targets are kept; older ones are deleted on each record.
const Max = 50

// Kinds are the target kinds that are recorded (change targets come back
// through the impact run list instead).
var Kinds = map[string]bool{"system": true, "area": true, "component": true, "entry": true, "file": true}

// ErrInvalid is returned for an unknown kind or an empty id or name.
var ErrInvalid = errors.New("codeview: kind must be system|area|component|entry|file and id, name must not be empty")

// View is one recorded target.
type View struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	ViewedAt string `json:"viewedAt"`
}

const (
	maxID   = 1000
	maxName = 200
)

// Record stores that the target was opened at now: a new row, or the name and
// time of the same target updated. Rows past Max (oldest first) are deleted.
func Record(ctx context.Context, db *sql.DB, kind, id, name string, now time.Time) error {
	id, name = strings.TrimSpace(id), strings.Join(strings.Fields(name), " ")
	if !Kinds[kind] || id == "" || name == "" || len(id) > maxID {
		return ErrInvalid
	}
	if r := []rune(name); len(r) > maxName {
		name = string(r[:maxName])
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	at := now.UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `INSERT INTO code_views (kind, target_id, name, viewed_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (kind, target_id) DO UPDATE SET name = excluded.name, viewed_at = excluded.viewed_at`, kind, id, name, at); err != nil {
		return fmt.Errorf("record code view: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM code_views WHERE rowid NOT IN
		(SELECT rowid FROM code_views ORDER BY viewed_at DESC, rowid DESC LIMIT ?)`, Max); err != nil {
		return fmt.Errorf("prune code views: %w", err)
	}
	return tx.Commit()
}

// List returns the n latest targets, newest first.
func List(ctx context.Context, db *sql.DB, n int) ([]View, error) {
	rows, err := db.QueryContext(ctx, `SELECT kind, target_id, name, viewed_at FROM code_views ORDER BY viewed_at DESC, rowid DESC LIMIT ?`, n)
	if err != nil {
		return nil, fmt.Errorf("list code views: %w", err)
	}
	defer rows.Close()
	out := []View{}
	for rows.Next() {
		var v View
		if err := rows.Scan(&v.Kind, &v.ID, &v.Name, &v.ViewedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
