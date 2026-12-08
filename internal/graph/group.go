package graph

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/outlang"
)

// Size limits of a component, in code files [추정 — real-run tuned].
const (
	// MinFiles: a folder with fewer code files is too small to stand alone;
	// it joins the component it shares most imports with, else its parent.
	MinFiles = 5
	// MaxFiles: a folder with more code files is split into its subfolders
	// (each judged again); what stays directly in it remains its own component.
	// 200 splits front-end layer folders (apis, components) per domain.
	MaxFiles = 200
	// MergeShare: a small folder joins another component when at least this
	// share of its import edges (both directions, same repository) go there …
	MergeShare = 0.5
	// MergeMinEdges: … and there are at least this many of them.
	MergeMinEdges = 2
)

// containers are folders whose subfolders are the units (screen/feature
// folders on the front end, modules on the back end). "src" and "app" are
// source roots and work the same way.
var containers = map[string]bool{"src": true, "app": true, "views": true, "features": true, "pages": true, "screens": true,
	"modules": true, "domains": true, "apps": true, "packages": true, "submodules": true}

// routeDirs hold flat route files; their files are grouped by route prefix.
var routeDirs = map[string]bool{"routes": true, "controllers": true, "handlers": true, "endpoints": true, "api": true}

// Component kinds.
const (
	KindDir       = "dir"       // a folder
	KindRoute     = "route"     // files of a flat route folder sharing a route prefix
	KindRest      = "rest"      // files directly in a source root / container folder, and small folders
	KindSubmodule = "submodule" // a submodule folder, or a repository used as one
)

// srcFile is one code file of a source's latest snapshot.
type srcFile struct {
	id    int64
	path  string
	lines int
}

// sourceInput is what grouping needs of one source.
type sourceInput struct {
	id, name   string
	files      []srcFile
	routes     map[string][]string // file path → server route patterns
	submodules []string            // submodule folders of the snapshot
	library    bool                // another source uses this one as a submodule
	imports    map[[2]string]int   // (from path, to path) → import edges inside the source
	lang       outlang.Lang        // words of rest names and rules ("" → Korean, as before the setting)
}

// group is one component before it is stored.
type group struct {
	key      string // stable inside the source (component id input)
	kind     string
	name     string
	rule     string
	prefixes []string // path prefixes (a folder, or exact file paths)
	files    []int    // indexes into sourceInput.files
}

type dirNode struct {
	path     string
	children map[string]*dirNode
	direct   []int // files directly in the folder
	total    int
}

func buildTree(files []srcFile) *dirNode {
	root := &dirNode{children: map[string]*dirNode{}}
	for i, f := range files {
		n := root
		n.total++
		dir := path.Dir(f.path)
		if dir != "." {
			for _, part := range strings.Split(dir, "/") {
				c := n.children[part]
				if c == nil {
					c = &dirNode{path: path.Join(n.path, part), children: map[string]*dirNode{}}
					n.children[part] = c
				}
				n = c
				n.total++
			}
		}
		n.direct = append(n.direct, i)
	}
	return root
}

func (n *dirNode) sortedChildren() []*dirNode {
	out := make([]*dirNode, 0, len(n.children))
	for _, c := range n.children {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b *dirNode) int { return cmp.Compare(a.path, b.path) })
	return out
}

// grouper turns one source's folder tree into components (rules in the
// package comment).
type grouper struct {
	in     sourceInput
	groups []*group
	small  []*dirNode // units below MinFiles, placed by mergeSmall
	subs   map[string]bool
}

func groupSource(in sourceInput) []*group {
	g := &grouper{in: in, subs: map[string]bool{}}
	for _, s := range in.submodules {
		g.subs[strings.Trim(s, "/")] = true
	}
	root := buildTree(in.files)
	g.container(root)
	g.assign()
	g.mergeSmall()
	return g.finish()
}

// container makes a rest component for the folder's direct files and judges each subfolder.
func (g *grouper) container(n *dirNode) {
	g.add(&group{key: "rest:" + n.path, kind: KindRest, name: restName(n.path, g.in.lang), rule: "rest:" + orDot(n.path), prefixes: []string{n.path}})
	for _, c := range n.sortedChildren() {
		if containers[path.Base(c.path)] && !g.subs[c.path] {
			g.container(c)
			continue
		}
		g.unit(c)
	}
}

// unit judges one folder: submodule, too big (split), route folder, too small, or a component.
func (g *grouper) unit(n *dirNode) {
	switch {
	case g.subs[n.path]:
		g.add(&group{key: "submodule:" + n.path, kind: KindSubmodule, name: path.Base(n.path), rule: "submodule:" + n.path, prefixes: []string{n.path}})
	case n.total > MaxFiles && len(n.children) > 0:
		g.add(&group{key: "dir:" + n.path, kind: KindDir, name: dirName(n.path),
			rule: fmt.Sprintf(pick(g.in.lang, "dir:%s (%d files > %d: split into %d subfolders)", "dir:%s (파일 %d개 > %d: 하위 폴더 %d개로 나눔)"), n.path, n.total, MaxFiles, len(n.children)), prefixes: []string{n.path}})
		for _, c := range n.sortedChildren() {
			g.unit(c)
		}
	case n.total < MinFiles:
		g.small = append(g.small, n)
	default:
		g.add(&group{key: "dir:" + n.path, kind: KindDir, name: dirName(n.path), rule: "dir:" + n.path, prefixes: []string{n.path}})
		if routeDirs[path.Base(n.path)] {
			g.routeGroups(n)
		}
	}
}

