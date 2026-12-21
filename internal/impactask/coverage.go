package impactask

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/forgen-team/atlas/internal/coverage"
)

// turnCoverage sets the coverage of a done turn with a run: the code
// snapshots its run walked (impact runs do not store them, so the newest
// extracted snapshot of each source made at or before the run). When the
// run is gone (a Witems full copy replaced the workspace database) the
// turn's own time stands for it — snapshots are kept, so the same ones are
// found. byRun caches per run (follow-ups answer on the same run).
func turnCoverage(ctx context.Context, db *sql.DB, t *Turn, byRun map[string]*coverage.Coverage) error {
	if t.State != StateDone || t.RunID == "" {
		return nil
	}
	if c, ok := byRun[t.RunID]; ok {
		t.Coverage = c
		return nil
	}
	at := t.CreatedAt
	var runAt string
	err := db.QueryRowContext(ctx, `SELECT created_at FROM impact_runs WHERE id = ?`, t.RunID).Scan(&runAt)
	switch {
	case err == nil:
		at = runAt
	case !errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("impact run time: %w", err)
	}
	c, err := coverage.AsOf(ctx, db, at, time.Now())
	if err != nil {
		return err
	}
	byRun[t.RunID], t.Coverage = c, c
	return nil
}
