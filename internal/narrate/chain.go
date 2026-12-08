package narrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
)

// Chain limits for L3 [추정].
const (
	MaxChainQuote    = 1500 // runes of one item's text in the pack
	maxPRComments    = 8
	maxIssueComments = 4
	maxMentions      = 3
)

// evidence kinds of raw item kinds.
var itemEvidenceKind = map[string]string{"pr": evidence.KindPR, "pr_comment": evidence.KindPRComment, "issue": evidence.KindIssue,
	"issue_comment": evidence.KindIssueComment, "slack_msg": evidence.KindSlackThread, "doc": evidence.KindDocSection}

// itemQuery selects raw items of a chain (a WHERE clause and its arguments).
type itemQuery struct {
	q    string
	args []any
}

// chain is the PR's link chain as unsaved evidence (saved only when cited):
// the PR, its comments, linked issues with comments, the merge commit, and
// Slack threads / documents that name an issue key.
func chain(ctx context.Context, db *sql.DB, prID string) ([]evidence.Evidence, error) {
	var src, ext string
	if err := db.QueryRowContext(ctx, `SELECT source_id, external_id FROM raw_items WHERE id = ?`, prID).Scan(&src, &ext); err != nil {
		return nil, fmt.Errorf("PR %s: %w", prID, err)
	}
	keys, err := strings1(ctx, db, `SELECT to_id FROM links WHERE from_kind = 'pr' AND from_id = ? AND to_kind = 'issue_key' ORDER BY to_id`, prID)
	if err != nil {
		return nil, err
	}
	queries := []itemQuery{
		{`id = ?`, []any{prID}},
		{`kind = 'pr_comment' AND source_id = ? AND parent_external_id = ? ORDER BY created_at, id LIMIT ` + strconv.Itoa(maxPRComments), []any{src, ext}},
	}
	for _, k := range keys {
		queries = append(queries,
			itemQuery{`kind = 'issue' AND external_id = ?`, []any{k}},
			itemQuery{`kind = 'issue_comment' AND parent_external_id = ? ORDER BY created_at, id LIMIT ` + strconv.Itoa(maxIssueComments), []any{k}},
			itemQuery{`kind IN ('slack_msg','doc') AND instr(body, ?) > 0 ORDER BY created_at, id LIMIT ` + strconv.Itoa(maxMentions), []any{k}})
	}
	var out []evidence.Evidence
	for _, q := range queries {
		evs, err := itemEvidence(ctx, db, q.q, q.args...)
		if err != nil {
			return nil, err
		}
		out = append(out, evs...)
	}
	commits, err := mergeCommits(ctx, db, prID)
	if err != nil {
		return nil, err
	}
	out = append(out, commits...)
	if len(out) > MaxEvidence {
		out = out[:MaxEvidence]
	}
	return out, nil
}

// itemEvidence builds quote evidence of the raw items matching where.
func itemEvidence(ctx context.Context, db *sql.DB, where string, args ...any) ([]evidence.Evidence, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, source_id, kind, external_id, COALESCE(url,''), COALESCE(NULLIF(version,''), NULLIF(updated_at,''), body_hash),
		COALESCE(title,''), body, COALESCE(created_at,'') FROM raw_items WHERE `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("chain items: %w", err)
	}
	defer rows.Close()
	var out []evidence.Evidence
	for rows.Next() {
		var it evidence.Item
		var at string
		if err := rows.Scan(&it.ID, &it.SourceID, &it.Kind, &it.ExternalID, &it.URL, &it.Version, &it.Title, &it.Body, &at); err != nil {
			return nil, err
		}
		out = append(out, quoteItem(it, at))
	}
	return out, rows.Err()
}

// quoteItem is the evidence of a raw item: its body (or title) cut to
// MaxChainQuote runes, which stays a substring of the item.
func quoteItem(it evidence.Item, at string) evidence.Evidence {
	text := strings.TrimSpace(it.Body)
	if text == "" {
		text = it.Title
	}
	kind := itemEvidenceKind[it.Kind]
	if kind == "" {
		kind = evidence.KindDocSection
	}
	loc := evidence.Locator{ItemID: it.ID, URL: it.URL, DocVersion: it.Version}
	switch kind {
	case evidence.KindIssue, evidence.KindIssueComment:
		loc.IssueKey = it.ExternalID
	case evidence.KindPR:
		if n, err := strconv.Atoi(it.ExternalID); err == nil {
			loc.PRNumber = n
		}
		loc.DocID = it.ExternalID
	default:
		loc.DocID = it.ExternalID
	}
	return evidence.Evidence{Kind: kind, SourceID: it.SourceID, Locator: loc, Quote: clip(text, MaxChainQuote),
		Anchor: evidence.Anchor{ContentVersion: it.Version}, DerivedFrom: "text", State: evidence.StateLive, CapturedAt: at}
}

// mergeCommits are the PR's merged_as commits as commit evidence (message).
func mergeCommits(ctx context.Context, db *sql.DB, prID string) ([]evidence.Evidence, error) {
	ids, err := strings1(ctx, db, `SELECT to_id FROM links WHERE from_kind = 'pr' AND from_id = ? AND to_kind = 'commit' ORDER BY to_id`, prID)
	if err != nil {
		return nil, err
	}
	var out []evidence.Evidence
	for _, cid := range ids {
		src, sha, ok := strings.Cut(cid, ":")
		if !ok {
			continue
		}
		var msg, at string
		err := db.QueryRowContext(ctx, `SELECT message, authored_at FROM commits WHERE source_id = ? AND sha = ?`, src, sha).Scan(&msg, &at)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("commit %s: %w", cid, err)
		}
		out = append(out, evidence.Evidence{Kind: evidence.KindCommit, SourceID: src, Locator: evidence.Locator{Commit: sha},
			Quote: clip(strings.TrimSpace(msg), MaxChainQuote), Anchor: evidence.Anchor{ContentVersion: sha}, DerivedFrom: "history",
			State: evidence.StateLive, CapturedAt: at})
	}
	return out, nil
}

// strings1 reads one text column.
func strings1(ctx context.Context, db *sql.DB, q string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, q, args...)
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
