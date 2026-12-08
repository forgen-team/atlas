// Package evidence stores evidence (design §4.2: what a claim rests on, with
// a locator people can open and an anchor for change detection), computes
// anchor span hashes over normalized code tokens, checks a claim's literals
// against evidence quotes (§6.4 step 3) and grades claims (§4.4).
package evidence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/id"
)

// Evidence kinds (design §4.2).
const (
	KindCodeSpan     = "code_span"
	KindCommit       = "commit"
	KindPR           = "pr"
	KindPRComment    = "pr_comment"
	KindIssue        = "issue"
	KindIssueComment = "issue_comment"
	KindDocSection   = "doc_section"
	KindSlackThread  = "slack_thread"
	KindMetric       = "metric"
	KindHuman        = "human"
)

// Anchor states (evidence.state): live = unchanged, moved = same content at
// a new place, changed = content differs, orphaned = gone.
const (
	StateLive     = "live"
	StateMoved    = "moved"
	StateChanged  = "changed"
	StateOrphaned = "orphaned"
)

// ErrNotFound is returned when an evidence row, file or item does not exist.
var ErrNotFound = errors.New("not found")

// Locator is where a person can open the evidence.
type Locator struct {
	Repo      string `json:"repo,omitempty"`
	Path      string `json:"path,omitempty"`
	StartLine int    `json:"startLine,omitempty"`
	EndLine   int    `json:"endLine,omitempty"`
	Commit    string `json:"commit,omitempty"`
	Symbol    string `json:"symbol,omitempty"`
	// SnapshotID is the code snapshot the lines refer to.
	SnapshotID string `json:"snapshotId,omitempty"`
	// SymbolStart is the symbol's first line in that snapshot, so a span
	// inside a symbol keeps its offset when the symbol moves.
	SymbolStart int    `json:"symbolStart,omitempty"`
	PRNumber    int    `json:"prNumber,omitempty"`
	IssueKey    string `json:"issueKey,omitempty"`
	DocID       string `json:"docId,omitempty"`
	DocVersion  string `json:"docVersion,omitempty"`
	Heading     string `json:"heading,omitempty"`
	Channel     string `json:"channel,omitempty"`
	ThreadTs    string `json:"threadTs,omitempty"`
	URL         string `json:"url,omitempty"`
	// ItemID is the raw_items row of document / ticket / PR evidence.
	ItemID string `json:"itemId,omitempty"`
}

// Anchor detects change (design §4.5).
type Anchor struct {
	SpanHash       string `json:"spanHash,omitempty"`
	SymbolPath     string `json:"symbolPath,omitempty"`
	ContentVersion string `json:"contentVersion"` // commit sha / document version / issue updated
}

// Evidence is one evidence row.
type Evidence struct {
	ID          string  `json:"id"`
	WorkspaceID string  `json:"workspaceId"`
	Kind        string  `json:"kind"`
	SourceID    string  `json:"sourceId,omitempty"`
	Locator     Locator `json:"locator"`
	Quote       string  `json:"quote"`
	Anchor      Anchor  `json:"anchor"`
	DerivedFrom string  `json:"derivedFrom"` // static | history | text | human
	CapturedAt  string  `json:"capturedAt"`
	State       string  `json:"state"`
}

// DB is what the functions here need: *sql.DB or *sql.Tx.
type DB interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Save inserts ev, filling ID, CapturedAt and State when empty.
func Save(ctx context.Context, db DB, ev *Evidence) error {
	if ev.Kind == "" || ev.Anchor.ContentVersion == "" {
		return errors.New("evidence needs kind and anchor.contentVersion")
	}
	if ev.ID == "" {
		ev.ID = id.New()
	}
	if ev.CapturedAt == "" {
		ev.CapturedAt = id.Now()
	}
	if ev.State == "" {
		ev.State = StateLive
	}
	if ev.DerivedFrom == "" {
		ev.DerivedFrom = "static"
	}
	loc, err := json.Marshal(ev.Locator)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO evidence (id, workspace_id, kind, source_id, locator_json, quote, span_hash, symbol_path,
		content_version, derived_from, captured_at, state) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.ID, ev.WorkspaceID, ev.Kind, nullable(ev.SourceID), string(loc), ev.Quote, nullable(ev.Anchor.SpanHash),
		nullable(ev.Anchor.SymbolPath), ev.Anchor.ContentVersion, ev.DerivedFrom, ev.CapturedAt, ev.State)
	if err != nil {
		return fmt.Errorf("insert evidence: %w", err)
	}
	return nil
}

// UpdateAnchor rewrites the locator, quote, anchor and state of ev (re-anchoring).
func UpdateAnchor(ctx context.Context, db DB, ev Evidence) error {
	loc, err := json.Marshal(ev.Locator)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE evidence SET locator_json = ?, quote = ?, span_hash = ?, symbol_path = ?, content_version = ?, state = ?
		WHERE id = ?`, string(loc), ev.Quote, nullable(ev.Anchor.SpanHash), nullable(ev.Anchor.SymbolPath), ev.Anchor.ContentVersion, ev.State, ev.ID)
	if err != nil {
		return fmt.Errorf("update evidence %s: %w", ev.ID, err)
	}
	return nil
}

const columns = `id, workspace_id, kind, COALESCE(source_id,''), locator_json, quote, COALESCE(span_hash,''), COALESCE(symbol_path,''),
	content_version, derived_from, captured_at, state`

func scan(row interface{ Scan(...any) error }) (Evidence, error) {
	var ev Evidence
	var loc string
	if err := row.Scan(&ev.ID, &ev.WorkspaceID, &ev.Kind, &ev.SourceID, &loc, &ev.Quote, &ev.Anchor.SpanHash, &ev.Anchor.SymbolPath,
		&ev.Anchor.ContentVersion, &ev.DerivedFrom, &ev.CapturedAt, &ev.State); err != nil {
		return Evidence{}, err
	}
	if err := json.Unmarshal([]byte(loc), &ev.Locator); err != nil {
		return Evidence{}, fmt.Errorf("evidence %s locator: %w", ev.ID, err)
	}
	return ev, nil
}

// Get reads one evidence row.
func Get(ctx context.Context, db DB, evidenceID string) (Evidence, error) {
	ev, err := scan(db.QueryRowContext(ctx, `SELECT `+columns+` FROM evidence WHERE id = ?`, evidenceID))
	if errors.Is(err, sql.ErrNoRows) {
		return Evidence{}, fmt.Errorf("evidence %s: %w", evidenceID, ErrNotFound)
	}
	return ev, err
}

// Query returns the evidence rows matching where (a SQL condition on the
// evidence table, e.g. "kind = ? AND source_id = ?"), oldest first.
func Query(ctx context.Context, db DB, where string, args ...any) ([]Evidence, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+columns+` FROM evidence WHERE `+where+` ORDER BY captured_at, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("query evidence: %w", err)
	}
	defer rows.Close()
	out := []Evidence{}
	for rows.Next() {
		ev, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Lines returns lines start..end (1-based, inclusive) of src without the
// trailing newline; ok is false when the range is outside the text.
func Lines(src string, start, end int) (string, bool) {
	all := strings.Split(strings.TrimSuffix(src, "\n"), "\n")
	if start < 1 || end < start || end > len(all) {
		return "", false
	}
	return strings.Join(all[start-1:end], "\n"), true
}
