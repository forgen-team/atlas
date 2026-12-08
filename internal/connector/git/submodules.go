package git

import (
	"bytes"
	"context"
	"path"
	"strings"
)

// Submodule is one submodule pointer of a snapshot (snapshots.submodules_json).
type Submodule struct {
	Path   string `json:"path"`
	Commit string `json:"commit"`
	URL    string `json:"url,omitempty"`
	// LinkedSourceID is the registered git source holding the submodule's repository, if any.
	LinkedSourceID string `json:"linkedSourceId,omitempty"`
}

// Submodules returns the gitlink entries of a tree with their URL from the
// commit's own .gitmodules (read with `git config --blob`, so the working
// tree is not consulted).
func Submodules(ctx context.Context, dir, commit string, entries []Entry) ([]Submodule, error) {
	subs := []Submodule{}
	hasModules := false
	for _, e := range entries {
		if e.Gitlink() {
			subs = append(subs, Submodule{Path: e.Path, Commit: e.OID})
		}
		if e.Path == ".gitmodules" {
			hasModules = true
		}
	}
	if len(subs) == 0 || !hasModules {
		return subs, nil
	}
	out, err := run(ctx, dir, "config", "--blob", commit+":.gitmodules", "-z", "--get-regexp", `^submodule\..*\.(path|url)$`)
	if err != nil {
		return nil, err
	}
	urls := modulesURLByPath(out)
	for i := range subs {
		subs[i].URL = urls[subs[i].Path]
	}
	return subs, nil
}

// modulesURLByPath reads `config -z --get-regexp` output: records
// "submodule.<name>.<key>\n<value>\0".
func modulesURLByPath(out []byte) map[string]string {
	pathOf, urlOf := map[string]string{}, map[string]string{}
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		key, value, ok := strings.Cut(string(rec), "\n")
		if !ok {
			continue
		}
		name, ok := strings.CutPrefix(key, "submodule.")
		if !ok {
			continue
		}
		if n, ok := strings.CutSuffix(name, ".path"); ok {
			pathOf[n] = value
		} else if n, ok := strings.CutSuffix(name, ".url"); ok {
			urlOf[n] = value
		}
	}
	byPath := map[string]string{}
	for name, p := range pathOf {
		byPath[p] = urlOf[name]
	}
	return byPath
}

// Link fills LinkedSourceID: a submodule links to another registered source
// whose origin URL matches its URL (ignoring scheme, user, ".git", case), or
// failing that whose repository name (origin's last segment, else the
// folder name) matches the URL's last segment.
func Link(subs []Submodule, self string, sources []Source) {
	for i := range subs {
		subs[i].LinkedSourceID = ""
		if subs[i].URL == "" {
			continue
		}
		want := NormalizeURL(subs[i].URL)
		var byName string
		for _, s := range sources {
			if s.ID == self {
				continue
			}
			if s.Origin != "" && NormalizeURL(s.Origin) == want {
				subs[i].LinkedSourceID = s.ID
				break
			}
			if byName == "" && repoName(s) == path.Base(want) {
				byName = s.ID
			}
		}
		if subs[i].LinkedSourceID == "" {
			subs[i].LinkedSourceID = byName
		}
	}
}

func repoName(s Source) string {
	if s.Origin != "" {
		return path.Base(NormalizeURL(s.Origin))
	}
	return strings.ToLower(s.Name)
}

// NormalizeURL makes git URLs comparable: "git@host:org/repo.git",
// "ssh://git@host/org/repo" and "https://user@host/org/repo.git/" all become
// "host/org/repo".
func NormalizeURL(u string) string {
	u = strings.ToLower(strings.TrimSpace(u))
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
	} else if at := strings.Index(u, "@"); at >= 0 {
		// scp-like: user@host:path
		if host, rest, ok := strings.Cut(u[at+1:], ":"); ok {
			u = host + "/" + rest
		}
	}
	if at := strings.Index(u, "@"); at >= 0 && at < strings.IndexByte(u+"/", '/') {
		u = u[at+1:]
	}
	u = strings.TrimSuffix(strings.TrimSuffix(u, "/"), ".git")
	return u
}
