// Package git is the local git connector (design §5.2): it registers a local
// repository folder as a source (kind git) and reads trees, blobs and
// submodule pointers. Only read-only git commands are run (rev-parse,
// ls-tree, cat-file, log, config --get / --blob); the repository is never
// changed (no checkout, fetch or index refresh).
package git

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/id"
)

// Source is a registered git source (a row of sources with kind git).
type Source struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Origin      string `json:"origin,omitempty"`
	Enabled     bool   `json:"enabled"`
}

type config struct {
	Path   string `json:"path"`
	Origin string `json:"origin,omitempty"`
}

// run runs a read-only git command in dir and returns stdout.
func run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := command(ctx, dir, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	// No optional locks: git never rewrites the index while we read.
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	return cmd
}

// NotRepoError: path is not inside a git repository (or the folder is gone).
// Err is git's own failure ("fatal: cannot change to ..."), for logs only —
// the API answers NOT_GIT_REPO with the path and the screen words it.
type NotRepoError struct {
	Path string
	Err  error
}

func (e *NotRepoError) Error() string {
	return fmt.Sprintf("%s is not a git repository: %v", e.Path, e.Err)
}
func (e *NotRepoError) Unwrap() error { return e.Err }

// Register adds the repository containing path to the workspace (its top
// level folder). Registering the same folder again returns the existing
// source with created = false.
func Register(ctx context.Context, db *sql.DB, workspaceID, path string) (src Source, created bool, err error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Source{}, false, err
	}
	out, err := run(ctx, abs, "rev-parse", "--show-toplevel")
	if err != nil {
		return Source{}, false, &NotRepoError{Path: path, Err: err}
	}
	top := strings.TrimSpace(string(out))
	existing, err := List(ctx, db)
	if err != nil {
		return Source{}, false, err
	}
	for _, s := range existing {
		if s.Path == top {
			return s, false, nil
		}
	}
	origin, err := originURL(ctx, top)
	if err != nil {
		return Source{}, false, err
	}
	src = Source{ID: id.New(), WorkspaceID: workspaceID, Name: filepath.Base(top), Path: top, Origin: origin, Enabled: true}
	cfg, err := json.Marshal(config{Path: top, Origin: origin})
	if err != nil {
		return Source{}, false, err
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'git', ?, ?)`,
		src.ID, workspaceID, src.Name, string(cfg)); err != nil {
		return Source{}, false, fmt.Errorf("insert source: %w", err)
	}
	return src, true, nil
}

// originURL is remote.origin.url, or "" when the repository has no origin.
func originURL(ctx context.Context, dir string) (string, error) {
	out, err := command(ctx, dir, "config", "--get", "remote.origin.url").Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil // key not set
	}
	if err != nil {
		return "", fmt.Errorf("git config remote.origin.url: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// List returns the git sources, oldest first.
func List(ctx context.Context, db *sql.DB) ([]Source, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, workspace_id, name, config_json, enabled FROM sources WHERE kind = 'git' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		var s Source
		var raw string
		if err := rows.Scan(&s.ID, &s.WorkspaceID, &s.Name, &raw, &s.Enabled); err != nil {
			return nil, err
		}
		var c config
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return nil, fmt.Errorf("source %s config: %w", s.ID, err)
		}
		s.Path, s.Origin = c.Path, c.Origin
		out = append(out, s)
	}
	return out, rows.Err()
}

// Get returns one git source.
func Get(ctx context.Context, db *sql.DB, sourceID string) (Source, error) {
	all, err := List(ctx, db)
	if err != nil {
		return Source{}, err
	}
	for _, s := range all {
		if s.ID == sourceID {
			return s, nil
		}
	}
	return Source{}, fmt.Errorf("git source %s not found", sourceID)
}

// Head returns the HEAD commit sha and its committer date (ISO 8601).
func Head(ctx context.Context, dir string) (sha, committedAt string, err error) {
	out, err := run(ctx, dir, "log", "-1", "--format=%H%x00%cI", "HEAD")
	if err != nil {
		return "", "", err
	}
	sha, committedAt, ok := strings.Cut(strings.TrimSpace(string(out)), "\x00")
	if !ok || sha == "" {
		return "", "", fmt.Errorf("git log: unexpected output for HEAD")
	}
	return sha, committedAt, nil
}

// Entry is one ls-tree item.
type Entry struct {
	Mode string // 100644, 100755, 120000 (symlink), 160000 (submodule)
	Type string // blob or commit
	OID  string
	Size int64 // -1 for submodules
	Path string
}

// Gitlink reports a submodule pointer.
func (e Entry) Gitlink() bool { return e.Mode == "160000" }

// Symlink reports a symbolic link.
func (e Entry) Symlink() bool { return e.Mode == "120000" }

// Tree lists every file of commit recursively (ls-tree -r -z -l).
func Tree(ctx context.Context, dir, commit string) ([]Entry, error) {
	out, err := run(ctx, dir, "ls-tree", "-r", "-z", "-l", "--full-tree", commit)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		e, err := parseEntry(string(rec))
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// parseEntry reads "<mode> <type> <oid> <size>\t<path>" (size is padded, "-" for commits).
func parseEntry(rec string) (Entry, error) {
	meta, path, ok := strings.Cut(rec, "\t")
	f := strings.Fields(meta)
	if !ok || len(f) != 4 {
		return Entry{}, fmt.Errorf("ls-tree: unexpected record %q", rec)
	}
	e := Entry{Mode: f[0], Type: f[1], OID: f[2], Size: -1, Path: path}
	if f[3] != "-" {
		n, err := strconv.ParseInt(f[3], 10, 64)
		if err != nil {
			return Entry{}, fmt.Errorf("ls-tree size %q: %w", f[3], err)
		}
		e.Size = n
	}
	return e, nil
}

// ReadBlobs streams the content of each oid (in order) to fn through one
// `git cat-file --batch` process.
func ReadBlobs(ctx context.Context, dir string, oids []string, fn func(oid string, data []byte) error) error {
	if len(oids) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := command(ctx, dir, "cat-file", "--batch")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("git cat-file: %w", err)
	}
	writeErr := make(chan error, 1)
	go func() { writeErr <- writeOIDs(stdin, oids) }()
	readErr := readBatch(bufio.NewReaderSize(stdout, 1<<20), oids, fn)
	if readErr != nil {
		cancel() // stop git (and unblock the writer) on a callback error
	}
	werr := <-writeErr
	waitErr := cmd.Wait()
	if readErr != nil {
		return readErr
	}
	if werr != nil {
		return fmt.Errorf("git cat-file stdin: %w", werr)
	}
	if waitErr != nil {
		return fmt.Errorf("git cat-file: %w: %s", waitErr, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func writeOIDs(w io.WriteCloser, oids []string) error {
	bw := bufio.NewWriter(w)
	for _, o := range oids {
		if _, err := bw.WriteString(o + "\n"); err != nil {
			_ = w.Close()
			return err
		}
	}
	if err := bw.Flush(); err != nil {
		_ = w.Close()
		return err
	}
	return w.Close()
}

// readBatch reads "<oid> <type> <size>\n<content>\n" records.
func readBatch(r *bufio.Reader, oids []string, fn func(string, []byte) error) error {
	for _, want := range oids {
		header, err := r.ReadString('\n')
		if err != nil {
			return fmt.Errorf("git cat-file: read header for %s: %w", want, err)
		}
		f := strings.Fields(header)
		if len(f) != 3 || f[0] != want {
			return fmt.Errorf("git cat-file: unexpected header %q for %s", strings.TrimSpace(header), want)
		}
		size, err := strconv.Atoi(f[2])
		if err != nil {
			return fmt.Errorf("git cat-file: size %q: %w", f[2], err)
		}
		data := make([]byte, size+1) // content + trailing newline
		if _, err := io.ReadFull(r, data); err != nil {
			return fmt.Errorf("git cat-file: read %s: %w", want, err)
		}
		if err := fn(want, data[:size]); err != nil {
			return err
		}
	}
	return nil
}
