// Package graphjob queues graph jobs. It is separate from internal/graph so
// the extract job can chain a graph job without an import cycle
// (graph → cards → snapshot → extract).
package graphjob

import (
	"context"
	"database/sql"

	"github.com/forgen-team/atlas/internal/jobs"
)

// Kind is the jobs.kind of a graph job (one workspace).
const Kind = "graph"

// Input is the input of a graph job.
type Input struct {
	WorkspaceID string `json:"workspaceId"`
}

// Queue adds a graph job unless one is already queued (it will see every
// extract that finishes before it starts; jobs.Follow rules). It writes the
// jobs row directly so the extract job can chain it without a jobs.Runner.
func Queue(ctx context.Context, db *sql.DB, workspaceID string) error {
	if workspaceID == "" {
		return nil
	}
	_, err := jobs.Queue(ctx, db, Kind, workspaceID, Input{WorkspaceID: workspaceID})
	return err
}
