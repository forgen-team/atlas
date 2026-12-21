package impact

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/i18n"
)

// ErrBadInput is a user error (unknown source, bad revision, nothing found).
var ErrBadInput = errors.New("impact: bad input")

func badInput(key string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadInput, i18n.T(key, args...))
}

// gitRun runs a read-only git command in dir (no optional locks, no prompt):
// the target repository is never changed.
func gitRun(ctx context.Context, dir string, args ...string) ([]byte, error) {
	// core.quotePath=false keeps non-ASCII paths (한글 파일 이름) as they are
	// instead of "\354\210…" quoted octal, which would not match the index.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotePath=false", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// findSource resolves a git source by id or name.
func findSource(ctx context.Context, db *sql.DB, ref string) (git.Source, error) {
	list, err := git.List(ctx, db)
	if err != nil {
		return git.Source{}, err
	}
	for _, s := range list {
		if s.ID == ref || s.Name == ref {
			return s, nil
		}
	}
	return git.Source{}, badInput("srv.impact.bad.git_source", ref)
}

// checkRev refuses revisions git would read as options.
func checkRev(r string) error {
	if r == "" || strings.HasPrefix(r, "-") || strings.ContainsAny(r, " \t\n") {
		return badInput("srv.impact.bad.revision", r)
	}
	return nil
}

// gitDiff lists the files changed on head since the merge base of base and
// head (git diff base...head) with the changed line ranges on the head side.
func gitDiff(ctx context.Context, src git.Source, base, head string) (*DiffInfo, error) {
	for _, r := range []string{base, head} {
		if err := checkRev(r); err != nil {
			return nil, err
		}
	}
	info := &DiffInfo{Source: src.Name, Base: base, Head: head}
	mb, err := gitRun(ctx, src.Path, "merge-base", base, head)
	if err != nil {
		return nil, badInput("srv.impact.bad.merge_base", src.Name, base, head, err)
	}
	info.MergeBase = strings.TrimSpace(string(mb))
	status, err := gitRun(ctx, src.Path, "diff", "--no-color", "--no-ext-diff", "-M", "--raw", info.MergeBase, head, "--")
	if err != nil {
		return nil, err
	}
	patch, err := gitRun(ctx, src.Path, "diff", "--no-color", "--no-ext-diff", "-M", "-U0", info.MergeBase, head, "--")
	if err != nil {
		return nil, err
	}
	ranges := hunkRanges(patch)
	shown, err := gitRun(ctx, src.Path, "diff", "--no-color", "--no-ext-diff", "-M", "-U3", info.MergeBase, head, "--")
	if err != nil {
		return nil, err
	}
	texts := patches(shown)
	for _, f := range parseRaw(status) {
		f.Ranges = ranges[f.Path]
		if role := filerole.Of(f.Path); role == filerole.Code || role == filerole.Config {
			f.Patch = texts[f.Path]
		}
		info.Files = append(info.Files, f)
	}
	return info, nil
}

// parseRaw reads git diff --raw lines (":old new sha sha M\tpath",
// ":… R100\told\tnew", new path kept). A gitlink (mode 160000 on either
// side) is a submodule pointer, not a file of this repository.
func parseRaw(out []byte) []DiffFile {
	var files []DiffFile
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		parts := strings.Split(sc.Text(), "\t")
		if len(parts) < 2 {
			continue
		}
		meta := strings.Fields(strings.TrimPrefix(parts[0], ":"))
		if len(meta) < 5 || meta[4] == "" {
			continue
		}
		f := DiffFile{Status: meta[4][:1], Path: parts[len(parts)-1]}
		f.Submodule = meta[0] == "160000" || meta[1] == "160000"
		files = append(files, f)
	}
	return files
}

// hunkRanges maps each new path of a -U0 patch to its changed line ranges on
// the new side; a pure deletion is the line after which lines were removed.
func hunkRanges(patch []byte) map[string][][2]int {
	out := map[string][][2]int{}
	cur := ""
	sc := bufio.NewScanner(bytes.NewReader(patch))
	sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "+++ "):
			cur = strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")
			if cur == "/dev/null" {
				cur = ""
			}
		case strings.HasPrefix(line, "--- a/") && cur == "":
			// deleted file: keep its old path until the +++ line says otherwise
			cur = strings.TrimPrefix(line, "--- a/")
		case strings.HasPrefix(line, "@@ ") && cur != "":
			if r, ok := parseHunk(line); ok {
				out[cur] = append(out[cur], r)
			}
		case strings.HasPrefix(line, "diff --git "):
			cur = ""
		}
	}
	return out
}

// parseHunk reads "@@ -a,b +c,d @@" into the new-side range [c, c+d-1].
func parseHunk(line string) ([2]int, bool) {
	f := strings.Fields(line)
	if len(f) < 3 || !strings.HasPrefix(f[2], "+") {
		return [2]int{}, false
	}
	start, count := f[2][1:], "1"
	if i := strings.IndexByte(start, ','); i >= 0 {
		start, count = start[:i], start[i+1:]
	}
	s, err1 := strconv.Atoi(start)
	n, err2 := strconv.Atoi(count)
	if err1 != nil || err2 != nil {
		return [2]int{}, false
	}
	if n == 0 {
		return [2]int{max(s, 1), max(s, 1)}, true
	}
	return [2]int{s, s + n - 1}, true
}
