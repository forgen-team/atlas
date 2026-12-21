package verify

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
)

// Location reasons of step 2.
const (
	ReasonOrphaned    = "orphaned"
	ReasonNoSnapshot  = "no_snapshot"
	ReasonFileMissing = "file_missing"
	ReasonLineRange   = "line_range"
	ReasonItemMissing = "item_missing"
	ReasonPRMissing   = "pr_missing"
	ReasonIssueMiss   = "issue_missing"
	ReasonDocMissing  = "doc_missing"
	ReasonCommitMiss  = "commit_missing"
)

// locator re-checks evidence locations in the database (step 2), once per
// evidence id within a Check.
type locator struct {
	db   evidence.DB
	seen map[string]string // evidence id → reason ("" = present)
}

func (l *locator) check(ctx context.Context, ev evidence.Evidence) (string, error) {
	if r, ok := l.seen[ev.ID]; ok && ev.ID != "" {
		return r, nil
	}
	r, err := Locate(ctx, l.db, ev)
	if err != nil {
		return "", err
	}
	l.seen[ev.ID] = r
	return r, nil
}

// Locate reports why ev's location is no longer in the database, or "" when
// it is: code lines must lie inside the file of their snapshot; a raw item,
// PR number, issue key, document id or commit must be stored. Metric and
// human evidence have no location to check.
func Locate(ctx context.Context, db evidence.DB, ev evidence.Evidence) (string, error) {
	if ev.State == evidence.StateOrphaned {
		return ReasonOrphaned, nil
	}
	l := ev.Locator
	switch {
	case ev.Kind == evidence.KindCodeSpan:
		return locateCode(ctx, db, l)
	case l.ItemID != "":
		return exists(ctx, db, ReasonItemMissing, `SELECT 1 FROM raw_items WHERE id = ?`, l.ItemID)
	case l.PRNumber > 0:
		return exists(ctx, db, ReasonPRMissing, `SELECT 1 FROM raw_items WHERE kind = 'pr' AND external_id = ?`, strconv.Itoa(l.PRNumber))
	case l.IssueKey != "":
		return exists(ctx, db, ReasonIssueMiss, `SELECT 1 FROM raw_items WHERE kind = 'issue' AND external_id = ?`, l.IssueKey)
	case l.DocID != "":
		return exists(ctx, db, ReasonDocMissing, `SELECT 1 FROM raw_items WHERE external_id = ?`, l.DocID)
	case ev.Kind == evidence.KindCommit:
		sha := l.Commit
		if sha == "" {
			sha = ev.Anchor.ContentVersion
		}
		if len(sha) < 7 {
			return ReasonCommitMiss, nil
		}
		return exists(ctx, db, ReasonCommitMiss, `SELECT 1 FROM commits WHERE sha LIKE ? || '%'`, sha)
	}
	return "", nil
}

func locateCode(ctx context.Context, db evidence.DB, l evidence.Locator) (string, error) {
	if l.SnapshotID == "" || l.Path == "" {
		return ReasonNoSnapshot, nil
	}
	content, err := evidence.FileContent(ctx, db, l.SnapshotID, l.Path)
	if errors.Is(err, evidence.ErrNotFound) {
		return ReasonFileMissing, nil
	}
	if err != nil {
		return "", err
	}
	if _, ok := evidence.Lines(content, l.StartLine, l.EndLine); !ok {
		return ReasonLineRange, nil
	}
	return "", nil
}

func exists(ctx context.Context, db evidence.DB, reason, q string, arg any) (string, error) {
	var one int
	err := db.QueryRowContext(ctx, q+` LIMIT 1`, arg).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return reason, nil
	}
	if err != nil {
		return "", fmt.Errorf("verify: locate: %w", err)
	}
	return "", nil
}

// enclosingNames are the names of the symbols (function, method, class) a
// code span lies inside, innermost first: a span cut out of a long function
// ("receipts.ts:71-803") is still that function's code though its own lines
// no longer hold the name. Other evidence has none.
func enclosingNames(ctx context.Context, db evidence.DB, ev evidence.Evidence) (string, error) {
	l := ev.Locator
	if ev.Kind != evidence.KindCodeSpan || l.SnapshotID == "" || l.Path == "" || l.StartLine <= 0 {
		return "", nil
	}
	end := l.EndLine
	if end < l.StartLine {
		end = l.StartLine
	}
	rows, err := db.QueryContext(ctx, `SELECT s.name FROM symbols s JOIN files f ON f.id = s.file_id
		WHERE f.snapshot_id = ? AND f.path = ? AND s.start_line <= ? AND s.end_line >= ?
		ORDER BY s.end_line - s.start_line LIMIT 4`, l.SnapshotID, l.Path, l.StartLine, end)
	if err != nil {
		return "", fmt.Errorf("verify: enclosing: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return "", fmt.Errorf("verify: enclosing: %w", err)
		}
		out = append(out, name)
	}
	return strings.Join(out, "\n"), rows.Err()
}
