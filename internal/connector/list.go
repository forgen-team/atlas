package connector

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/forgen-team/atlas/internal/i18n"
)

// Listed is a source as the sources screen shows it: every kind, with its
// status. Git rows also carry path/origin from their config; their lastOkAt
// is the last finished snapshot (git sources do not set last_ok_at).
type Listed struct {
	ID          string          `json:"id"`
	WorkspaceID string          `json:"workspaceId"`
	Kind        string          `json:"kind"`
	Name        string          `json:"name"`
	Enabled     bool            `json:"enabled"`
	Path        string          `json:"path,omitempty"`
	Origin      string          `json:"origin,omitempty"`
	Base        string          `json:"base,omitempty"` // git: the base branch (변경 기록)
	Config      json.RawMessage `json:"config"`
	Cursor      *string         `json:"cursor"`
	LastOkAt    *string         `json:"lastOkAt"`
	LastError   *string         `json:"lastError"`
}

// ListAll returns every source ordered by kind then id. Config is returned
// as stored: it never holds secrets (those live in credentials).
func ListAll(ctx context.Context, db *sql.DB) ([]Listed, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT s.id, s.workspace_id, s.kind, s.name, s.enabled, s.config_json, s.cursor,
		       COALESCE(s.last_ok_at, (SELECT MAX(taken_at) FROM snapshots p WHERE p.source_id = s.id AND p.status = 'done')),
		       s.last_error
		FROM sources s ORDER BY s.kind, s.rowid`) // rowid = insertion order (ids made in the same millisecond do not sort)
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	defer rows.Close()
	out := []Listed{}
	for rows.Next() {
		var l Listed
		var cfg string
		var cursor, okAt, lastErr sql.NullString
		if err := rows.Scan(&l.ID, &l.WorkspaceID, &l.Kind, &l.Name, &l.Enabled, &cfg, &cursor, &okAt, &lastErr); err != nil {
			return nil, err
		}
		l.Config = json.RawMessage(cfg)
		l.Cursor, l.LastOkAt, l.LastError = ptr(cursor), ptr(okAt), ptr(lastErr)
		if l.LastError != nil { // saved text (maybe by an older version, in Korean) in the server language
			shown := i18n.Stored(*l.LastError)
			l.LastError = &shown
		}
		if l.Kind == "git" {
			var c struct{ Path, Origin, Base string }
			if err := json.Unmarshal(l.Config, &c); err != nil {
				return nil, fmt.Errorf("source %s config: %w", l.ID, err)
			}
			l.Path, l.Origin, l.Base = c.Path, c.Origin, c.Base
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func ptr(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	return &s.String
}
