package git

import (
	"context"
	"regexp"
	"strings"
)

// Release is a release branch or a version tag a range brought in.
type Release struct {
	Name string `json:"name"` // "release/20261221", "v0.23.3"
	Kind string `json:"kind"` // branch | tag
}

// versionTag is a version tag (v1.2, 0.23.3); deploy tags (dev-…, stg-…)
// and other names are not releases.
var versionTag = regexp.MustCompile(`^v?\d+(\.\d+)+$`)

// Releases are the release branches (release/* on a remote) and version
// tags (local, or origin's under TagsRef) whose commit is in from..to: merged into to, not into from. Newest
// first (by the ref's commit time); a branch on several remotes once.
func Releases(ctx context.Context, dir, from, to string) ([]Release, error) {
	out, err := run(ctx, dir, "for-each-ref", "--sort=-creatordate", "--format=%(refname)",
		"--merged", to, "--no-merged", from, "refs/remotes", "refs/tags", strings.TrimSuffix(TagsRef, "/"))
	if err != nil {
		return nil, err
	}
	list := []Release{}
	seen := map[string]bool{}
	for ref := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		var r Release
		tag, ok := strings.CutPrefix(ref, "refs/tags/")
		if !ok {
			tag, ok = strings.CutPrefix(ref, TagsRef)
		}
		if ok {
			if !versionTag.MatchString(tag) {
				continue
			}
			r = Release{Name: tag, Kind: "tag"}
		} else if rest, ok := strings.CutPrefix(ref, "refs/remotes/"); ok {
			_, branch, ok := strings.Cut(rest, "/")
			if !ok || !strings.HasPrefix(branch, "release/") {
				continue
			}
			r = Release{Name: branch, Kind: "branch"}
		} else {
			continue
		}
		if !seen[r.Kind+r.Name] {
			seen[r.Kind+r.Name] = true
			list = append(list, r)
		}
	}
	return list, nil
}
