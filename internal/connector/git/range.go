package git

import (
	"context"
	"strconv"
	"strings"
)

// Commit is one commit of a range (newest first).
type Commit struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
	Author  string `json:"author"`
	At      string `json:"at"`
}

// Commits lists the commits reachable from to and not from from (from..to),
// newest first, at most max, and how many there are in all. Merge commits
// are kept: on a base branch they are how work arrives.
func Commits(ctx context.Context, dir, from, to string, max int) ([]Commit, int, error) {
	rng := from + ".." + to
	out, err := run(ctx, dir, "rev-list", "--count", rng)
	if err != nil {
		return nil, 0, err
	}
	total, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	out, err = run(ctx, dir, "log", "--no-color", "--format=%H%x00%s%x00%an%x00%cI", "-n", strconv.Itoa(max), rng)
	if err != nil {
		return nil, 0, err
	}
	list := []Commit{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "\x00")
		if len(f) != 4 {
			continue
		}
		list = append(list, Commit{SHA: f[0], Subject: f[1], Author: f[2], At: f[3]})
	}
	return list, total, nil
}

// Subjects lists the subjects of the commits in from..to that touched paths
// (all of them when paths is empty), newest first, at most max, without
// repeats and without the boilerplate of merges ("Merge branch …", "Merge
// pull request #n from …") that says nothing about the change.
func Subjects(ctx context.Context, dir, from, to string, paths []string, max int) ([]string, error) {
	rng := to
	if from != "" {
		rng = from + ".." + to
	}
	args := []string{"log", "--no-color", "--format=%s", "-n", strconv.Itoa(max * 4), rng}
	if len(paths) > 0 {
		args = append(append(args, "--"), paths...)
	}
	out, err := run(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	list := []string{}
	seen := map[string]bool{}
	for _, s := range strings.Split(string(out), "\n") {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] || mergeNoise(s) {
			continue
		}
		seen[s] = true
		list = append(list, s)
		if len(list) >= max {
			break
		}
	}
	return list, nil
}

func mergeNoise(s string) bool {
	for _, p := range []string{"Merge branch ", "Merge remote-tracking branch ", "Merge pull request #", "Merged in ", "Merge tag "} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
