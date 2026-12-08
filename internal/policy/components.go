package policy

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
)

// componentIndex finds the component of a file: the component_files row of
// the same source whose path_prefix is the longest prefix of the path
// ("" is the source root).
type componentIndex map[string][]compPrefix // source id → prefixes, longest first

type compPrefix struct{ prefix, id string }

func loadComponents(ctx context.Context, db *sql.DB, ws string) (componentIndex, error) {
	rows, err := db.QueryContext(ctx, `SELECT f.source_id, f.path_prefix, f.component_id FROM component_files f
		JOIN components c ON c.id = f.component_id WHERE c.workspace_id = ?`, ws)
	if err != nil {
		return nil, fmt.Errorf("load components: %w", err)
	}
	defer rows.Close()
	idx := componentIndex{}
	for rows.Next() {
		var src string
		var p compPrefix
		if err := rows.Scan(&src, &p.prefix, &p.id); err != nil {
			return nil, err
		}
		idx[src] = append(idx[src], p)
	}
	for _, list := range idx {
		sort.Slice(list, func(a, b int) bool {
			if len(list[a].prefix) != len(list[b].prefix) {
				return len(list[a].prefix) > len(list[b].prefix)
			}
			return list[a].id < list[b].id
		})
	}
	return idx, rows.Err()
}

func (x componentIndex) find(sourceID, path string) string {
	for _, p := range x[sourceID] {
		if p.prefix == "" || path == p.prefix || strings.HasPrefix(path, strings.TrimSuffix(p.prefix, "/")+"/") {
			return p.id
		}
	}
	return ""
}

// componentRel is the link relation of a card kind to its component.
var componentRel = map[string]string{KindPolicy: "implements", KindTerm: "term_of", KindQuestion: "asks_about"}

// attachComponents puts body.component {id} and a card → component link
// (method static) on every card made from a live candidate, from the
// candidate's main evidence file. Nothing happens while the workspace has no
// components (graph not run yet); a later run fills them, and a card already
// on the right component is left alone (idempotent).
func attachComponents(ctx context.Context, db *sql.DB, ws string, sourceIDs map[string]string, res *Result) error {
	idx, err := loadComponents(ctx, db, ws)
	if err != nil || len(idx) == 0 {
		return err
	}
	rows, err := db.QueryContext(ctx, `SELECT p.kind, COALESCE(p.source,''), COALESCE(p.path,''), p.card_id, c.body_json FROM policy_candidates p
		JOIN cards c ON c.id = p.card_id WHERE p.workspace_id = ? AND p.state = ?`, ws, StateLive)
	if err != nil {
		return fmt.Errorf("carded candidates: %w", err)
	}
	type todo struct{ kind, cardID, comp, body string }
	var list []todo
	for rows.Next() {
		var kind, source, path, cardID, body string
		if err := rows.Scan(&kind, &source, &path, &cardID, &body); err != nil {
			rows.Close()
			return err
		}
		comp := idx.find(sourceIDs[source], path)
		if comp != "" && bodyComponent(body) != comp {
			list = append(list, todo{kind, cardID, comp, body})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range list {
		if err := setComponent(ctx, db, ws, t.kind, t.cardID, t.comp, t.body); err != nil {
			return err
		}
		res.Cards.Components++
	}
	return nil
}

func bodyComponent(body string) string {
	var b struct {
		Component struct {
			ID string `json:"id"`
		} `json:"component"`
	}
	if json.Unmarshal([]byte(body), &b) != nil {
		return ""
	}
	return b.Component.ID
}

// setComponent rewrites body.component and replaces the card's static
// component link.
func setComponent(ctx context.Context, db *sql.DB, ws, kind, cardID, comp, body string) error {
	var b map[string]any
	if err := json.Unmarshal([]byte(body), &b); err != nil {
		return fmt.Errorf("card %s body: %w", cardID, err)
	}
	b["component"] = map[string]string{"id": comp}
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if _, err := cards.Update(ctx, db, cardID, cards.Patch{Body: raw}); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM links WHERE workspace_id = ? AND from_kind = 'card' AND from_id = ? AND to_kind = 'component' AND method = 'static'`,
		ws, cardID); err != nil {
		return fmt.Errorf("drop component link: %w", err)
	}
	_, err = cards.AddLink(ctx, db, cards.Link{WorkspaceID: ws, FromKind: "card", FromID: cardID, ToKind: "component", ToID: comp,
		Rel: componentRel[kind], Method: "static"})
	return err
}
