package extract

import (
	"path"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
	"github.com/forgen-team/atlas/internal/filerole"
)

// exportMethods are the export names of Next.js route handlers.
var exportMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}

// addFileRoutes adds the routes the fileRoutes rules make of a file by its
// place in its package (Next.js app/ and pages/, Nuxt pages/ and server/).
// pkgDir is the folder of the file's nearest package.json ("" = the root).
func addFileRoutes(rs *rulepack.Set, f *facts, pkgDir string, d deps) {
	if len(rs.FileRoutes) == 0 || filerole.IsTest(f.path) || strings.HasSuffix(f.path, ".d.ts") {
		return
	}
	rel := f.path
	if pkgDir != "" {
		var ok bool
		if rel, ok = strings.CutPrefix(f.path, pkgDir+"/"); !ok {
			return
		}
	}
	for _, r := range rs.FileRoutes {
		if !slices.ContainsFunc(r.Deps, func(x string) bool { return d[x] }) {
			continue
		}
		for _, root := range r.Roots {
			rest, ok := strings.CutPrefix(rel, root+"/")
			if !ok {
				continue
			}
			if p, method, ok := fileRoutePath(r, rest); ok {
				f.routes = append(f.routes, fileRouteFacts(r, f, p, method)...)
			}
			break
		}
	}
}

// fileRoutePath turns a file path under a root into a route path and the
// method its suffix names ("" = none).
func fileRoutePath(r rulepack.FileRoute, rest string) (string, string, bool) {
	ext := path.Ext(rest)
	if !slices.Contains(r.Extensions, strings.ToLower(ext)) {
		return "", "", false
	}
	segs := strings.Split(strings.TrimSuffix(rest, ext), "/")
	if slices.Contains(r.Ignore, segs[0]) {
		return "", "", false
	}
	if r.PrivatePrefix != "" && slices.ContainsFunc(segs, func(s string) bool { return strings.HasPrefix(s, r.PrivatePrefix) }) {
		return "", "", false
	}
	last := segs[len(segs)-1]
	method := ""
	if r.MethodSuffix {
		if i := strings.LastIndexByte(last, '.'); i > 0 {
			if m := strings.ToUpper(last[i+1:]); slices.Contains(exportMethods, m) {
				method, last = m, last[:i]
			}
		}
	}
	segs[len(segs)-1] = last
	switch {
	case len(r.Files) > 0:
		if !slices.Contains(r.Files, last) {
			return "", "", false
		}
		segs = segs[:len(segs)-1]
	case r.Index != "" && last == r.Index:
		segs = segs[:len(segs)-1]
	}
	out := []string{r.Prefix}
	for _, s := range segs {
		if s = routeSegment(s); s != "" {
			out = append(out, s)
		}
	}
	return joinPath(out...), method, true
}

// routeSegment converts one folder or file name: (group) and @slot → "",
// [[...slug]] / [...slug] → :slug*, [id] → :id (also inside a name: user-[id]).
func routeSegment(s string) string {
	if strings.HasPrefix(s, "@") {
		return ""
	}
	if strings.HasPrefix(s, "(") {
		i := strings.LastIndexByte(s, ')')
		if i == len(s)-1 {
			return "" // route group
		}
		s = s[i+1:] // intercepting route (.)photo → photo
	}
	if inner, ok := strings.CutPrefix(s, "[["); ok && strings.HasSuffix(inner, "]]") {
		s = "[" + strings.TrimSuffix(inner, "]]") + "]"
	}
	var b strings.Builder
	for s != "" {
		i := strings.IndexByte(s, '[')
		j := strings.IndexByte(s, ']')
		if i < 0 || j < i {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		name := s[i+1 : j]
		if rest, ok := strings.CutPrefix(name, "..."); ok {
			b.WriteString(":" + rest + "*")
		} else {
			b.WriteString(":" + name)
		}
		s = s[j+1:]
	}
	return b.String()
}

func fileRouteFacts(r rulepack.FileRoute, f *facts, p, suffixMethod string) []routeFact {
	route := func(method, local string) routeFact {
		rf := routeFact{framework: r.Framework, method: method, path: p, line: 1, sym: -1}
		if local != "" && local != defaultLocal {
			rf.handler = local
			for i, s := range f.symbols {
				if s.qual == local {
					rf.line, rf.sym = s.start, int32(i)
					break
				}
			}
		}
		return rf
	}
	if r.MethodExports {
		var out []routeFact
		for _, m := range exportMethods {
			if local, ok := f.exports[m]; ok {
				out = append(out, route(m, local))
			}
		}
		return out
	}
	method := r.Method
	if suffixMethod != "" {
		method = suffixMethod
	}
	return []routeFact{route(method, f.exports["default"])}
}
