package extract

import (
	"encoding/json"
	"path"
	"sort"
	"strings"
)

// tsconfig is the effective module-resolution part of a tsconfig.json /
// jsconfig.json after following "extends".
type tsconfig struct {
	path    string
	baseURL string // repo-relative directory, "" when unset
	hasBase bool
	paths   []pathRule
	refs    []string // referenced config paths (project references)
}

// pathRule is one compilerOptions.paths entry; targets are repo-relative.
type pathRule struct {
	prefix, suffix string
	wildcard       bool
	targets        []string
}

func (r pathRule) match(spec string) (string, bool) {
	if !r.wildcard {
		return "", spec == r.prefix
	}
	if len(spec) < len(r.prefix)+len(r.suffix) || !strings.HasPrefix(spec, r.prefix) || !strings.HasSuffix(spec, r.suffix) {
		return "", false
	}
	return spec[len(r.prefix) : len(spec)-len(r.suffix)], true
}

type rawTSConfig struct {
	Extends         json.RawMessage `json:"extends"`
	CompilerOptions struct {
		BaseURL *string             `json:"baseUrl"`
		Paths   map[string][]string `json:"paths"`
	} `json:"compilerOptions"`
	References []struct {
		Path string `json:"path"`
	} `json:"references"`
}

// isConfigFile: tsconfig.json, tsconfig.*.json, jsconfig.json.
func isConfigFile(p string) bool {
	b := path.Base(p)
	return b == "jsconfig.json" || strings.HasPrefix(b, "tsconfig") && strings.HasSuffix(b, ".json")
}

// loadTSConfigs builds the effective config of every config file.
// raw: config path → content.
func loadTSConfigs(raw map[string][]byte, files map[string]int64) map[string]*tsconfig {
	parsed := map[string]*rawTSConfig{}
	for p, b := range raw {
		var rc rawTSConfig
		if json.Unmarshal(stripJSONC(b), &rc) == nil {
			parsed[p] = &rc
		}
	}
	out := map[string]*tsconfig{}
	for p := range parsed {
		out[p] = effective(p, parsed, files, 0)
	}
	return out
}

// effective merges a config with what it extends (child options win).
func effective(p string, parsed map[string]*rawTSConfig, files map[string]int64, depth int) *tsconfig {
	rc := parsed[p]
	dir := path.Dir(p)
	cfg := &tsconfig{path: p}
	if depth < 8 {
		for _, ext := range extendsList(rc.Extends) {
			if ep, ok := extendsPath(dir, ext, files); ok && parsed[ep] != nil {
				base := effective(ep, parsed, files, depth+1)
				cfg.baseURL, cfg.hasBase, cfg.paths = base.baseURL, base.hasBase, base.paths
			}
		}
	}
	if b := rc.CompilerOptions.BaseURL; b != nil {
		cfg.baseURL, cfg.hasBase = cleanJoin(dir, *b), true
	}
	if rc.CompilerOptions.Paths != nil {
		pathsBase := dir
		if cfg.hasBase {
			pathsBase = cfg.baseURL
		}
		cfg.paths = pathRules(rc.CompilerOptions.Paths, pathsBase)
	}
	for _, r := range rc.References {
		rp := cleanJoin(dir, r.Path)
		if !strings.HasSuffix(rp, ".json") {
			rp = cleanJoin(rp, "tsconfig.json")
		}
		cfg.refs = append(cfg.refs, rp)
	}
	return cfg
}

func extendsList(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		return many
	}
	return nil
}

// extendsPath resolves a relative "extends" inside the snapshot (package
// configs such as @vue/tsconfig live in node_modules and are not available).
func extendsPath(dir, ext string, files map[string]int64) (string, bool) {
	if !strings.HasPrefix(ext, ".") {
		return "", false
	}
	p := cleanJoin(dir, ext)
	if _, ok := files[p]; ok {
		return p, true
	}
	if _, ok := files[p+".json"]; ok {
		return p + ".json", true
	}
	return "", false
}

// pathRules sorts rules longest prefix first (TypeScript picks the longest match).
func pathRules(m map[string][]string, base string) []pathRule {
	var out []pathRule
	for k, targets := range m {
		r := pathRule{prefix: k}
		if i := strings.IndexByte(k, '*'); i >= 0 {
			r.prefix, r.suffix, r.wildcard = k[:i], k[i+1:], true
		}
		for _, t := range targets {
			r.targets = append(r.targets, cleanJoin(base, t))
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].prefix) != len(out[j].prefix) {
			return len(out[i].prefix) > len(out[j].prefix)
		}
		return out[i].prefix < out[j].prefix
	})
	return out
}

