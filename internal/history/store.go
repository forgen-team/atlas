package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/id"
)

type couplingRow struct {
	a, b, window string
	support      int
	confidence   float64
}

// couplings counts file pairs changed together in the commits since from
// (bulk commits left out): support ≥ CouplingSupport and confidence =
// support / min(changes of a, changes of b) ≥ CouplingConfidence.
func couplings(cs []histCommit, from time.Time, window string, stats map[string]*stat) []couplingRow {
	counts := map[[2]string]int{}
	for _, c := range cs {
		if c.at.Before(from) || len(c.files) < 2 || len(c.files) > BulkCommitFiles {
			continue
		}
		paths := make([]string, len(c.files))
		for i, f := range c.files {
			paths[i] = f.path
		}
		slices.Sort(paths)
		for i := range paths {
			for j := i + 1; j < len(paths); j++ {
				counts[[2]string{paths[i], paths[j]}]++
			}
		}
	}
	var out []couplingRow
	for k, n := range counts {
		if n < CouplingSupport {
			continue
		}
		least := min(stats[k[0]].churn, stats[k[1]].churn)
		conf := float64(n) / float64(least)
		if conf < CouplingConfidence {
			continue
		}
		out = append(out, couplingRow{a: k[0], b: k[1], window: window, support: n, confidence: conf})
	}
	return out
}

// writeMetrics replaces the source's metrics and couplings in one transaction.
func writeMetrics(ctx context.Context, db *sql.DB, src git.Source, rows []metricRow, pairs []couplingRow, snapshotID string, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Subjects of the source are "<source id>:<path>"; ';' sorts right after ':'.
	lo, hi := src.ID+":", src.ID+";"
	if _, err := tx.ExecContext(ctx, `DELETE FROM metrics WHERE subject_id >= ? AND subject_id < ?`, lo, hi); err != nil {
		return fmt.Errorf("clear metrics: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM couplings WHERE a_path >= ? AND a_path < ?`, lo, hi); err != nil {
		return fmt.Errorf("clear couplings: %w", err)
	}
	if err := insertMetrics(ctx, tx, src.WorkspaceID, rows, snapshotID, id.Time(now)); err != nil {
		return err
	}
	ins, err := tx.PrepareContext(ctx, `INSERT INTO couplings (workspace_id, a_path, b_path, support, confidence, window) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	for _, p := range pairs {
		if _, err := ins.ExecContext(ctx, src.WorkspaceID, subjectID(src.ID, p.a), subjectID(src.ID, p.b), p.support, p.confidence, p.window); err != nil {
			return fmt.Errorf("insert coupling: %w", err)
		}
	}
	return tx.Commit()
}

func insertMetrics(ctx context.Context, tx *sql.Tx, workspaceID string, rows []metricRow, snapshotID, at string) error {
	ins, err := tx.PrepareContext(ctx, `INSERT INTO metrics (workspace_id, subject_kind, subject_id, name, value, window, params_json, computed_at, snapshot_group)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	for _, r := range rows {
		params, err := json.Marshal(r.params)
		if err != nil {
			return err
		}
		if _, err := ins.ExecContext(ctx, workspaceID, r.kind, r.subject, r.name, r.value, r.window, string(params), at, snapshotID); err != nil {
			return fmt.Errorf("insert metric: %w", err)
		}
	}
	return nil
}

// splitSubject turns "<source id>:<path>" back into its parts.
func splitSubject(s string) (sourceID, p string) {
	sourceID, p, _ = strings.Cut(s, ":")
	return sourceID, p
}
