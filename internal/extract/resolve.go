package extract

import (
	"path"
	"sort"
	"strings"
)

// fileSet is the file list of one snapshot plus what module resolution needs.
type fileSet struct {
	snapshotID, sourceID string
	ids                  map[string]int64 // path → files.id
	configs              map[string]*tsconfig
	configDirs           map[string][]*tsconfig // dir → configs to try, in order
	pkgs                 []*pkgInfo             // by name, longest first
	pkgByDir             map[string]*pkgInfo
	subs                 []subLink
}

// subLink is a submodule path of this snapshot and, when it is a registered
// source, that source's latest snapshot.
type subLink struct {
	path, commit string
	linked       *fileSet
	linkedCommit string
}

// resolution is where an import specifier leads.
type resolution struct {
	status string   // ok | external | unresolved | unlinked
	via    string   // relative | alias | baseUrl | package | heuristic
	fs     *fileSet // owner of the target (another snapshot for submodules)
	path   string
	id     int64
	sub    *subLink // set when the target is inside a submodule
}

const (
	resOK         = "ok"
	resExternal   = "external"
	resUnresolved = "unresolved"
	resUnlinked   = "unlinked"
)

// indexConfigs fills configDirs: per directory tsconfig.json, jsconfig.json,
// the configs tsconfig.json references, then other tsconfig.*.json.
func (fs *fileSet) indexConfigs() {
	fs.configDirs = map[string][]*tsconfig{}
	byDir := map[string][]string{}
	for p := range fs.configs {
		d := cleanJoin(path.Dir(p))
		byDir[d] = append(byDir[d], p)
	}
	for d, list := range byDir {
		sort.Slice(list, func(i, j int) bool {
			return configRank(list[i]) < configRank(list[j]) || configRank(list[i]) == configRank(list[j]) && list[i] < list[j]
		})
		var out []*tsconfig
		seen := map[string]bool{}
		add := func(p string) {
			if c := fs.configs[p]; c != nil && !seen[p] {
				seen[p] = true
				out = append(out, c)
			}
		}
		for _, p := range list {
			add(p)
			for _, r := range fs.configs[p].refs {
				add(r)
			}
		}
		fs.configDirs[d] = out
	}
}

func configRank(p string) int {
	switch path.Base(p) {
	case "tsconfig.json":
		return 0
	case "jsconfig.json":
		return 1
	}
	return 2
}

func (fs *fileSet) addPackages(list []*pkgInfo) {
	fs.pkgByDir = map[string]*pkgInfo{}
	for _, p := range list {
		fs.pkgByDir[p.dir] = p
		if p.name != "" {
			fs.pkgs = append(fs.pkgs, p)
		}
	}
	fs.sortPkgs()
}

// sortPkgs orders packages longest name first (so "a/b" wins over "a").
func (fs *fileSet) sortPkgs() {
	sort.SliceStable(fs.pkgs, func(i, j int) bool { return len(fs.pkgs[i].name) > len(fs.pkgs[j].name) })
}

// configsFor returns the configs of the nearest directory that has any.
func (fs *fileSet) configsFor(file string) []*tsconfig {
	for d := cleanJoin(path.Dir(file)); ; d = cleanJoin(path.Dir(d)) {
		if cs := fs.configDirs[d]; len(cs) > 0 {
			return cs
		}
		if d == "" {
			return nil
		}
	}
}

// nearestPkg returns the package.json nearest to file (nil if none).
func (fs *fileSet) nearestPkg(file string) *pkgInfo {
	for d := cleanJoin(path.Dir(file)); ; d = cleanJoin(path.Dir(d)) {
		if p := fs.pkgByDir[d]; p != nil {
			return p
		}
		if d == "" {
			return nil
		}
	}
}

// resolve finds the file an import specifier in file from refers to.
func (fs *fileSet) resolve(from, spec string) resolution {
	if i := strings.IndexByte(spec, '?'); i >= 0 {
		spec = spec[:i] // vite ?raw / ?url
	}
	switch {
	case spec == "." || spec == ".." || strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../"):
		return fs.locate(cleanJoin(path.Dir(from), spec), "relative")
	case strings.HasPrefix(spec, "/"):
		return fs.locate(cleanJoin(spec[1:]), "relative")
	}
	if r, matched := fs.viaConfigs(from, spec); matched {
		return r
	}
	if r, ok := fs.viaPackages(spec); ok {
		return r
	}
	if rest, ok := cutAny(spec, "@/", "~/"); ok {
		root := ""
		if p := fs.nearestPkg(from); p != nil {
			root = p.dir
		}
		r := fs.locate(cleanJoin(root, "src", rest), "heuristic")
		if r.status == resOK || r.status == resUnlinked {
			return r
		}
		return resolution{status: resUnresolved, via: "heuristic"}
	}
	return resolution{status: resExternal}
}

func cutAny(s string, prefixes ...string) (string, bool) {
	for _, p := range prefixes {
		if rest, ok := strings.CutPrefix(s, p); ok {
			return rest, true
		}
	}
	return "", false
}

