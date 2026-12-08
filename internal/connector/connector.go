// Package connector holds what every external source shares (DESIGN §5.2):
// the Connector interface, the registry of kinds, the raw_items upsert (masked
// at collection time, §8.2) and the "pull" job that runs a connector once.
// Connectors are read-only: they never call write APIs.
package connector

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/redact"
)

// Source is a row of `sources` as a connector sees it.
type Source struct {
	ID, WorkspaceID, Kind, Name string
	Config                      json.RawMessage
	CredentialID                string
	Cursor                      string
}

// Scope is what a test connection could see (shown on the sources screen).
type Scope struct {
	Account  string   `json:"account"`
	Granted  []string `json:"granted,omitempty"`  // scopes the token really has
	Warnings []string `json:"warnings,omitempty"` // e.g. write scope present
	Items    int      `json:"items"`              // projects / channels / repos visible
}

// Item is one collected thing before masking.
type Item struct {
	Kind             string // pr, pr_comment, issue, issue_comment, doc, slack_msg ...
	ExternalID       string
	ParentExternalID string
	URL, Author      string
	CreatedAt        string
	UpdatedAt        string
	Version          string
	Title, Body      string
	Meta             map[string]any
}

// Batch is one page of a pull. Done means the cursor reached "now".
type Batch struct {
	Items []Item
	Done  bool
}

// Connector pulls one source incrementally. Pull is called repeatedly with
// the cursor it returned last time until Batch.Done.
type Connector interface {
	Test(ctx context.Context) (Scope, error)
	Pull(ctx context.Context, cursor string) (Batch, string, error)
}

// Factory builds a connector for a source with its resolved secret.
type Factory func(src Source, secret string) (Connector, error)

var (
	mu        sync.RWMutex
	factories = map[string]Factory{}
)

// Register makes a kind available; connector packages call it from init.
func Register(kind string, f Factory) {
	mu.Lock()
	defer mu.Unlock()
	factories[kind] = f
}

// Kinds lists registered kinds (sorted).
func Kinds() []string {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]string, 0, len(factories))
	for k := range factories {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// New builds the connector for src.
func New(src Source, secret string) (Connector, error) {
	mu.RLock()
	f, ok := factories[src.Kind]
	mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("connector: unknown kind %q", src.Kind)
	}
	return f(src, secret)
}

// ErrNotFound is returned when the source id does not exist.
var ErrNotFound = errors.New("connector: source not found")

// LoadSource reads one source row.
func LoadSource(ctx context.Context, db *sql.DB, sourceID string) (Source, error) {
	var s Source
	var cfg string
	var cred, cursor sql.NullString
	err := db.QueryRowContext(ctx,
		`SELECT id, workspace_id, kind, name, config_json, credential_id, cursor FROM sources WHERE id = ?`, sourceID).
		Scan(&s.ID, &s.WorkspaceID, &s.Kind, &s.Name, &cfg, &cred, &cursor)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, err
	}
	s.Config, s.CredentialID, s.Cursor = json.RawMessage(cfg), cred.String, cursor.String
	return s, nil
}

