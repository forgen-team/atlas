package story

import (
	"context"
	"database/sql"
	"log"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/secrets"
)

// JobKind is the jobs.kind that tells the week just over after a collection.
const JobKind = "changes-week-story"

// JobInput is the job's input.
type JobInput struct {
	WorkspaceID string `json:"workspaceId"`
}

// Skip is why a collection must not narrate the weeks here ("" = it may):
// a copy received from the Mac, L13 off or provider none, or no consent.
func Skip(ctx context.Context, db *sql.DB) (string, error) {
	return narrate.AutoSkipAt(ctx, db, Point)
}

// JobHandler tells the newest week that is over (NarrateRecent) in the workspace's time zone.
func JobHandler(store *secrets.Store) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
		if why, err := Skip(ctx, db); err != nil || why != "" {
			return map[string]string{"skipped": why}, err
		}
		res, err := NarrateRecent(ctx, db, egress.New(db, store), review.WorkspaceLocation(ctx, db))
		for _, r := range res {
			if r.Calls > 0 {
				log.Printf("changes: week %s of %s told in %d calls (%d items, %d parts kept, %d dropped, %d left)",
					r.Week, job.WorkspaceID, r.Calls, r.Items, r.Kept, r.Dropped, r.Pending)
			}
		}
		return res, err
	}
}