// routeGroups splits the route files directly in a route folder by route
// prefix when they serve at least two prefixes.
func (g *grouper) routeGroups(n *dirNode) {
	byPrefix := map[string][]string{}
	for _, i := range n.direct {
		f := g.in.files[i]
		if p := dominantPrefix(g.in.routes[f.path]); p != "" {
			byPrefix[p] = append(byPrefix[p], f.path)
		}
	}
	if len(byPrefix) < 2 {
		return
	}
	for _, p := range sortedKeys(byPrefix) {
		g.add(&group{key: "route:" + p + "@" + n.path, kind: KindRoute, name: dirName(n.path) + "/" + strings.TrimPrefix(p, "/"),
			rule: fmt.Sprintf("route:%s (%s)", p, n.path), prefixes: byPrefix[p]})
	}
}

func (g *grouper) add(gr *group) { g.groups = append(g.groups, gr) }

// owner returns the group whose prefix is the longest match of p.
func owner(groups []*group, p string) *group {
	var best *group
	bestLen := -1
	for _, gr := range groups {
		for _, pre := range gr.prefixes {
			if len(pre) > bestLen && covers(pre, p) {
				best, bestLen = gr, len(pre)
			}
		}
	}
	return best
}

// covers: prefix "" covers everything, "a/b" covers "a/b" and "a/b/…".
func covers(prefix, p string) bool {
	return prefix == "" || p == prefix || strings.HasPrefix(p, prefix+"/")
}

func (g *grouper) assign() {
	for _, gr := range g.groups {
		gr.files = gr.files[:0]
	}
	for i, f := range g.in.files {
		if gr := owner(g.groups, f.path); gr != nil {
			gr.files = append(gr.files, i)
		}
	}
}

// mergeSmall moves each small folder into the component it shares most
// import edges with (≥ MergeShare and ≥ MergeMinEdges); otherwise it stays
// in the rest component of its parent (where assign already put it).
func (g *grouper) mergeSmall() {
	idx := map[string]*group{}
	for _, gr := range g.groups {
		for _, i := range gr.files {
			idx[g.in.files[i].path] = gr
		}
	}
	moved := false
	for _, s := range g.small {
		target, n, total := g.densest(s, idx)
		if target == nil || n < MergeMinEdges || float64(n) < MergeShare*float64(total) {
			continue
		}
		target.prefixes = append(target.prefixes, s.path)
		target.rule += fmt.Sprintf(" + dir:%s (import %d/%d)", s.path, n, total)
		moved = true
	}
	if moved {
		g.assign()
	}
}

// densest counts the import edges between s and other components.
func (g *grouper) densest(s *dirNode, idx map[string]*group) (*group, int, int) {
	counts := map[*group]int{}
	total := 0
	for e, n := range g.in.imports {
		in0, in1 := covers(s.path, e[0]), covers(s.path, e[1])
		other := ""
		switch {
		case in0 && !in1:
			other = e[1]
		case in1 && !in0:
			other = e[0]
		default:
			continue
		}
		total += n
		if gr := idx[other]; gr != nil {
			counts[gr] += n
		}
	}
	var best *group
	for gr, n := range counts {
		if best == nil || n > counts[best] || n == counts[best] && gr.key < best.key {
			best = gr
		}
	}
	return best, counts[best], total
}

// finish drops empty groups, notes merged small folders on rest groups and
// marks every group of a library source as a submodule component.
func (g *grouper) finish() []*group {
	smallIn := map[*group]int{}
	for _, s := range g.small {
		if gr := owner(g.groups, s.path); gr != nil && gr.kind == KindRest {
			smallIn[gr]++
		}
	}
	var out []*group
	for _, gr := range g.groups {
		if len(gr.files) == 0 {
			continue
		}
		if n := smallIn[gr]; n > 0 {
			gr.rule += fmt.Sprintf(pick(g.in.lang, " (own files + %d small folders < %d)", " (직접 파일 + 작은 폴더 %d개 < %d)"), n, MinFiles)
		}
		if g.in.library {
			gr.rule = "submodule:" + g.in.name + " " + gr.rule
		}
		out = append(out, gr)
	}
	return out
}

// dominantPrefix is the most common first route segment ("/payments"),
// skipping /api and version segments; "" for no literal segment.
func dominantPrefix(patterns []string) string {
	counts := map[string]int{}
	for _, p := range patterns {
		if s := firstSegment(p); s != "" {
			counts["/"+s]++
		}
	}
	best := ""
	for _, k := range sortedKeys(counts) {
		if best == "" || counts[k] > counts[best] {
			best = k
		}
	}
	return best
}

func firstSegment(pattern string) string {
	for _, s := range strings.Split(pattern, "/") {
		if s == "" || s == "api" || isVersion(s) {
			continue
		}
		if strings.HasPrefix(s, ":") || strings.ContainsAny(s, "{}*$") {
			return ""
		}
		return s
	}
	return ""
}

func isVersion(s string) bool {
	return len(s) >= 2 && s[0] == 'v' && strings.Trim(s[1:], "0123456789") == ""
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// dirName is the component name of a folder: the path without a leading "src/".
func dirName(p string) string {
	if s := strings.TrimPrefix(p, "src/"); s != "" && s != "src" {
		return s
	}
	return p
}

// restName names the component of a folder's own files: "src (own files)",
// "(root)" for the repository's top files.
func restName(p string, l outlang.Lang) string {
	if p == "" {
		return pick(l, "(root)", "(루트)")
	}
	return dirName(p) + pick(l, " (own files)", " (직접 파일)")
}

// pick: the English words for an English workspace, the Korean ones
// otherwise (a workspace without the setting, and a zero Lang, stay Korean).
func pick(l outlang.Lang, en, ko string) string {
	if l == outlang.EN {
		return en
	}
	return ko
}

func orDot(p string) string {
	if p == "" {
		return "."
	}
	return p
}
