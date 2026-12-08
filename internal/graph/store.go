package graph

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/forgen-team/atlas/internal/id"
)

// write replaces the workspace's components, component files, component
// edges and unconfirmed areas in one transaction. Confirmed areas stay
// (people's decision); a candidate with the same id only refreshes its rule.
func write(ctx context.Context, db *sql.DB, workspaceID, group string, comps []*Component, areas []*Area, cedges map[edgeKey]int, res Result) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`DELETE FROM component_edges WHERE workspace_id = ?`,
		`DELETE FROM component_files WHERE component_id IN (SELECT id FROM components WHERE workspace_id = ?)`,
		`DELETE FROM components WHERE workspace_id = ?`,
		`DELETE FROM areas WHERE workspace_id = ? AND confirmed = 0`,
	} {
		if _, err := tx.ExecContext(ctx, q, workspaceID); err != nil {
			return fmt.Errorf("clear graph: %w", err)
		}
	}
	for _, a := range areas {
		if _, err := tx.ExecContext(ctx, `INSERT INTO areas (id, workspace_id, name, confirmed, rule) VALUES (?, ?, ?, 0, ?)
			ON CONFLICT (id) DO UPDATE SET rule = excluded.rule`, a.ID, workspaceID, a.Name, a.Rule); err != nil {
			return fmt.Errorf("insert area: %w", err)
		}
	}
	if err := writeComponents(ctx, tx, workspaceID, group, comps); err != nil {
		return err
	}
	if err := writeEdges(ctx, tx, workspaceID, cedges); err != nil {
		return err
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO graph_runs (workspace_id, snapshot_group, finished_at, result_json) VALUES (?, ?, ?, ?)
		ON CONFLICT (workspace_id) DO UPDATE SET snapshot_group = excluded.snapshot_group, finished_at = excluded.finished_at,
		result_json = excluded.result_json`, workspaceID, group, id.Now(), string(raw)); err != nil {
		return fmt.Errorf("record graph run: %w", err)
	}
	return tx.Commit()
}

func writeComponents(ctx context.Context, tx *sql.Tx, workspaceID, group string, comps []*Component) error {
	st, err := tx.PrepareContext(ctx, `INSERT INTO components (id, workspace_id, area_id, name, rule, paths_json, source_id, kind, files, lines,
		cohesion, detail_json, snapshot_group, area_basis) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	files, err := tx.PrepareContext(ctx, `INSERT INTO component_files (component_id, source_id, path_prefix) VALUES (?, ?, ?)`)
	if err != nil {
		return err
	}
	defer files.Close()
	for _, c := range comps {
		paths, err := json.Marshal(c.Paths)
		if err != nil {
			return err
		}
		detail, err := json.Marshal(c.Detail)
		if err != nil {
			return err
		}
		var cohesion any
		if c.Cohesion != nil {
			cohesion = *c.Cohesion
		}
		if _, err := st.ExecContext(ctx, c.ID, workspaceID, nullable(c.AreaID), c.Name, c.Rule, string(paths), c.SourceID, c.Kind,
			c.Files, c.Lines, cohesion, string(detail), group, c.AreaBasis); err != nil {
			return fmt.Errorf("insert component %s: %w", c.Name, err)
		}
		for _, p := range c.Paths {
			if _, err := files.ExecContext(ctx, c.ID, c.SourceID, p); err != nil {
				return fmt.Errorf("insert component file: %w", err)
			}
		}
	}
	return nil
}

func writeEdges(ctx context.Context, tx *sql.Tx, workspaceID string, cedges map[edgeKey]int) error {
	st, err := tx.PrepareContext(ctx, `INSERT INTO component_edges (workspace_id, from_id, to_id, kind, certainty, count) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for k, n := range cedges {
		if _, err := st.ExecContext(ctx, workspaceID, k.from, k.to, k.kind, k.certainty, n); err != nil {
			return fmt.Errorf("insert component edge: %w", err)
		}
	}
	return nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
