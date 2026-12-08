package cards

import (
	"context"
	"fmt"

	"github.com/forgen-team/atlas/internal/evidence"
)

// Link relations and methods (design §4.6).
var (
	Rels    = []string{"implements", "explains", "owns", "risk_of", "term_of", "asks_about"}
	Methods = []string{"static", "string_match", "history", "text_ref", "llm_suggested", "human"}
)

// Link is one links row (an edge of the knowledge graph).
type Link struct {
	ID          int64  `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	FromKind    string `json:"fromKind"`
	FromID      string `json:"fromId"`
	ToKind      string `json:"toKind"`
	ToID        string `json:"toId"`
	Rel         string `json:"rel"`
	Method      string `json:"method"`
	EvidenceID  string `json:"evidenceId,omitempty"`
}

// AddLink stores a link and returns its id.
func AddLink(ctx context.Context, db evidence.DB, l Link) (int64, error) {
	if !oneOf(l.Rel, Rels) {
		return 0, fmt.Errorf("unknown link rel %q", l.Rel)
	}
	if !oneOf(l.Method, Methods) {
		return 0, fmt.Errorf("unknown link method %q", l.Method)
	}
	if l.WorkspaceID == "" || l.FromKind == "" || l.FromID == "" || l.ToKind == "" || l.ToID == "" {
		return 0, fmt.Errorf("link needs workspace, from and to")
	}
	res, err := db.ExecContext(ctx, `INSERT INTO links (workspace_id, from_kind, from_id, to_kind, to_id, rel, method, evidence_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, l.WorkspaceID, l.FromKind, l.FromID, l.ToKind, l.ToID, l.Rel, l.Method, nullable(l.EvidenceID))
	if err != nil {
		return 0, fmt.Errorf("insert link: %w", err)
	}
	return res.LastInsertId()
}

// Links returns the links that start or end at (kind, id), oldest first.
func Links(ctx context.Context, db evidence.DB, kind, nodeID string) ([]Link, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, workspace_id, from_kind, from_id, to_kind, to_id, rel, method, COALESCE(evidence_id,'')
		FROM links WHERE (from_kind = ? AND from_id = ?) OR (to_kind = ? AND to_id = ?) ORDER BY id`, kind, nodeID, kind, nodeID)
	if err != nil {
		return nil, fmt.Errorf("list links: %w", err)
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		var l Link
		if err := rows.Scan(&l.ID, &l.WorkspaceID, &l.FromKind, &l.FromID, &l.ToKind, &l.ToID, &l.Rel, &l.Method, &l.EvidenceID); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
