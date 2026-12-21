// Package snapshot pins a git source at its HEAD commit (design §5.1): every
// tracked file becomes a files row (excluded ones keep only the reason),
// stored content is masked (internal/redact) into file_blobs once per hash,
// and code_fts holds the latest snapshot of each source. Taking a snapshot
// of the same source, commit and analyzer version again does nothing.
package snapshot

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/graph/graphjob"
	"github.com/forgen-team/atlas/internal/history"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/redact"
)

// AnalyzerVersion is stored on each snapshot; changing it (or redact.Version)
// makes the next sync take new snapshots. 2: unlinked submodules are
// embedded (build.go embeddable), so the same commit stores more files.
const AnalyzerVersion = "2.r" + redact.Version

// JobKind is the jobs.kind of a snapshot job.
const JobKind = "snapshot"

// A snapshot job chains an extract job, so the graph job also waits for the
// snapshot jobs of a sync: one graph run after all its repositories.
func init() { jobs.Follow(graphjob.Kind, JobKind) }

// Snapshot states.
const (
	StatusRunning = "running"
	StatusDone    = "done"
)

// ReasonSymlink marks symbolic links (their target is not stored).
const ReasonSymlink = "symlink"

// Result is what a snapshot job reports (jobs.result_json).
type Result struct {
	SnapshotID string `json:"snapshotId"`
	SourceID   string `json:"sourceId"`
	SourceName string `json:"sourceName"`
	Commit     string `json:"commit"`
	// Skipped: a done snapshot of this commit and analyzer version already existed.
	Skipped bool `json:"skipped"`
	Files   int  `json:"files"`
	// Excluded counts files kept without content, by reason.
	Excluded         int            `json:"excluded"`
	ExcludedByReason map[string]int `json:"excludedByReason,omitempty"`
	// Redactions counts masked secrets over all stored files (0 when skipped).
	Redactions int `json:"redactions"`
	// FilesByRedactionKind counts stored files containing each kind of secret.
	FilesByRedactionKind map[string]int  `json:"filesByRedactionKind,omitempty"`
	Submodules           []git.Submodule `json:"submodules"`
	DurationMS           int64           `json:"durationMs"`
}

// Take snapshots the source at its tip (git.Tip: HEAD, or origin's commit
// when the local branch was never pulled past it).
func Take(ctx context.Context, db *sql.DB, sourceID string) (Result, error) {
	started := time.Now()
	src, err := git.Get(ctx, db, sourceID)
	if err != nil {
		return Result{}, err
	}
	commit, committedAt, err := git.Tip(ctx, src.Path, src.Base)
	if err != nil {
		return Result{}, err
	}
	res := Result{SourceID: src.ID, SourceName: src.Name, Commit: commit}
	done, err := clearUnfinished(ctx, db, src.ID, commit)
	if err != nil {
		return Result{}, err
	}
	if done != "" {
		res.SnapshotID, res.Skipped = done, true
		if err := relink(ctx, db, &res); err != nil {
			return Result{}, err
		}
		res.DurationMS = time.Since(started).Milliseconds()
		return res, nil
	}
	if err := build(ctx, db, src, commit, committedAt, &res); err != nil {
		return Result{}, err
	}
	res.DurationMS = time.Since(started).Milliseconds()
	return res, nil
}

// clearUnfinished returns the id of a done snapshot of (source, commit,
// AnalyzerVersion), or deletes a left-over unfinished one and returns "".
func clearUnfinished(ctx context.Context, db *sql.DB, sourceID, commit string) (string, error) {
	var snapID, status string
	err := db.QueryRowContext(ctx, `SELECT id, status FROM snapshots WHERE source_id = ? AND commit_sha = ? AND analyzer_version = ?`,
		sourceID, commit, AnalyzerVersion).Scan(&snapID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("find snapshot: %w", err)
	}
	if status == StatusDone {
		return snapID, nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM code_fts WHERE rowid IN (SELECT id FROM files WHERE snapshot_id = ?)`, snapID); err != nil {
		return "", fmt.Errorf("clear unfinished snapshot fts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM snapshots WHERE id = ?`, snapID); err != nil {
		return "", fmt.Errorf("clear unfinished snapshot: %w", err)
	}
	return "", tx.Commit()
}

