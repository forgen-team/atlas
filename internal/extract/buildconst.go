package extract

import (
	"regexp"
	"strings"
)

// Build-time constants: a bundler replaces a placeholder in the shipped
// code (rollup replace, vite define, webpack DefinePlugin) —
// `__COLLECT_API_ENDPOINT__: process.env.COLLECT_API_ENDPOINT || '/api/send'`
// — so a request built from the placeholder goes to the path its config
// falls back to.

var buildConstKey = regexp.MustCompile(`^__[A-Z][A-Z0-9_]*__$`)

// onBuildConst records a pair whose key is a placeholder and whose value
// holds a path literal.
func (a *analyzer) onBuildConst(pair int) {
	k, v := a.field(pair, "key"), a.field(pair, "value")
	if k < 0 || v < 0 {
		return
	}
	key := a.text(k)
	if s, ok := a.stringValue(k); ok {
		key = s
	}
	if !buildConstKey.MatchString(key) {
		return
	}
	if p := a.pathLiteral(v); p != "" {
		if a.f.buildConsts == nil {
			a.f.buildConsts = map[string]string{}
		}
		a.f.buildConsts[key] = p
	}
}

// pathLiteral is the first string literal under node i that is a path.
func (a *analyzer) pathLiteral(i int) string {
	if s, ok := a.stringValue(i); ok {
		if strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
			return s
		}
		return ""
	}
	for _, c := range a.named(i) {
		if p := a.pathLiteral(c); p != "" {
			return p
		}
	}
	return ""
}

// resolveBuildConsts puts the path of a placeholder into the requests built
// from it: what comes before the placeholder is the host. A placeholder two
// configs give different paths is left alone.
func (l *linker) resolveBuildConsts(out *linkOutput) {
	consts := map[string]string{}
	for _, f := range l.facts {
		for k, p := range f.buildConsts {
			if old, ok := consts[k]; ok && old != p {
				consts[k] = ""
				continue
			}
			consts[k] = p
		}
	}
	if len(consts) == 0 {
		return
	}
	for i, h := range out.http {
		for k, p := range consts {
			at := strings.Index(h.url, k)
			if p == "" || at < 0 {
				continue
			}
			out.http[i].url = p + h.url[at+len(k):]
			break
		}
	}
}
