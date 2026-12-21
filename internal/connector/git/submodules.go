package git

import (
	"bytes"
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Submodule is one submodule pointer of a snapshot (snapshots.submodules_json).
type Submodule struct {
	Path   string `json:"path"`
	Commit string `json:"commit"`
	URL    string `json:"url,omitempty"`
	// LinkedSourceID is the registered git source holding the submodule's repository, if any.
	LinkedSourceID string `json:"linkedSourceId,omitempty"`
	// Embedded: no source holds it, so its files at Commit were read from the
	// parent clone's own copy of the submodule and stored in the parent's
	// snapshot under Path (the code the parent builds with).
	Embedded bool `json:"embedded,omitempty"`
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

// LocalDir returns a directory git can read the submodule's objects from
// inside the parent clone: the checked-out submodule folder, else the
// parent's .git/modules/<path>; "" when the submodule was never cloned.
// An empty, uninitialised submodule folder resolves to the parent
// repository, so the folder only counts when it is its own top level.
func LocalDir(ctx context.Context, parent string, sub Submodule) string {
	work := filepath.Join(parent, filepath.FromSlash(sub.Path))
	if out, err := run(ctx, work, "rev-parse", "--show-toplevel"); err == nil && samePath(strings.TrimSpace(string(out)), work) {
		return work
	}
	out, err := run(ctx, parent, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return ""
	}
	modules := filepath.Join(strings.TrimSpace(string(out)), "modules")
	mod := filepath.Join(modules, filepath.FromSlash(sub.Path))
	if st, err := os.Stat(mod); err == nil && st.IsDir() {
		if _, err := run(ctx, mod, "rev-parse", "--git-dir"); err == nil {
			return mod
		}
	}
	// The snapshot's commit may keep the submodule at another path than the
	// local checkout did (2026-12-10: origin moved src/submodules/x to
	// apps/erp/src/submodules/x; .git/modules still had the old path).
	// Find it by its remote instead.
	return moduleByURL(ctx, modules, sub.URL)
}

// moduleByURL finds the submodule git dir under modules whose origin is
// url (compared by repoKey); "" when none or url is empty.
func moduleByURL(ctx context.Context, modules, url string) string {
	want := repoKey(url)
	if want == "" {
		return ""
	}
	found := ""
	_ = filepath.WalkDir(modules, func(p string, d os.DirEntry, err error) error {
		if err != nil || found != "" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			return nil
		}
		if _, err := os.Stat(filepath.Join(p, "HEAD")); err != nil {
			return nil
		}
		if o, err := run(ctx, p, "config", "--get", "remote.origin.url"); err == nil && repoKey(strings.TrimSpace(string(o))) == want {
			found = p
			return filepath.SkipAll
		}
		// A git dir: its own modules/ may hold nested submodules.
		if st, err := os.Stat(filepath.Join(p, "modules")); err == nil && st.IsDir() && p != modules {
			return nil
		}
		return filepath.SkipDir
	})
	return found
}

// repoKey is "<owner>/<name>" of a git remote, lower case, without
// scheme, host or .git: ssh, scp-like and https remotes of one repository
// compare equal.
func repoKey(url string) string {
	u := strings.ToLower(strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(url), "/"), ".git"))
	if u == "" {
		return ""
	}
	u = strings.ReplaceAll(u, ":", "/")
	parts := strings.Split(u, "/")
	var keep []string
	for _, p := range parts {
		if p != "" {
			keep = append(keep, p)
		}
	}
	if len(keep) < 2 {
		return ""
	}
	return keep[len(keep)-2] + "/" + keep[len(keep)-1]
}

func samePath(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}