// cleanJoin joins repo-relative paths; "" is the repo root.
func cleanJoin(elem ...string) string {
	p := path.Join(elem...)
	if p == "." {
		return ""
	}
	return strings.TrimPrefix(p, "./")
}

// stripJSONC removes // and /* */ comments and trailing commas.
func stripJSONC(b []byte) []byte {
	out := make([]byte, 0, len(b))
	inStr := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case inStr:
			out = append(out, c)
			if c == '\\' && i+1 < len(b) {
				i++
				out = append(out, b[i])
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
			out = append(out, c)
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
			out = append(out, '\n')
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			i += 2
			for i+1 < len(b) && !(b[i] == '*' && b[i+1] == '/') {
				i++
			}
			i++
		default:
			out = append(out, c)
		}
	}
	return dropTrailingCommas(out)
}

func dropTrailingCommas(b []byte) []byte {
	out := make([]byte, 0, len(b))
	inStr := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out = append(out, c)
			if c == '\\' && i+1 < len(b) {
				i++
				out = append(out, b[i])
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
		}
		if c == ',' {
			j := i + 1
			for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\n' || b[j] == '\r') {
				j++
			}
			if j < len(b) && (b[j] == '}' || b[j] == ']') {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// pkgInfo is the module-resolution part of a package.json.
type pkgInfo struct {
	name, dir string
	entries   []string // main / module / types, repo-relative
	exports   any
	deps      deps
}

type rawPkg struct {
	Name             string            `json:"name"`
	Main             string            `json:"main"`
	Module           string            `json:"module"`
	Types            string            `json:"types"`
	Exports          any               `json:"exports"`
	Dependencies     map[string]string `json:"dependencies"`
	DevDependencies  map[string]string `json:"devDependencies"`
	PeerDependencies map[string]string `json:"peerDependencies"`
}

func parsePkg(p string, b []byte) (*pkgInfo, bool) {
	var rp rawPkg
	if json.Unmarshal(b, &rp) != nil {
		return nil, false
	}
	dir := cleanJoin(path.Dir(p))
	pi := &pkgInfo{name: rp.Name, dir: dir, exports: rp.Exports, deps: deps{}}
	for _, e := range []string{rp.Module, rp.Main, rp.Types} {
		if e != "" {
			pi.entries = append(pi.entries, cleanJoin(dir, e))
		}
	}
	for _, m := range []map[string]string{rp.Dependencies, rp.DevDependencies, rp.PeerDependencies} {
		for k := range m {
			pi.deps[k] = true
		}
	}
	return pi, true
}

// exportTargets returns the package.json "exports" targets for subpath
// key ("." or "./x"), repo-relative under dir.
func exportTargets(exports any, key, dir string) []string {
	var raw []string
	switch e := exports.(type) {
	case string:
		if key == "." {
			raw = []string{e}
		}
	case map[string]any:
		if !hasSubpathKeys(e) {
			if key == "." {
				raw = conditions(e)
			}
			break
		}
		if v, ok := e[key]; ok {
			raw = conditions(v)
			break
		}
		raw = wildcardExport(e, key)
	}
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		out = append(out, cleanJoin(dir, r))
	}
	return out
}

func hasSubpathKeys(m map[string]any) bool {
	for k := range m {
		if strings.HasPrefix(k, ".") {
			return true
		}
	}
	return false
}

func wildcardExport(m map[string]any, key string) []string {
	for k, v := range m {
		i := strings.IndexByte(k, '*')
		if i < 0 {
			continue
		}
		pre, suf := k[:i], k[i+1:]
		if strings.HasPrefix(key, pre) && strings.HasSuffix(key, suf) && len(key) >= len(pre)+len(suf) {
			star := key[len(pre) : len(key)-len(suf)]
			var out []string
			for _, t := range conditions(v) {
				out = append(out, strings.ReplaceAll(t, "*", star))
			}
			return out
		}
	}
	return nil
}

// conditionOrder prefers source-ish conditions.
var conditionOrder = []string{"source", "development", "import", "module", "browser", "default", "require", "node", "types"}

func conditions(v any) []string {
	switch c := v.(type) {
	case string:
		return []string{c}
	case []any:
		var out []string
		for _, x := range c {
			out = append(out, conditions(x)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, k := range conditionOrder {
			if x, ok := c[k]; ok {
				out = append(out, conditions(x)...)
			}
		}
		return out
	}
	return nil
}
