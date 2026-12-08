// Package history is the git history analysis (design §5.4, plan S7): per git
// source it collects `git log --numstat --no-renames` incrementally into
// commits / commit_files (merges flagged, file stats only for non-merges),
// merges authors into identities (same email automatically, same normalized
// name as an unconfirmed suggestion) and recomputes the source's metrics
// (churn, ownership, knowledge islands, hotspots, hotfix signals, test gaps)
// and change couplings. Only read-only git commands are run.
package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/graph/graphjob"
	"github.com/forgen-team/atlas/internal/jobs"
)

// JobKind is the jobs.kind of a history job.
const JobKind = "history"

// The graph job (people and risk of the map) reads the history metrics, so
// it waits for the workspace's history jobs like it waits for snapshots and
// extracts (jobs.Follow); otherwise a sync's map could miss a repository's history.
func init() { jobs.Follow(graphjob.Kind, JobKind) }

// DefaultMonths is the default collection period (design D13: 24 months).
const DefaultMonths = 24

// SettingMonths is the workspace settings key for the period in months (0 = all history).
const SettingMonths = "history.months"

// Result is what a history job reports (jobs.result_json).
type Result struct {
	SourceID   string `json:"sourceId"`
	SourceName string `json:"sourceName"`
	Head       string `json:"head"`
	Months     int    `json:"months"`
	Since      string `json:"since,omitempty"`
	// Incremental: only commits after the previous HEAD were read.
	Incremental bool `json:"incremental"`
	NewCommits  int  `json:"newCommits"`
	// Commits stored for the source; RevList is `git rev-list --count [--since] HEAD` (must match).
	Commits    int `json:"commits"`
	RevList    int `json:"revList"`
	Identities int `json:"identities"`
	// NameMerges counts authors joined to an existing identity by normalized name.
	NameMerges       int `json:"nameMerges"`
	Metrics          int `json:"metrics"`
	Couplings        int `json:"couplings"`
	KnowledgeIslands int `json:"knowledgeIslands"`
	Hotspots         int `json:"hotspots"`
	Untested         int `json:"untested"`
	// Shallow: the repository is a shallow clone. Its boundary commits
	// (ShallowBoundary of them stored) are kept without files, so they do not
	// count as changes; with nothing else, there are no history metrics.
	Shallow         bool   `json:"shallow,omitempty"`
	ShallowBoundary int    `json:"shallowBoundary,omitempty"`
	SnapshotID      string `json:"snapshotId,omitempty"`
	DurationMS      int64  `json:"durationMs"`
}

// JobInput is the input of a history job. AfterJob is a snapshot job of the
// same source to wait for, so hotspots use the new snapshot's sizes.
type JobInput struct {
	SourceID string `json:"sourceId"`
	AfterJob string `json:"afterJob,omitempty"`
}

// JobHandler runs history jobs.
func JobHandler(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
	var in JobInput
	if err := json.Unmarshal(job.Input, &in); err != nil {
		return nil, fmt.Errorf("history job input: %w", err)
	}
	if in.AfterJob != "" {
		if err := waitJob(ctx, db, in.AfterJob); err != nil {
			return nil, err
		}
	}
	return Run(ctx, db, in.SourceID, time.Now())
}

// waitJob polls until the job is done or failed (a failed snapshot only
// means hotspots use an older snapshot).
func waitJob(ctx context.Context, db *sql.DB, jobID string) error {
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		j, err := jobs.Get(ctx, db, jobID)
		if err != nil || j.Terminal() {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// Enqueue queues a history job for the source at HEAD commit. The input hash
// is (source, HEAD, period), so an unchanged repository reuses its earlier job.
func Enqueue(ctx context.Context, db *sql.DB, runner *jobs.Runner, src git.Source, commit, afterJob string) (jobs.Job, error) {
	months, err := Months(ctx, db)
	if err != nil {
		return jobs.Job{}, err
	}
	// The shallow boundary is part of the input: deepening a clone keeps HEAD
	// but changes the history to read.
	boundary, err := ShallowBoundary(ctx, src.Path)
	if err != nil {
		return jobs.Job{}, err
	}
	sum := sha256.Sum256([]byte(src.ID + "\x00" + commit + "\x00" + strconv.Itoa(months) + "\x00" + strings.Join(boundary, ",")))
	j, _, err := runner.Enqueue(ctx, JobKind, src.WorkspaceID, JobInput{SourceID: src.ID, AfterJob: afterJob}, hex.EncodeToString(sum[:]))
	return j, err
}

// Months reads the period setting (DefaultMonths when unset).
func Months(ctx context.Context, db *sql.DB) (int, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, SettingMonths).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultMonths, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", SettingMonths, err)
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("setting %s = %q: want months >= 0", SettingMonths, v)
	}
	return n, nil
}

// SetMonths stores the period setting (0 = all history).
func SetMonths(ctx context.Context, db *sql.DB, months int) error {
	if months < 0 {
		return errors.New("months must be >= 0")
	}
	_, err := db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
		SettingMonths, strconv.Itoa(months))
	return err
}

// Run collects new commits of the source and recomputes its metrics as of now.
func Run(ctx context.Context, db *sql.DB, sourceID string, now time.Time) (Result, error) {
	started := time.Now()
	src, err := git.Get(ctx, db, sourceID)
	if err != nil {
		return Result{}, err
	}
	months, err := Months(ctx, db)
	if err != nil {
		return Result{}, err
	}
	res := Result{SourceID: src.ID, SourceName: src.Name, Months: months}
	if err := collect(ctx, db, src, now, &res); err != nil {
		return Result{}, err
	}
	if err := compute(ctx, db, src, now, &res); err != nil {
		return Result{}, err
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM identities`).Scan(&res.Identities); err != nil {
		return Result{}, fmt.Errorf("count identities: %w", err)
	}
	res.DurationMS = time.Since(started).Milliseconds()
	return res, nil
}

// sinceFor is the --since value for a period ending now ("" = all history).
func sinceFor(months int, now time.Time) string {
	if months == 0 {
		return ""
	}
	return now.AddDate(0, -months, 0).UTC().Format(time.RFC3339)
}
