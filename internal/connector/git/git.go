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
	// Base is the branch atlas reads (the owner picks it per repository,
	// 2026-12-17): Tip reads origin/<Base>. Empty keeps HEAD's rule.
	Base    string `json:"base,omitempty"`
	Enabled bool   `json:"enabled"`
}

type config struct {
	Path   string `json:"path"`
	Origin string `json:"origin,omitempty"`
	Base   string `json:"base,omitempty"`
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
		s.Path, s.Origin, s.Base = c.Path, c.Origin, c.Base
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

// DefaultBranch is the branch a comparison starts from when none is given:
// what origin/HEAD points at, else main, else master ("" when none exists).
// A branch that exists locally is named as is; one only on origin keeps its
// "origin/" prefix so git can still resolve it.
func DefaultBranch(ctx context.Context, dir string) string {
	exists := func(ref string) bool {
		_, err := run(ctx, dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
		return err == nil
	}
	// behind: the local branch is an older point of origin's — a clone whose
	// main was never pulled again (ERP: 8 months, thousands of commits)
	behind := func(name string) bool {
		local, err1 := run(ctx, dir, "rev-parse", "refs/heads/"+name)
		remote, err2 := run(ctx, dir, "rev-parse", "refs/remotes/origin/"+name)
		if err1 != nil || err2 != nil || strings.TrimSpace(string(local)) == strings.TrimSpace(string(remote)) {
			return false
		}
		_, err := run(ctx, dir, "merge-base", "--is-ancestor", "refs/heads/"+name, "refs/remotes/origin/"+name)
		return err == nil
	}
	pick := func(name string) string {
		switch {
		case exists("refs/heads/"+name) && !behind(name):
			return name
		case exists("refs/remotes/origin/" + name):
			return "origin/" + name
		case exists("refs/heads/" + name):
			return name
		}
		return ""
	}
	if out, err := run(ctx, dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if b := pick(strings.TrimPrefix(strings.TrimSpace(string(out)), "origin/")); b != "" {
			return b
		}
	}
	for _, name := range []string{"main", "master"} {
		if b := pick(name); b != "" {
			return b
		}
	}
	return ""
}

// SetBase stores the branch the source is read from ("" = HEAD's rule).
// It reports whether the value changed.
func SetBase(ctx context.Context, db *sql.DB, sourceID, base string) (bool, error) {
	base = strings.TrimPrefix(strings.TrimSpace(base), "origin/")
	if base != "" && !ValidBranch(base) {
		return false, fmt.Errorf("branch %q is not a branch name", base)
	}
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT config_json FROM sources WHERE id = ? AND kind = 'git'`, sourceID).Scan(&raw); err != nil {
		return false, fmt.Errorf("git source %s: %w", sourceID, err)
	}
	var c config
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return false, fmt.Errorf("source %s config: %w", sourceID, err)
	}
	if c.Base == base {
		return false, nil
	}
	c.Base = base
	cfg, err := json.Marshal(c)
	if err != nil {
		return false, err
	}
	if _, err := db.ExecContext(ctx, `UPDATE sources SET config_json = ? WHERE id = ?`, string(cfg), sourceID); err != nil {
		return false, fmt.Errorf("update source: %w", err)
	}
	return true, nil
}

// ValidBranch keeps a branch name to what git allows in a ref and cannot be
// read as an option or a range ("-x", "a..b").
func ValidBranch(b string) bool {
	if b == "" || len(b) > 200 || strings.HasPrefix(b, "-") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") ||
		strings.Contains(b, "..") || strings.HasSuffix(b, ".lock") || strings.Contains(b, "@{") {
		return false
	}
	for _, r := range b {
		if r <= ' ' || r == 0x7f || strings.ContainsRune("~^:?*[\\", r) {
			return false
		}
	}
	return true
}
