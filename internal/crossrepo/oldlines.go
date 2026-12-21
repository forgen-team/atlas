package crossrepo

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The caller gives line numbers of its own checkout; the index holds the
// commit atlas read, usually older. oldLines maps a range of the checkout to
// the indexed text with git's own diff, so lines added above a function do
// not move the answer to its neighbour.

type hunk struct{ oldStart, oldCount, newStart, newCount int }

var hunkHead = regexp.MustCompile(`(?m)^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

func parseHunks(patch []byte) []hunk {
	var out []hunk
	for _, m := range hunkHead.FindAllSubmatch(patch, -1) {
		num := func(i int) int {
			if len(m[i]) == 0 {
				return 1 // "@@ -5 +5 @@" is one line
			}
			n, _ := strconv.Atoi(string(m[i]))
			return n
		}
		out = append(out, hunk{num(1), num(2), num(3), num(4)})
	}
	return out
}

// oldRange is the indexed range of the checkout lines from–to.
func oldRange(hs []hunk, from, to int) (int, int) {
	shift := 0
	start, end := 0, 0
	mapped := func(line int, last bool) int {
		shift = 0
		for _, h := range hs {
			first, after := h.newStart, h.newStart+h.newCount
			if h.newCount == 0 { // lines were removed after newStart
				first, after = h.newStart+1, h.newStart+1
			}
			if line < first {
				break
			}
			if line < after {
				if h.oldCount == 0 {
					return max(h.oldStart, 1) // added lines: the line they follow
				}
				if last {
					return h.oldStart + h.oldCount - 1
				}
				return h.oldStart
			}
			oldAfter := h.oldStart + h.oldCount
			if h.oldCount == 0 {
				oldAfter = h.oldStart + 1
			}
			shift = oldAfter - after
		}
		return max(line+shift, 1)
	}
	start, end = mapped(from, false), mapped(to, true)
	return start, max(start, end)
}

// checkoutHunks diffs the indexed commit with the files of the checkout at
// dir. ok is false when dir is not a checkout that knows the commit.
func checkoutHunks(ctx context.Context, dir, commit, path string) (hs []hunk, ok bool) {
	if !filepath.IsAbs(dir) || strings.HasPrefix(commit, "-") {
		return nil, false
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-c", "core.fsmonitor=false", "-C", dir, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "-U0", commit, "--", ":(top)"+path)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	var out bytes.Buffer
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return nil, false
	}
	return parseHunks(out.Bytes()), true
}