// viaConfigs tries tsconfig paths then baseUrl. matched reports whether a
// paths pattern matched (then a miss is unresolved, not external).
func (fs *fileSet) viaConfigs(from, spec string) (resolution, bool) {
	matched := false
	for _, cfg := range fs.configsFor(from) {
		for _, rule := range cfg.paths {
			star, ok := rule.match(spec)
			if !ok {
				continue
			}
			matched = true
			for _, t := range rule.targets {
				if r := fs.locate(strings.ReplaceAll(t, "*", star), "alias"); r.status == resOK || r.status == resUnlinked {
					return r, true
				}
			}
		}
		if cfg.hasBase {
			if r := fs.locate(cleanJoin(cfg.baseURL, spec), "baseUrl"); r.status == resOK || r.status == resUnlinked {
				return r, true
			}
		}
	}
	if matched {
		return resolution{status: resUnresolved, via: "alias"}, true
	}
	return resolution{}, false
}

// viaPackages resolves a workspace package name (monorepo package.json, or
// a linked submodule's root package.json).
func (fs *fileSet) viaPackages(spec string) (resolution, bool) {
	for _, p := range fs.pkgs {
		if spec != p.name && !strings.HasPrefix(spec, p.name+"/") {
			continue
		}
		sub := strings.TrimPrefix(strings.TrimPrefix(spec, p.name), "/")
		key := "."
		if sub != "" {
			key = "./" + sub
		}
		var cands []string
		cands = append(cands, exportTargets(p.exports, key, p.dir)...)
		if sub == "" {
			cands = append(cands, p.entries...)
		}
		cands = append(cands, cleanJoin(p.dir, sub), cleanJoin(p.dir, "src", sub))
		for _, c := range cands {
			if r := fs.locate(c, "package"); r.status == resOK || r.status == resUnlinked {
				return r, true
			}
		}
		return resolution{status: resUnresolved, via: "package"}, true
	}
	return resolution{}, false
}

// locate maps a repo-relative base path to a file, crossing into a linked
// submodule snapshot when the path is under a submodule.
func (fs *fileSet) locate(base, via string) resolution {
	for i := range fs.subs {
		s := &fs.subs[i]
		rel, ok := underDir(base, s.path)
		if !ok {
			continue
		}
		if s.linked == nil {
			return resolution{status: resUnlinked, via: via, sub: s}
		}
		if p, ok := s.linked.probe(rel); ok {
			return resolution{status: resOK, via: via, fs: s.linked, path: p, id: s.linked.ids[p], sub: s}
		}
		return resolution{status: resUnresolved, via: via, sub: s}
	}
	if p, ok := fs.probe(base); ok {
		return resolution{status: resOK, via: via, fs: fs, path: p, id: fs.ids[p]}
	}
	return resolution{status: resUnresolved, via: via}
}

func underDir(p, dir string) (string, bool) {
	if p == dir {
		return "", true
	}
	rest, ok := strings.CutPrefix(p, dir+"/")
	return rest, ok
}

// resolveExts is the extension probe order (TypeScript bundler resolution + .vue).
var resolveExts = []string{".ts", ".tsx", ".d.ts", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts", ".vue", ".json"}

// jsToTS maps an emitted extension to the sources it may come from.
var jsToTS = map[string][]string{".js": {".ts", ".tsx"}, ".jsx": {".tsx"}, ".mjs": {".mts"}, ".cjs": {".cts"}}

// probe finds the file for base: as is, .js→.ts, + extensions, then a directory (package.json, index).
func (fs *fileSet) probe(base string) (string, bool) {
	if _, ok := fs.ids[base]; ok && path.Ext(base) != "" {
		return base, true
	}
	ext := path.Ext(base)
	for _, t := range jsToTS[ext] {
		if p := strings.TrimSuffix(base, ext) + t; fs.ids[p] != 0 {
			return p, true
		}
	}
	for _, e := range resolveExts {
		if fs.ids[base+e] != 0 {
			return base + e, true
		}
	}
	if pkg := fs.pkgByDir[base]; pkg != nil {
		for _, c := range append(exportTargets(pkg.exports, ".", pkg.dir), pkg.entries...) {
			if c != base {
				if p, ok := fs.probeFile(c); ok {
					return p, true
				}
			}
		}
	}
	for _, e := range resolveExts {
		if p := cleanJoin(base, "index"+e); fs.ids[p] != 0 {
			return p, true
		}
	}
	return "", false
}

// probeFile is probe without the directory step (for package entries).
func (fs *fileSet) probeFile(base string) (string, bool) {
	if fs.ids[base] != 0 {
		return base, true
	}
	ext := path.Ext(base)
	for _, t := range jsToTS[ext] {
		if p := strings.TrimSuffix(base, ext) + t; fs.ids[p] != 0 {
			return p, true
		}
	}
	for _, e := range resolveExts {
		if fs.ids[base+e] != 0 {
			return base + e, true
		}
	}
	return "", false
}
