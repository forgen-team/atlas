package policy

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/graph/graphjob"
	"github.com/forgen-team/atlas/internal/history"
	"github.com/forgen-team/atlas/internal/jobs"
)

// JobInput is the input of a policy job (one workspace).
type JobInput struct {
	WorkspaceID string  `json:"workspaceId"`
	Options     Options `json:"options"`
}

// JobHandler runs a policy job. The jobs.Follow rules start it only once
// no extract, graph or history job of the workspace is queued or running
// (graph first, so cards can join components; history first, so every
// repository's churn is in the score).
func JobHandler(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
	var in JobInput
	if err := json.Unmarshal(job.Input, &in); err != nil {
		return nil, fmt.Errorf("policy job input: %w", err)
	}
	if in.WorkspaceID == "" {
		in.WorkspaceID = job.WorkspaceID
	}
	return Run(ctx, db, in.WorkspaceID, in.Options)
}

// Queue adds a policy job for the workspace unless one is already queued
// there: that job has not started, so it will see every extract that
// finishes before it. It writes the jobs row directly so the extract job can
// chain it without a jobs.Runner.
func Queue(ctx context.Context, db *sql.DB, workspaceID string) error {
	if workspaceID == "" {
		return nil
	}
	_, err := jobs.Queue(ctx, db, JobKind, workspaceID, JobInput{WorkspaceID: workspaceID})
	return err
}

// The policy job follows the extract jobs of the workspace (one queued job
// at a time, run after them and the graph job they queued) and the history
// jobs a sync queues: without them the last repository's cards were scored
// with no churn when its history finished after the policy job started.
func init() {
	jobs.Follow(JobKind, extract.JobKind, graphjob.Kind, history.JobKind)
	extract.OnDone(Queue)
}