// AddSource inserts a non-git source (git has its own Register).
func AddSource(ctx context.Context, db *sql.DB, wsID, kind, name string, config any, credentialID string) (Source, error) {
	cfg, err := json.Marshal(config)
	if err != nil {
		return Source{}, err
	}
	s := Source{ID: id.New(), WorkspaceID: wsID, Kind: kind, Name: name, Config: cfg, CredentialID: credentialID}
	var cred any
	if credentialID != "" {
		cred = credentialID
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO sources (id, workspace_id, kind, name, config_json, credential_id) VALUES (?, ?, ?, ?, ?, ?)`,
		s.ID, wsID, kind, name, string(cfg), cred)
	return s, err
}

// SetEnabled turns a source on or off. Off keeps everything it collected;
// sync and pulls skip it.
func SetEnabled(ctx context.Context, db *sql.DB, sourceID string, on bool) error {
	res, err := db.ExecContext(ctx, `UPDATE sources SET enabled = ? WHERE id = ?`, on, sourceID)
	if err != nil {
		return fmt.Errorf("source %s enabled: %w", sourceID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetConfig replaces the config of a non-git source (the cursor stays).
func SetConfig(ctx context.Context, db *sql.DB, sourceID string, config json.RawMessage) error {
	if !json.Valid(config) {
		return errors.New("config is not valid JSON")
	}
	res, err := db.ExecContext(ctx, `UPDATE sources SET config_json = ? WHERE id = ? AND kind <> 'git'`, string(config), sourceID)
	if err != nil {
		return fmt.Errorf("source %s config: %w", sourceID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpsertResult counts what Upsert did.
type UpsertResult struct{ Inserted, Updated, Unchanged, Redactions int }

// Upsert masks and stores items (unique by source, kind, external id) and
// keeps raw_items_fts in step. Unchanged bodies are skipped (idempotent).
func Upsert(ctx context.Context, db *sql.DB, sourceID string, items []Item) (UpsertResult, error) {
	var res UpsertResult
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	for _, it := range items {
		if err := upsertOne(ctx, tx, sourceID, it, &res); err != nil {
			return res, fmt.Errorf("upsert %s/%s: %w", it.Kind, it.ExternalID, err)
		}
	}
	return res, tx.Commit()
}

func upsertOne(ctx context.Context, tx *sql.Tx, sourceID string, it Item, res *UpsertResult) error {
	title, n1, _ := redact.Text(it.Title)
	body, n2, _ := redact.Text(it.Body)
	meta, err := json.Marshal(orEmpty(it.Meta))
	if err != nil {
		return err
	}
	// meta is part of the hash so a status/assignee change alone still updates the row.
	sum := sha256.Sum256([]byte(title + "\x00" + body + "\x00" + string(meta)))
	hash := hex.EncodeToString(sum[:])
	res.Redactions += n1 + n2

	var rowid int64
	var oldTitle sql.NullString
	var oldBody, oldHash string
	err = tx.QueryRowContext(ctx, `SELECT rowid, title, body, body_hash FROM raw_items WHERE source_id=? AND kind=? AND external_id=?`,
		sourceID, it.Kind, it.ExternalID).Scan(&rowid, &oldTitle, &oldBody, &oldHash)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		r, err := tx.ExecContext(ctx, `INSERT INTO raw_items (id, source_id, kind, external_id, parent_external_id, url, author,
			created_at, updated_at, version, title, body, meta_json, body_hash, redaction_count)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id.New(), sourceID, it.Kind, it.ExternalID, nullable(it.ParentExternalID), nullable(it.URL), nullable(it.Author),
			nullable(it.CreatedAt), nullable(it.UpdatedAt), nullable(it.Version), title, body, string(meta), hash, n1+n2)
		if err != nil {
			return err
		}
		if rowid, err = r.LastInsertId(); err != nil {
			return err
		}
		res.Inserted++
	case err != nil:
		return err
	case oldHash == hash:
		res.Unchanged++
		return nil
	default:
		if _, err := tx.ExecContext(ctx, `INSERT INTO raw_items_fts (raw_items_fts, rowid, title, body) VALUES ('delete', ?, ?, ?)`,
			rowid, oldTitle.String, oldBody); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE raw_items SET parent_external_id=?, url=?, author=?, created_at=?, updated_at=?,
			version=?, title=?, body=?, meta_json=?, body_hash=?, redaction_count=? WHERE rowid=?`,
			nullable(it.ParentExternalID), nullable(it.URL), nullable(it.Author), nullable(it.CreatedAt), nullable(it.UpdatedAt),
			nullable(it.Version), title, body, string(meta), hash, n1+n2, rowid); err != nil {
			return err
		}
		res.Updated++
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO raw_items_fts (rowid, title, body) VALUES (?, ?, ?)`, rowid, title, body)
	return err
}

func orEmpty(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
