// Package collector finds the git folders under some roots (Scan, used by
// `atlas init`) and names the stages of a collect run. Built with -tags
// witems it is also the Mac side of the Witems link (config.go).
package collector

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/i18n"
)

// Repo is one git folder the Mac has (metadata only).
type Repo struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	Origin       string `json:"origin,omitempty"`
	Branch       string `json:"branch,omitempty"`
	LastCommitAt string `json:"lastCommitAt,omitempty"`
	// Branches are the newest local and origin branches (at most
	// InventoryBranches) — the Witems branch picker reads them: the server
	// copy has no repository to list them from. Only the collector fills them.
	Branches []string `json:"branches,omitempty"`
	// DefaultBranch is the folder's default branch (git.DefaultBranch: the
	// base of a branch comparison when none is given). Collector only, too.
	DefaultBranch string `json:"defaultBranch,omitempty"`
}

// InventoryBranches is how many branches of a folder go up with the list.
const InventoryBranches = 50

// Branches lists the newest local and origin branches of a git folder (names only).
func Branches(ctx context.Context, path string, limit int) []string {
	out := []string{}
	for _, line := range strings.Split(gitOut(ctx, path, "for-each-ref", "--sort=-committerdate", "--format=%(refname:short)", "refs/heads", "refs/remotes/origin"), "\n") {
		if line == "" || line == "origin/HEAD" || line == "origin" {
			continue
		}
		out = append(out, line)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// ScanDepth is how deep under a root a git folder is looked for
// (~/repo/erp/internal-erp-backend is depth 2).
const ScanDepth = 3

// skipDirs are never entered.
var skipDirs = map[string]bool{"node_modules": true, "vendor": true}

// Scan lists the git repositories under the roots (depth 1..ScanDepth). A
// repository's own subfolders are not entered (submodules stay part of their
// parent); worktrees and submodule checkouts (.git as a file) are left out,
// as are hidden folders. Only metadata is read — never file contents.
func Scan(ctx context.Context, roots []string) []Repo {
	out := []Repo{}
	seen := map[string]bool{}
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > ScanDepth || ctx.Err() != nil {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || strings.HasPrefix(name, ".") || skipDirs[name] {
				continue
			}
			path := filepath.Join(dir, name)
			if st, err := os.Stat(filepath.Join(path, ".git")); err == nil {
				if st.IsDir() && !seen[path] {
					seen[path] = true
					out = append(out, describe(ctx, path))
				}
				continue
			}
			walk(path, depth+1)
		}
	}
	for _, r := range roots {
		walk(r, 1)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func describe(ctx context.Context, path string) Repo {
	r := Repo{Name: filepath.Base(path), Path: path}
	r.Origin = cleanOrigin(gitOut(ctx, path, "config", "--get", "remote.origin.url"))
	if head := gitOut(ctx, path, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); head != "" {
		r.Branch = strings.TrimPrefix(head, "origin/")
	} else {
		r.Branch = gitOut(ctx, path, "symbolic-ref", "--quiet", "--short", "HEAD")
	}
	r.LastCommitAt = gitOut(ctx, path, "log", "-1", "--format=%cI")
	return r
}

func gitOut(ctx context.Context, dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// cleanOrigin drops a user name or password from an https remote (a token
// pasted into the URL must not leave the Mac).
func cleanOrigin(raw string) string {
	if !strings.Contains(raw, "://") {
		return raw // scp form (git@host:path) carries no secret
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User = nil
	return u.String()
}

// DefaultRoot is the folder scanned when collector.json names none.
const DefaultRoot = "~/repo"

// ExpandRoots resolves ~ and makes the roots absolute (DefaultRoot when none).
func ExpandRoots(roots []string, home string) ([]string, error) {
	if len(roots) == 0 {
		roots = []string{DefaultRoot}
	}
	out := []string{}
	seen := map[string]bool{}
	for _, r := range roots {
		r = strings.TrimSpace(r)
		if r == "~" || strings.HasPrefix(r, "~/") {
			if home == "" {
				return nil, errors.New(i18n.T("srv.collector.no_home"))
			}
			r = filepath.Join(home, strings.TrimPrefix(r, "~"))
		}
		if !filepath.IsAbs(r) {
			return nil, errors.New(i18n.T("srv.collector.not_abs", r))
		}
		r = filepath.Clean(r)
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out, nil
}
