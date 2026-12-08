package connector

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"

	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
)

// JobKind is the jobs.kind that pulls one external source.
const JobKind = "pull"

// PullInput is the job input.
type PullInput struct {
	SourceID string `json:"source_id"`
}

// SecretResolver turns a credential id into the secret (internal/secrets).
type SecretResolver func(ctx context.Context, db *sql.DB, credentialID string) (string, error)

// maxPages stops a runaway connector that never reports Done.
const maxPages = 10000

// Run pulls src until Done, storing every page and advancing the cursor
// after each stored page (a crash resumes from the last stored page).
func Run(ctx context.Context, db *sql.DB, sourceID string, resolve SecretResolver) (UpsertResult, error) {
	var total UpsertResult
	src, err := LoadSource(ctx, db, sourceID)
	if err != nil {
		return total, err
	}
	secret := ""
	if src.CredentialID != "" {
		if secret, err = resolve(ctx, db, src.CredentialID); err != nil {
			return total, fmt.Errorf("credential: %w", err)
		}
	}
	c, err := New(src, secret)
	if err != nil {
		return total, err
	}
	cursor := src.Cursor
	for page := 0; page < maxPages; page++ {
		batch, next, err := c.Pull(ctx, cursor)
		if err != nil {
			recordError(ctx, db, sourceID, err)
			return total, err
		}
		res, err := Upsert(ctx, db, sourceID, batch.Items)
		if err != nil {
			return total, err
		}
		total.Inserted += res.Inserted
		total.Updated += res.Updated
		total.Unchanged += res.Unchanged
		total.Redactions += res.Redactions
		if _, err := db.ExecContext(ctx, `UPDATE sources SET cursor=?, last_error=NULL WHERE id=?`, next, sourceID); err != nil {
			return total, err
		}
		cursor = next
		if batch.Done {
			_, err = db.ExecContext(ctx, `UPDATE sources SET last_ok_at=? WHERE id=?`, id.Now(), sourceID)
			return total, err
		}
	}
	return total, fmt.Errorf("connector %s: more than %d pages without Done", src.Kind, maxPages)
}

func recordError(ctx context.Context, db *sql.DB, sourceID string, cause error) {
	if _, err := db.ExecContext(ctx, `UPDATE sources SET last_error=? WHERE id=?`, cause.Error(), sourceID); err != nil {
		log.Printf("connector: record error for %s: %v", sourceID, err)
	}
}

// JobHandler runs a pull job; register it under JobKind.
func JobHandler(resolve SecretResolver) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
		var in PullInput
		if err := json.Unmarshal(job.Input, &in); err != nil {
			return nil, err
		}
		return Run(ctx, db, in.SourceID, resolve)
	}
}
