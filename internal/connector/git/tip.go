package git

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// Tip is the commit atlas reads from a repository: HEAD, unless HEAD is a
// branch that origin has moved past while the local copy was never pulled
// again (the local branch is an ancestor of origin's) — then origin's commit.
// ERP, 2026-12-10: the backend clone's main was 8 months and 7,504 commits
// behind origin, so every answer was written from April's code. A branch
// with commits of its own (ahead or apart), a detached HEAD or a repository
// without origin keeps HEAD. Nothing in the working tree changes: snapshots
// read git objects only.
//
// base is the branch the owner picked for the repository (Source.Base,
// 2026-12-17): then the tip is origin/<base> — what the team merged — and
// the local branch of that name only when origin has none. A base that
// names neither is an error: reading HEAD instead would record another
// branch's commits as the base's.
func Tip(ctx context.Context, dir, base string) (sha, committedAt string, err error) {
	if base != "" {
		if !ValidBranch(base) {
			return "", "", fmt.Errorf("branch %q is not a branch name", base)
		}
		for _, ref := range []string{"refs/remotes/origin/" + base, "refs/heads/" + base} {
			if sha, at, err := commitOf(ctx, dir, ref); err == nil && sha != "" {
				return sha, at, nil
			}
		}
		return "", "", &NoBaseError{Dir: dir, Base: base}
	}
	if remote := behindOrigin(ctx, dir); remote != "" {
		if sha, at, err := commitOf(ctx, dir, remote); err == nil {
			return sha, at, nil
		}
	}
	return Head(ctx, dir)
}

// behindOrigin names refs/remotes/origin/<branch> when HEAD is <branch> and
// strictly behind it, else "".
func behindOrigin(ctx context.Context, dir string) string {
	out, err := run(ctx, dir, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return "" // detached
	}
	branch, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "refs/heads/")
	if !ok {
		return ""
	}
	remote := "refs/remotes/origin/" + branch
	local, err1 := run(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	far, err2 := run(ctx, dir, "rev-parse", "--verify", "--quiet", remote+"^{commit}")
	if err1 != nil || err2 != nil || strings.TrimSpace(string(local)) == strings.TrimSpace(string(far)) {
		return ""
	}
	if _, err := run(ctx, dir, "merge-base", "--is-ancestor", "HEAD", remote); err != nil {
		return ""
	}
	return remote
}

func commitOf(ctx context.Context, dir, ref string) (sha, committedAt string, err error) {
	out, err := run(ctx, dir, "log", "-1", "--format=%H%x00%cI", ref)
	if err != nil {
		return "", "", err
	}
	sha, committedAt, _ = strings.Cut(strings.TrimSpace(string(out)), "\x00")
	return sha, committedAt, nil
}

// FetchTimeout bounds one fetch (a remote that does not answer must not hold
// the collection up).
const FetchTimeout = 2 * time.Minute

// Fetch updates origin's remote-tracking branches (no tags, no submodules)
// so Tip can see how far origin has moved. It only writes under
// refs/remotes and the object store, never the working tree, the index or a
// local branch. A repository without origin is left alone (nil). It never
// prompts: no terminal, and ssh in batch mode unless the user set their own
// GIT_SSH_COMMAND. ATLAS_NO_FETCH=1 turns it off.
func Fetch(ctx context.Context, dir string) error {
	if os.Getenv("ATLAS_NO_FETCH") == "1" {
		return nil
	}
	if _, err := run(ctx, dir, "remote", "get-url", "origin"); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	// --prune: a branch deleted on origin is dropped from refs/remotes too, or a
	// new branch under its name ("release" → "release/x") fails the whole fetch
	// with a refname conflict and the source is never marked checked.
	cmd := command(ctx, dir, "fetch", "--quiet", "--prune", "--no-tags", "--no-recurse-submodules", "origin")
	if os.Getenv("GIT_SSH_COMMAND") == "" {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=15")
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return &FetchError{Dir: dir, Err: err, Output: strings.TrimSpace(string(out))}
	}
	return nil
}

// FetchError is a failed fetch; callers log it and go on with what is local.
type FetchError struct {
	Dir    string
	Err    error
	Output string
}

func (e *FetchError) Error() string {
	return "git fetch " + e.Dir + ": " + e.Err.Error() + ": " + e.Output
}
func (e *FetchError) Unwrap() error { return e.Err }

// HasCommit reports whether the repository's object store holds commit.
func HasCommit(ctx context.Context, dir, commit string) bool {
	_, err := run(ctx, dir, "cat-file", "-e", commit+"^{commit}")
	return err == nil
}

// NoBaseError: the base branch is neither on origin nor local.
type NoBaseError struct {
	Dir  string
	Base string
}

func (e *NoBaseError) Error() string {
	return fmt.Sprintf("%s: branch %s is neither on origin nor local", e.Dir, e.Base)
}
