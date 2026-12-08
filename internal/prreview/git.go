package prreview

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
)

// recentCommits is how far back the recent-author count looks.
const recentCommits = 200

// ReadGit reads what the report needs beyond the impact run, from the
// repository at dir, read-only: the head tree (paths only), the resolved head
// commit and the authors of recent commits on the changed files up to the
// merge base (before the change; author names only, no e-mail).
func ReadGit(ctx context.Context, dir, mergeBase, head string, changed []string) (Extra, error) {
	var x Extra
	sha, err := gitOut(ctx, dir, "rev-parse", "--verify", "--quiet", head+"^{commit}")
	if err != nil {
		return x, err
	}
	x.HeadCommit = strings.TrimSpace(string(sha))
	tree, err := gitOut(ctx, dir, "ls-tree", "-r", "-z", x.HeadCommit)
	if err != nil {
		return x, err
	}
	x.Tree, x.HeadBlobs = parseTree(tree)
	if mergeBase == "" || len(changed) == 0 {
		return x, nil
	}
	args := append([]string{"log", "--no-merges", "--format=%aN", fmt.Sprintf("-n%d", recentCommits), mergeBase, "--"}, changed...)
	log, err := gitOut(ctx, dir, args...)
	if err != nil {
		return x, err
	}
	x.Recent = countAuthors(log)
	return x, nil
}

// parseTree reads `ls-tree -r -z` ("<mode> blob <id>\t<path>\0"): the paths
// and the blob id of each.
func parseTree(raw []byte) ([]string, map[string]string) {
	var paths []string
	blobs := map[string]string{}
	for _, rec := range bytes.Split(raw, []byte{0}) {
		meta, p, ok := bytes.Cut(rec, []byte{'\t'})
		if !ok || len(p) == 0 {
			continue
		}
		paths = append(paths, string(p))
		if f := strings.Fields(string(meta)); len(f) == 3 && f[1] == "blob" {
			blobs[string(p)] = f[2]
		}
	}
	return paths, blobs
}

// countAuthors counts one author name per line, most commits first.
func countAuthors(log []byte) []Committer {
	counts := map[string]int{}
	sc := bufio.NewScanner(bytes.NewReader(log))
	for sc.Scan() {
		if name := strings.TrimSpace(sc.Text()); name != "" {
			counts[name]++
		}
	}
	out := make([]Committer, 0, len(counts))
	for n, c := range counts {
		out = append(out, Committer{Name: n, Commits: c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Commits != out[j].Commits {
			return out[i].Commits > out[j].Commits
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// gitOut runs a read-only git command (no optional locks, no prompt).
func gitOut(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
