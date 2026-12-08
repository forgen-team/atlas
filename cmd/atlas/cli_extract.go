package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("extract", "usage.extract", extractWorkspace)
	registerJob(extract.JobKind, extract.NewJobHandler)
}

// extractWorkspace queues an extract job for the latest done snapshot of
// every enabled source, waits, and prints one line per repository.
// args: <workspace> [--force] (--force re-extracts snapshots already done).
func extractWorkspace(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
	if len(args) == 0 || len(args) > 2 || len(args) == 2 && args[1] != "--force" {
		return errUsage
	}
	ws, err := m.Open(ctx, args[0])
	if err != nil {
		return err
	}
	started := time.Now()
	snaps, err := latestSnapshots(ctx, ws.DB())
	if err != nil {
		return err
	}
	if len(snaps) == 0 {
		fmt.Fprintln(out, i18n.T("extract.no_snapshot"))
		return nil
	}
	ids := make([]string, 0, len(snaps))
	for _, s := range snaps {
		hash := extract.InputHash(s)
		if len(args) == 2 {
			hash += ":" + id.New()
		}
		j, _, err := ws.Jobs.Enqueue(ctx, extract.JobKind, ws.ID, extract.JobInput{SnapshotID: s}, hash)
		if err != nil {
			return err
		}
		ids = append(ids, j.ID)
	}
	finished, err := ws.Jobs.Wait(ctx, ids)
	if err != nil {
		return err
	}
	failed, err := printExtract(ctx, ws.DB(), out, finished)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.T("extract.total", time.Since(started).Seconds()))
	if failed > 0 {
		return i18n.Errorf("extract.failed", failed)
	}
	return nil
}

func latestSnapshots(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT s.id FROM snapshots s JOIN sources src ON src.id = s.source_id
		WHERE src.enabled = 1 AND s.status = 'done' AND s.id = (SELECT s2.id FROM snapshots s2
		WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1)
		ORDER BY src.name`)
	if err != nil {
		return nil, fmt.Errorf("latest snapshots: %w", err)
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

func pct(n, d int) string {
	if d == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(d))
}

// printExtract prints one line per repository and returns the number of failed jobs.
func printExtract(ctx context.Context, db *sql.DB, out io.Writer, finished []jobs.Job) (int, error) {
	tw := tabwriter.NewWriter(out, 0, 2, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, i18n.T("extract.header"))
	failed := 0
	for _, j := range finished {
		if j.State != jobs.Done {
			failed++
			fmt.Fprintf(tw, "%s\t%s\t\t\t\t\t\t\t\t\t\t\t\t\t\t\n", j.Input, i18n.T("extract.row_failed", j.LastError))
			continue
		}
		var r extract.Result
		if err := json.Unmarshal(j.Result, &r); err != nil {
			return 0, fmt.Errorf("job %s result: %w", j.ID, err)
		}
		var httpEdges, unseen int
		if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM edges WHERE kind = 'http' AND snapshot_group = ?),
			(SELECT COUNT(*) FROM unseen WHERE snapshot_id = ?)`, r.SnapshotID, r.SnapshotID).Scan(&httpEdges, &unseen); err != nil {
			return 0, err
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d/%d %s\t%d\t%d\t%d/%d %s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%.1f\t\n",
			r.SourceName, r.Files, r.Symbols, r.Imports.Resolved, r.Imports.Internal, pct(r.Imports.Resolved, r.Imports.Internal),
			r.Imports.External, r.Imports.Submodule, r.Calls.Resolved, r.Calls.Total, pct(r.Calls.Resolved, r.Calls.Total),
			r.Calls.NameOnly, r.Routes, r.HTTPCalls, httpEdges, r.Tables, r.DBEdges, unseen, float64(r.DurationMS)/1000)
	}
	return failed, tw.Flush()
}