// relink refreshes the submodule links of an existing snapshot (a source
// registered after the snapshot was taken can now be linked) and fills the
// file counts.
func relink(ctx context.Context, db *sql.DB, res *Result) error {
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT submodules_json FROM snapshots WHERE id = ?`, res.SnapshotID).Scan(&raw); err != nil {
		return fmt.Errorf("read snapshot: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &res.Submodules); err != nil {
		return fmt.Errorf("snapshot submodules: %w", err)
	}
	sources, err := git.List(ctx, db)
	if err != nil {
		return err
	}
	git.Link(res.Submodules, res.SourceID, sources)
	linked, err := json.Marshal(res.Submodules)
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `UPDATE snapshots SET submodules_json = ? WHERE id = ?`, string(linked), res.SnapshotID); err != nil {
		return fmt.Errorf("update submodules: %w", err)
	}
	return db.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(excluded_reason) FROM files WHERE snapshot_id = ?`, res.SnapshotID).
		Scan(&res.Files, &res.Excluded)
}

// JobInput is the input of a snapshot job.
type JobInput struct {
	SourceID string `json:"sourceId"`
}

// JobHandler runs snapshot jobs.
func JobHandler(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
	var in JobInput
	if err := json.Unmarshal(job.Input, &in); err != nil {
		return nil, fmt.Errorf("snapshot job input: %w", err)
	}
	res, err := Take(ctx, db, in.SourceID)
	if err != nil {
		return nil, err
	}
	// Chain the TS/Vue extraction of this snapshot (no-op when already queued or done).
	// Re-anchoring evidence follows the extraction (internal/cards, extract.OnDone).
	if err := extract.Queue(ctx, db, job.WorkspaceID, res.SnapshotID); err != nil {
		return nil, err
	}
	return res, nil
}

// SkippedError lists the enabled git sources Sync left out because their
// folder is gone or is no longer a repository (each also gets last_error).
// The other sources were queued: callers keep the jobs and report this.
type SkippedError struct{ Sources []string }

func (e *SkippedError) Error() string {
	return i18n.T("srv.snapshot.skipped", strings.Join(e.Sources, ", "))
}

// Sync fetches origin for each enabled git source, then queues a snapshot
// job for each. The input hash is (source, tip commit, analyzer version), so
// a repository whose tip has not moved reuses its earlier job. When the runner runs history jobs, each
// snapshot job is followed by one (only the snapshot jobs are returned).
// A source whose HEAD cannot be read is skipped with last_error set and the
// jobs of the others come back with a *SkippedError.
func Sync(ctx context.Context, db *sql.DB, runner *jobs.Runner, workspaceID string) ([]jobs.Job, error) {
	sources, err := git.List(ctx, db)
	if err != nil {
		return nil, err
	}
	out := []jobs.Job{}
	var skipped []string
	fetchAll(ctx, db, sources)
	for _, s := range sources {
		if !s.Enabled {
			continue
		}
		commit, _, err := git.Tip(ctx, s.Path, s.Base)
		if err != nil {
			log.Printf("sync: skipping source %s (%s): %v", s.Name, s.Path, err)
			msg := i18n.T("srv.snapshot.not_git")
			if _, uerr := db.ExecContext(ctx, `UPDATE sources SET last_error = ? WHERE id = ?`, msg, s.ID); uerr != nil {
				return nil, uerr
			}
			skipped = append(skipped, s.Name)
			continue
		}
		if _, err := db.ExecContext(ctx, `UPDATE sources SET last_error = NULL WHERE id = ? AND last_error IS NOT NULL`, s.ID); err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(syncHashInput(s.ID, commit)))
		j, _, err := runner.Enqueue(ctx, JobKind, workspaceID, JobInput{SourceID: s.ID}, hex.EncodeToString(sum[:]))
		if err != nil {
			return nil, err
		}
		// History analysis follows the snapshot (its hotspots use the snapshot's sizes).
		if runner.Handles(history.JobKind) {
			if _, err := history.Enqueue(ctx, db, runner, s, commit, j.ID); err != nil {
				return nil, err
			}
		}
		out = append(out, j)
	}
	if len(skipped) > 0 {
		return out, &SkippedError{Sources: skipped}
	}
	return out, nil
}

