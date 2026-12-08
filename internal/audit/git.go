package audit

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// Git reads what the checks need from a local clone.
type Git interface {
	// Changes returns, for each commit, its parents and the files it changed
	// against its first parent (a merge commit: the whole pull request).
	Changes(ctx context.Context, dir string, shas []string) (map[string]Change, error)
	// Commits lists the commits reachable from head but not from base.
	Commits(ctx context.Context, dir, base, head string) ([]string, error)
}

// Change is one commit's first-parent diff.
type Change struct {
	Parents []string
	Files   []FileChange
}

// FileChange is a changed path and its changed line count (added + deleted; 0 for binary).
type FileChange struct {
	Path  string
	Lines int
}

type execGit struct{}

func gitCmd(ctx context.Context, dir string, stdin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotePath=false", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func (execGit) Changes(ctx context.Context, dir string, shas []string) (map[string]Change, error) {
	out := map[string]Change{}
	if len(shas) == 0 {
		return out, nil
	}
	// --ignore-missing: a commit not in this clone is skipped, not an error.
	raw, err := gitCmd(ctx, dir, strings.Join(shas, "\n")+"\n", "log", "--no-walk=unsorted", "--ignore-missing", "--format=%H %P", "--stdin")
	if err != nil {
		return nil, err
	}
	var pairs []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 { // root commit or empty line: nothing to diff against
			continue
		}
		out[f[0]] = Change{Parents: f[1:]}
		pairs = append(pairs, f[0]+" "+f[1])
	}
	if len(pairs) == 0 {
		return out, nil
	}
	raw, err = gitCmd(ctx, dir, strings.Join(pairs, "\n")+"\n", "diff-tree", "--stdin", "-r", "--numstat", "--no-renames")
	if err != nil {
		return nil, err
	}
	parseDiffTree(raw, out)
	return out, nil
}

// parseDiffTree reads "<sha>" header lines followed by numstat lines.
func parseDiffTree(raw []byte, into map[string]Change) {
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	cur := ""
	for sc.Scan() {
		line := sc.Text()
		if _, ok := into[line]; ok { // a header (numstat lines always hold tabs)
			cur = line
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if cur == "" || len(parts) != 3 {
			continue
		}
		added, _ := strconv.Atoi(parts[0]) // "-" for binary → 0
		deleted, _ := strconv.Atoi(parts[1])
		c := into[cur]
		c.Files = append(c.Files, FileChange{Path: unquote(parts[2]), Lines: added + deleted})
		into[cur] = c
	}
}

// unquote undoes git's C-style quoting of unusual paths.
func unquote(p string) string {
	if len(p) >= 2 && p[0] == '"' && p[len(p)-1] == '"' {
		if s, err := strconv.Unquote(p); err == nil {
			return s
		}
	}
	return p
}

func (execGit) Commits(ctx context.Context, dir, base, head string) ([]string, error) {
	raw, err := gitCmd(ctx, dir, "", "rev-list", "--no-merges", head, "^"+base)
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(raw)), nil
}
