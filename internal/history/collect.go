package history

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/redact"
)

// batchSize is how many commits are written per transaction.
const batchSize = 500

// logFormat: record separator, then sha, parents, author email, name, date, message.
const logFormat = "--format=%x1e%H%x00%P%x00%ae%x00%an%x00%aI%x00%B%x00"

type numstat struct {
	path           string
	added, deleted sql.NullInt64 // NULL for binary files
}

type logCommit struct {
	sha, email, name, message string
	authoredAt                time.Time
	merge                     bool
	files                     []numstat
}

type cursor struct {
	found          bool
	lastSHA, since string
	months         int
}

func gitCmd(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	return cmd
}

func gitOut(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := gitCmd(ctx, dir, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// collect reads the commits after the cursor (or the whole period) into
// commits / commit_files and moves the cursor to the tip (git.Tip).
func collect(ctx context.Context, db *sql.DB, src git.Source, now time.Time, res *Result) error {
	head, _, err := git.Tip(ctx, src.Path, src.Base)
	if err != nil {
		return err
	}
	res.Head = head
	cur, err := readCursor(ctx, db, src.ID)
	if err != nil {
		return err
	}
	revRange, err := planRange(ctx, db, src, cur, head, now, res)
	if err != nil {
		return err
	}
	if revRange != "" {
		if res.NewCommits, res.NameMerges, err = readLog(ctx, db, src, revRange, res.Since); err != nil {
			return err
		}
	}
	if err := saveCursor(ctx, db, src, head, res); err != nil {
		return err
	}
	if err := counts(ctx, db, src, head, res); err != nil {
		return err
	}
	if res.Incremental && res.Commits != res.RevList {
		// The stored commits no longer match git (e.g. a shallow clone was
		// deepened, so older commits appeared below the stored ones): read the period again.
		if err := dropCommits(ctx, db, src.ID); err != nil {
			return err
		}
		res.Incremental = false
		if res.NewCommits, res.NameMerges, err = readLog(ctx, db, src, head, res.Since); err != nil {
			return err
		}
		if err := counts(ctx, db, src, head, res); err != nil {
			return err
		}
	}
	return leaveOutBoundary(ctx, db, src, res)
}

// leaveOutBoundary handles a shallow clone: git log shows each boundary
// commit (its parents were not fetched) as adding every file of the tree, which
// is not a change anyone made. Its file rows are removed, so churn, hotfix,
// ownership, people and co-change only count commits whose diff is real; the
// commit itself stays (author, date, message).
func leaveOutBoundary(ctx context.Context, db *sql.DB, src git.Source, res *Result) error {
	boundary, err := ShallowBoundary(ctx, src.Path)
	if err != nil || boundary == nil {
		return err
	}
	res.Shallow = true
	for _, sha := range boundary {
		r, err := db.ExecContext(ctx, `UPDATE commits SET files_changed = 0 WHERE source_id = ? AND sha = ?`, src.ID, sha)
		if err != nil {
			return fmt.Errorf("shallow boundary: %w", err)
		}
		if n, _ := r.RowsAffected(); n > 0 {
			res.ShallowBoundary++
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM commit_files WHERE source_id = ? AND sha = ?`, src.ID, sha); err != nil {
			return fmt.Errorf("shallow boundary: %w", err)
		}
	}
	return nil
}

// ShallowBoundary lists the boundary commits of a shallow clone (git's
// shallow file), or nil when the repository has its whole history.
func ShallowBoundary(ctx context.Context, dir string) ([]string, error) {
	out, err := gitOut(ctx, dir, "rev-parse", "--is-shallow-repository")
	if err != nil || out != "true" {
		return nil, err
	}
	p, err := gitOut(ctx, dir, "rev-parse", "--git-path", "shallow")
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("read shallow file: %w", err)
	}
	list := strings.Fields(string(b))
	if list == nil {
		list = []string{}
	}
	return list, nil
}

func saveCursor(ctx context.Context, db *sql.DB, src git.Source, head string, res *Result) error {
	if _, err := db.ExecContext(ctx, `INSERT INTO history_cursors (source_id, last_sha, since, months, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (source_id) DO UPDATE SET last_sha = excluded.last_sha, since = excluded.since, months = excluded.months, updated_at = excluded.updated_at`,
		src.ID, head, res.Since, res.Months, id.Now()); err != nil {
		return fmt.Errorf("save history cursor: %w", err)
	}
	return nil
}

// planRange picks what to read: nothing (HEAD unchanged), last..HEAD
// (HEAD moved forward) or HEAD (first run, period changed or history
// rewritten). A changed period drops the stored commits of the source first.
func planRange(ctx context.Context, db *sql.DB, src git.Source, cur cursor, head string, now time.Time, res *Result) (string, error) {
	if !cur.found || cur.months != res.Months {
		res.Since = sinceFor(res.Months, now)
		if cur.found {
			if err := dropCommits(ctx, db, src.ID); err != nil {
				return "", err
			}
		}
		return head, nil
	}
	res.Since = cur.since
	if cur.lastSHA == head {
		res.Incremental = true
		return "", nil
	}
	ok, err := isAncestor(ctx, src.Path, cur.lastSHA, head)
	if err != nil || !ok {
		return head, err
	}
	res.Incremental = true
	return cur.lastSHA + ".." + head, nil
}

func readCursor(ctx context.Context, db *sql.DB, sourceID string) (cursor, error) {
	c := cursor{found: true}
	err := db.QueryRowContext(ctx, `SELECT last_sha, since, months FROM history_cursors WHERE source_id = ?`, sourceID).
		Scan(&c.lastSHA, &c.since, &c.months)
	if errors.Is(err, sql.ErrNoRows) {
		return cursor{}, nil
	}
	if err != nil {
		return cursor{}, fmt.Errorf("read history cursor: %w", err)
	}
	return c, nil
}

func dropCommits(ctx context.Context, db *sql.DB, sourceID string) error {
	for _, q := range []string{`DELETE FROM commit_files WHERE source_id = ?`, `DELETE FROM commits WHERE source_id = ?`} {
		if _, err := db.ExecContext(ctx, q, sourceID); err != nil {
			return fmt.Errorf("drop commits: %w", err)
		}
	}
	return nil
}

// isAncestor: exit 1 = not an ancestor, 128 = the old commit is gone (rewritten history).
func isAncestor(ctx context.Context, dir, old, head string) (bool, error) {
	err := gitCmd(ctx, dir, "merge-base", "--is-ancestor", old, head).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && (exit.ExitCode() == 1 || exit.ExitCode() == 128) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("git merge-base: %w", err)
	}
	return true, nil
}

// counts fills the stored commit count and git's own count for comparison.
func counts(ctx context.Context, db *sql.DB, src git.Source, head string, res *Result) error {
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM commits WHERE source_id = ?`, src.ID).Scan(&res.Commits); err != nil {
		return fmt.Errorf("count commits: %w", err)
	}
	args := []string{"rev-list", "--count"}
	if res.Since != "" {
		args = append(args, "--since="+res.Since)
	}
	out, err := gitOut(ctx, src.Path, append(args, head)...)
	if err != nil {
		return err
	}
	res.RevList, err = strconv.Atoi(out)
	return err
}

// readLog streams git log for revRange and writes it in batches. It returns
// the number of newly stored commits and of identities joined by name.
func readLog(ctx context.Context, db *sql.DB, src git.Source, revRange, since string) (added, nameMerges int, err error) {
	// Oldest first: an identity is named after its first name and later
	// emails join it by that name.
	args := []string{"log", "--reverse", "--no-renames", "--numstat", "-z", "--no-show-signature", logFormat}
	if since != "" {
		args = append(args, "--since="+since)
	}
	cmd := gitCmd(ctx, src.Path, append(args, revRange, "--")...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, 0, fmt.Errorf("git log: %w", err)
	}
	ids := newResolver(src.WorkspaceID)
	added, err = writeLog(ctx, db, bufio.NewReaderSize(stdout, 1<<20), src.ID, ids)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait() // the write error is the one to report
		return 0, 0, err
	}
	if err := cmd.Wait(); err != nil {
		return 0, 0, fmt.Errorf("git log: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return added, ids.nameMerges, nil
}

func writeLog(ctx context.Context, db *sql.DB, r *bufio.Reader, sourceID string, ids *resolver) (int, error) {
	added := 0
	batch := make([]logCommit, 0, batchSize)
	for {
		rec, rerr := r.ReadBytes('\x1e')
		if rerr != nil && !errors.Is(rerr, io.EOF) {
			return 0, fmt.Errorf("read git log: %w", rerr)
		}
		rec = bytes.TrimSuffix(rec, []byte{'\x1e'})
		if len(bytes.TrimSpace(rec)) > 0 {
			c, err := parseRecord(rec)
			if err != nil {
				return 0, err
			}
			batch = append(batch, c)
		}
		if len(batch) == batchSize || (rerr != nil && len(batch) > 0) {
			n, err := writeBatch(ctx, db, sourceID, batch, ids)
			if err != nil {
				return 0, err
			}
			added += n
			batch = batch[:0]
		}
		if rerr != nil {
			return added, nil
		}
	}
}

// parseRecord reads "sha\0parents\0email\0name\0date\0message\0" followed by
// "\0\n" and numstat entries "added\tdeleted\tpath\0".
func parseRecord(rec []byte) (logCommit, error) {
	f := strings.SplitN(string(rec), "\x00", 7)
	if len(f) < 6 || len(f[0]) < 7 {
		return logCommit{}, fmt.Errorf("git log: unexpected record %.40q", rec)
	}
	at, err := time.Parse(time.RFC3339, f[4])
	if err != nil {
		return logCommit{}, fmt.Errorf("commit %s date: %w", f[0], err)
	}
	c := logCommit{sha: f[0], email: strings.ToLower(strings.TrimSpace(f[2])), name: strings.TrimSpace(f[3]),
		message: strings.TrimSpace(f[5]), authoredAt: at.UTC(), merge: len(strings.Fields(f[1])) > 1}
	if len(f) == 7 && !c.merge {
		for _, e := range strings.Split(f[6], "\x00") {
			if ns, ok := parseNumstat(strings.TrimLeft(e, "\n")); ok {
				c.files = append(c.files, ns)
			}
		}
	}
	return c, nil
}

func parseNumstat(e string) (numstat, bool) {
	parts := strings.SplitN(e, "\t", 3)
	if len(parts) != 3 || parts[2] == "" {
		return numstat{}, false
	}
	ns := numstat{path: parts[2]}
	if a, err := strconv.ParseInt(parts[0], 10, 64); err == nil {
		ns.added = sql.NullInt64{Int64: a, Valid: true}
	}
	if d, err := strconv.ParseInt(parts[1], 10, 64); err == nil {
		ns.deleted = sql.NullInt64{Int64: d, Valid: true}
	}
	return ns, true
}

// writeBatch stores commits (masked messages) in one transaction and returns
// how many were new. Identities are resolved inside the transaction, which
// holds the database's only connection, so concurrent jobs do not race.
func writeBatch(ctx context.Context, db *sql.DB, sourceID string, batch []logCommit, ids *resolver) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	insC, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO commits (sha, source_id, author_identity, authored_at, message, is_merge, files_changed) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return 0, err
	}
	insF, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO commit_files (source_id, sha, path, added, deleted) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return 0, err
	}
	added := 0
	for _, c := range batch {
		identity, err := ids.resolve(ctx, tx, c.email, c.name)
		if err != nil {
			return 0, err
		}
		msg, _, _ := redact.Text(c.message)
		r, err := insC.ExecContext(ctx, c.sha, sourceID, identity, id.Time(c.authoredAt), msg, c.merge, len(c.files))
		if err != nil {
			return 0, fmt.Errorf("insert commit: %w", err)
		}
		n, err := r.RowsAffected()
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue // already stored
		}
		added++
		for _, f := range c.files {
			if _, err := insF.ExecContext(ctx, sourceID, c.sha, f.path, f.added, f.deleted); err != nil {
				return 0, fmt.Errorf("insert commit file: %w", err)
			}
		}
	}
	return added, tx.Commit()
}