// syncHashInput is what a snapshot job's input hash covers: the source, its
// tip, the analyzer version and the extractor version. The extractor version
// belongs here because the snapshot job is what queues the extraction: when
// only extract.Version moves, a source whose tip has not moved must still get
// a new snapshot job (it reuses the snapshot, see Take) so its snapshot is
// extracted again. Without it the code index of every unchanged source stays
// at the old version, and the queries reading only current-version indexes
// (workspace HTTP links, mcp find) leave those sources out.
func syncHashInput(sourceID, commit string) string {
	return sourceID + "\x00" + commit + "\x00" + AnalyzerVersion + "\x00x" + extractVersion
}

// extractVersion is extract.Version (a test sets an older one).
var extractVersion = extract.Version

// fetchParallel bounds concurrent fetches during Sync.
const fetchParallel = 4

// fetchAll fetches origin for the enabled sources, a few at a time. A fetch
// that fails (offline, no access, timeout) is logged and the source is
// snapshotted from what is already local. A fetch that succeeds sets the
// source's last_ok_at: its tip was checked against origin then
// (internal/coverage marks an answer old by it).
func fetchAll(ctx context.Context, db *sql.DB, sources []git.Source) {
	sem := make(chan struct{}, fetchParallel)
	var wg sync.WaitGroup
	for _, s := range sources {
		if !s.Enabled {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(s git.Source) {
			defer func() { <-sem; wg.Done() }()
			if err := git.Fetch(ctx, s.Path); err != nil {
				log.Printf("sync: fetch %s: %v", s.Name, err)
				return
			}
			if _, err := db.ExecContext(ctx, `UPDATE sources SET last_ok_at = ? WHERE id = ?`, id.Now(), s.ID); err != nil {
				log.Printf("sync: mark %s fetched: %v", s.Name, err)
			}
		}(s)
	}
	wg.Wait()
}

// Info is one snapshots row with its file counts.
type Info struct {
	ID              string          `json:"id"`
	SourceID        string          `json:"sourceId"`
	SourceName      string          `json:"sourceName"`
	Commit          string          `json:"commit"`
	CommittedAt     string          `json:"committedAt,omitempty"`
	TakenAt         string          `json:"takenAt"`
	AnalyzerVersion string          `json:"analyzerVersion"`
	Status          string          `json:"status"`
	Files           int             `json:"files"`
	Excluded        int             `json:"excluded"`
	Submodules      json.RawMessage `json:"submodules"`
}

// List returns the snapshots, newest first.
func List(ctx context.Context, db *sql.DB) ([]Info, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT s.id, s.source_id, src.name, s.commit_sha, COALESCE(s.committed_at,''), s.taken_at, s.analyzer_version, s.status,
		       (SELECT COUNT(*) FROM files f WHERE f.snapshot_id = s.id),
		       (SELECT COUNT(*) FROM files f WHERE f.snapshot_id = s.id AND f.excluded_reason IS NOT NULL),
		       s.submodules_json
		FROM snapshots s JOIN sources src ON src.id = s.source_id
		ORDER BY s.taken_at DESC, s.id DESC`)
	if err != nil {
		return nil, fmt.Errorf("list snapshots: %w", err)
	}
	defer rows.Close()
	out := []Info{}
	for rows.Next() {
		var s Info
		var subs string
		if err := rows.Scan(&s.ID, &s.SourceID, &s.SourceName, &s.Commit, &s.CommittedAt, &s.TakenAt, &s.AnalyzerVersion,
			&s.Status, &s.Files, &s.Excluded, &subs); err != nil {
			return nil, err
		}
		s.Submodules = json.RawMessage(subs)
		out = append(out, s)
	}
	return out, rows.Err()
}
