package impact

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/jobs"
)

// JobKind is the jobs.kind of an impact run.
const JobKind = "impact"

// JobInput is the input of an impact job.
type JobInput struct {
	RunID string `json:"runId"`
}

// Enqueuer is the job queue (workspace.Workspace.Jobs).
type Enqueuer interface {
	Enqueue(ctx context.Context, kind, workspaceID string, input any, inputHash string) (jobs.Job, bool, error)
}

// Start stores a run and queues its job (a long analysis outlives one HTTP response).
func Start(ctx context.Context, db *sql.DB, q Enqueuer, workspaceID string, in Input) (Run, error) {
	r, err := Create(ctx, db, workspaceID, in)
	if err != nil {
		return r, err
	}
	if _, _, err := q.Enqueue(ctx, JobKind, workspaceID, JobInput{RunID: r.ID}, r.ID); err != nil {
		if ferr := setState(ctx, db, r.ID, StateFailed, err.Error()); ferr != nil {
			return r, fmt.Errorf("%w (and: %v)", err, ferr)
		}
		return r, err
	}
	return r, nil
}

// JobHandler runs impact jobs; client builds the workspace's LLM client.
func JobHandler(client func(db *sql.DB) *egress.Client) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
		var in JobInput
		if err := json.Unmarshal(job.Input, &in); err != nil {
			return nil, fmt.Errorf("impact job input: %w", err)
		}
		r, err := Execute(ctx, db, client(db), in.RunID)
		if err != nil {
			return nil, err
		}
		return map[string]any{"runId": r.ID, "state": r.State}, nil
	}
}
