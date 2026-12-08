package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/id"
)

// Follow-up jobs (graph, policy, journey narration …) rebuild something of a
// whole workspace after the jobs that feed it. Their rules live here, in the
// claim, instead of in each handler waiting while it holds a worker:
//
//   - Queue merges: a queued job of the kind with the same input in the same
//     workspace takes the new request (it has not started, so it will see
//     what is done before it starts).
//   - One at a time: it is not claimed while a job of the same kind runs in
//     its workspace, so a request that comes during a run gives one more run
//     after it.
//   - After its inputs: it is not claimed while a job of a kind it follows is
//     queued or running in its workspace.

// follows maps a follow-up kind to the kinds it waits for. Register at
// program start (package init); it is read without a lock afterwards.
var follows = map[string][]string{}

// Follow registers kind as a follow-up job that waits for the kinds after
// (added to those of earlier calls).
func Follow(kind string, after ...string) {
	for _, a := range after {
		if !slices.Contains(follows[kind], a) {
			follows[kind] = append(follows[kind], a)
		}
	}
	if follows[kind] == nil {
		follows[kind] = []string{}
	}
}

// IsFollow reports whether kind was registered with Follow.
func IsFollow(kind string) bool {
	_, ok := follows[kind]
	return ok
}

// Queue adds a follow-up job unless one of the kind with the same input is
// queued in the workspace (created is false then). It writes the jobs row
// directly, in one statement, so done hooks of other jobs can call it
// without a Runner and two of them at once still add one row.
func Queue(ctx context.Context, db *sql.DB, kind, workspaceID string, input any) (created bool, err error) {
	if !IsFollow(kind) {
		return false, fmt.Errorf("job kind %q is not a follow-up job", kind)
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return false, fmt.Errorf("job input: %w", err)
	}
	res, err := db.ExecContext(ctx, `INSERT INTO jobs (id, kind, workspace_id, input_hash, state, created_at, input_json)
		SELECT ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM jobs WHERE kind = ? AND workspace_id IS ? AND state = ? AND input_json = ?)`,
		id.New(), kind, nullable(workspaceID), id.New(), Queued, id.Now(), string(raw),
		kind, nullable(workspaceID), Queued, string(raw))
	if err != nil {
		return false, fmt.Errorf("queue %s job: %w", kind, err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// queuedFollow is the queued follow-up job of the kind with this input in the
// workspace, if any.
func queuedFollow(ctx context.Context, db *sql.DB, kind, workspaceID string, raw []byte) (Job, bool, error) {
	j, err := scanJob(db.QueryRowContext(ctx, selectJob+` WHERE kind = ? AND workspace_id IS ? AND state = ? AND input_json = ? ORDER BY created_at LIMIT 1`,
		kind, nullable(workspaceID), Queued, string(raw)))
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, false, nil
	}
	return j, err == nil, err
}

// blockedClause is the claim condition that keeps follow-up jobs back (see
// the rules above) for the alias j, with its arguments.
func blockedClause() (string, []any) {
	if len(follows) == 0 {
		return "", nil
	}
	kinds := make([]string, 0, len(follows))
	for k := range follows {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	var args []any
	var or []string
	for _, k := range kinds {
		// Same kind running, or a kind it follows queued or running.
		c := `(j.kind = ? AND (o.kind = ? AND o.state = '` + Running + `'`
		args = append(args, k, k)
		if after := follows[k]; len(after) > 0 {
			c += ` OR o.kind IN (` + strings.TrimSuffix(strings.Repeat("?,", len(after)), ",") + `) AND o.state IN ('` + Queued + `','` + Running + `')`
			for _, a := range after {
				args = append(args, a)
			}
		}
		or = append(or, c+`))`)
	}
	return ` AND NOT EXISTS (SELECT 1 FROM jobs o WHERE o.state IN ('` + Queued + `','` + Running + `') AND o.id != j.id
		AND o.workspace_id IS j.workspace_id AND (` + strings.Join(or, " OR ") + `))`, args
}
