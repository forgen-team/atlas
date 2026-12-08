package evidence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Snapshot is the part of a snapshots row evidence needs.
type Snapshot struct {
	ID, SourceID, SourceName, Commit, TakenAt string
}

// GetSnapshot reads a snapshot with its source name.
func GetSnapshot(ctx context.Context, db DB, snapshotID string) (Snapshot, error) {
	s := Snapshot{ID: snapshotID}
	err := db.QueryRowContext(ctx, `SELECT s.source_id, src.name, s.commit_sha, s.taken_at FROM snapshots s JOIN sources src ON src.id = s.source_id
		WHERE s.id = ?`, snapshotID).Scan(&s.SourceID, &s.SourceName, &s.Commit, &s.TakenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{}, fmt.Errorf("snapshot %s: %w", snapshotID, ErrNotFound)
	}
	return s, err
}

// FileContent returns the stored (masked) content of path in the snapshot.
// Excluded files have no content and count as missing.
func FileContent(ctx context.Context, db DB, snapshotID, path string) (string, error) {
	var content string
	err := db.QueryRowContext(ctx, `SELECT b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.snapshot_id = ? AND f.path = ? AND f.excluded_reason IS NULL`, snapshotID, path).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("file %s in snapshot %s: %w", path, snapshotID, ErrNotFound)
	}
	return content, err
}

// Symbol is a symbols row located in a snapshot.
type Symbol struct {
	Path       string // file path
	SymbolPath string
	StartLine  int
	EndLine    int
}

// FindSymbol finds symbolPath in the snapshot (ErrNotFound when absent).
func FindSymbol(ctx context.Context, db DB, snapshotID, symbolPath string) (Symbol, error) {
	s := Symbol{SymbolPath: symbolPath}
	err := db.QueryRowContext(ctx, `SELECT f.path, COALESCE(y.start_line,0), COALESCE(y.end_line,0) FROM symbols y JOIN files f ON f.id = y.file_id
		WHERE f.snapshot_id = ? AND y.symbol_path = ? ORDER BY y.id LIMIT 1`, snapshotID, symbolPath).Scan(&s.Path, &s.StartLine, &s.EndLine)
	if errors.Is(err, sql.ErrNoRows) {
		return Symbol{}, fmt.Errorf("symbol %s in snapshot %s: %w", symbolPath, snapshotID, ErrNotFound)
	}
	return s, err
}

// SymbolAt returns the innermost symbol of path covering line (ErrNotFound when none).
func SymbolAt(ctx context.Context, db DB, snapshotID, path string, line int) (Symbol, error) {
	s := Symbol{Path: path}
	err := db.QueryRowContext(ctx, `SELECT y.symbol_path, y.start_line, y.end_line FROM symbols y JOIN files f ON f.id = y.file_id
		WHERE f.snapshot_id = ? AND f.path = ? AND y.start_line <= ? AND y.end_line >= ?
		ORDER BY y.end_line - y.start_line, y.id LIMIT 1`, snapshotID, path, line, line).Scan(&s.SymbolPath, &s.StartLine, &s.EndLine)
	if errors.Is(err, sql.ErrNoRows) {
		return Symbol{}, fmt.Errorf("symbol at %s:%d: %w", path, line, ErrNotFound)
	}
	return s, err
}

// CodeSpan builds (does not save) code_span evidence for lines start..end of
// path in the snapshot: the quote is those lines of the masked blob, the
// anchor is their span hash and the snapshot's commit. symbolPath (optional)
// must exist in the snapshot's symbols.
func CodeSpan(ctx context.Context, db DB, workspaceID, snapshotID, path string, start, end int, symbolPath string) (Evidence, error) {
	snap, err := GetSnapshot(ctx, db, snapshotID)
	if err != nil {
		return Evidence{}, err
	}
	content, err := FileContent(ctx, db, snapshotID, path)
	if err != nil {
		return Evidence{}, err
	}
	quote, ok := Lines(content, start, end)
	if !ok {
		return Evidence{}, fmt.Errorf("lines %d-%d outside %s", start, end, path)
	}
	loc := Locator{Repo: snap.SourceName, Path: path, StartLine: start, EndLine: end, Commit: snap.Commit, SnapshotID: snapshotID}
	if symbolPath != "" {
		sym, err := FindSymbol(ctx, db, snapshotID, symbolPath)
		if err != nil {
			return Evidence{}, err
		}
		loc.Symbol, loc.SymbolStart = symbolPath, sym.StartLine
	}
	return Evidence{
		WorkspaceID: workspaceID, Kind: KindCodeSpan, SourceID: snap.SourceID, Locator: loc, Quote: quote,
		Anchor:      Anchor{SpanHash: SpanHash(content, start, end), SymbolPath: symbolPath, ContentVersion: snap.Commit},
		DerivedFrom: "static", State: StateLive,
	}, nil
}

// Item is the part of a raw_items row evidence needs.
type Item struct {
	ID, SourceID, Kind, ExternalID, URL, Version, Title, Body string
}

// GetItem reads a raw item; Version is its content version (version, else
// updated_at, else body hash).
func GetItem(ctx context.Context, db DB, itemID string) (Item, error) {
	it := Item{ID: itemID}
	err := db.QueryRowContext(ctx, `SELECT source_id, kind, external_id, COALESCE(url,''), COALESCE(NULLIF(version,''), NULLIF(updated_at,''), body_hash),
		COALESCE(title,''), body FROM raw_items WHERE id = ?`, itemID).Scan(&it.SourceID, &it.Kind, &it.ExternalID, &it.URL, &it.Version, &it.Title, &it.Body)
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, fmt.Errorf("item %s: %w", itemID, ErrNotFound)
	}
	return it, err
}

// QuoteIn reports whether quote occurs in text with whitespace collapsed.
func QuoteIn(text, quote string) bool {
	q := collapse(quote)
	return q != "" && strings.Contains(collapse(text), q)
}

// ItemQuote builds (does not save) document / ticket / PR evidence quoting
// a raw item. The quote must occur in the item's title or body.
func ItemQuote(ctx context.Context, db DB, workspaceID, itemID, kind, quote string) (Evidence, error) {
	it, err := GetItem(ctx, db, itemID)
	if err != nil {
		return Evidence{}, err
	}
	if !QuoteIn(it.Title+"\n"+it.Body, quote) {
		return Evidence{}, fmt.Errorf("quote not found in item %s", itemID)
	}
	loc := Locator{ItemID: it.ID, URL: it.URL, DocVersion: it.Version}
	switch kind {
	case KindIssue, KindIssueComment:
		loc.IssueKey = it.ExternalID
	default:
		loc.DocID = it.ExternalID
	}
	return Evidence{
		WorkspaceID: workspaceID, Kind: kind, SourceID: it.SourceID, Locator: loc, Quote: quote,
		Anchor: Anchor{ContentVersion: it.Version}, DerivedFrom: "text", State: StateLive,
	}, nil
}
