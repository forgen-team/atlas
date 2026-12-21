package extract

import (
	"strings"
	"unicode"
)

// maxPropTargets caps the functions one property name may reach: a schema
// table of document kinds binds a few dozen; more is a generic name.
const maxPropTargets = 32

// builtinMethods are multi-word methods of the JavaScript and DOM built-ins:
// a call like xs.forEach() is never a call of a repository function an
// object literal happens to bind under that name.
var builtinMethods = map[string]bool{
	"forEach": true, "flatMap": true, "findIndex": true, "findLast": true, "findLastIndex": true,
	"indexOf": true, "lastIndexOf": true, "startsWith": true, "endsWith": true, "padStart": true,
	"padEnd": true, "trimStart": true, "trimEnd": true, "replaceAll": true, "localeCompare": true,
	"toString": true, "toLocaleString": true, "valueOf": true, "toJSON": true, "toFixed": true,
	"toLowerCase": true, "toUpperCase": true, "toISOString": true, "getTime": true,
	"hasOwnProperty": true, "addEventListener": true, "removeEventListener": true,
	"dispatchEvent": true, "preventDefault": true, "stopPropagation": true, "querySelector": true,
	"querySelectorAll": true, "getElementById": true, "getItem": true, "setItem": true,
	"removeItem": true, "setTimeout": true, "clearTimeout": true, "setInterval": true,
	"clearInterval": true, "toSorted": true, "toReversed": true, "fromEntries": true,
	"scrollTo": true, "scrollBy": true, "scrollIntoView": true, "getBoundingClientRect": true,
	"toBlob": true, "toDataURL": true, "getContext": true, "requestAnimationFrame": true,
	"getState": true, "setState": true, "postMessage": true, "appendChild": true,
	"removeChild": true, "setAttribute": true, "getAttribute": true, "cloneNode": true,
}

// specificProp: a property name a call can be matched by — more than one
// word (camelCase or snake_case) and not a built-in method. One-word names
// (map, get, render) are shared by too many receivers to say anything, and
// an event callback (onClick, onSubmit) runs whatever its holder was handed.
func specificProp(p string) bool {
	if builtinMethods[p] || strings.HasPrefix(p, "$") || eventCallback(p) {
		return false
	}
	return strings.Contains(p, "_") || strings.ContainsFunc(p[1:], unicode.IsUpper)
}

// collectProps gathers, over the snapshot, the functions object literals bind
// to each property name (`printApiFunction: postMedicalCertificate`).
func (l *linker) collectProps() error {
	l.props = map[string][]symRef{}
	seen := map[string]map[symRef]bool{}
	for i, f := range l.facts {
		for _, p := range f.propFns {
			if len(p.prop) < 2 || !specificProp(p.prop) {
				continue
			}
			s := noSym
			if b, ok := l.bindings[i][p.name]; ok {
				if b.res.status != resOK {
					continue
				}
				r, err := l.exportSym(b.res, b.imported, 0)
				if err != nil {
					return err
				}
				s = r
			} else if t, ok := l.topSyms[i][p.name]; ok {
				s = symRef{file: i, sym: t}
			}
			if s.file < 0 || s.sym < 0 {
				continue
			}
			if k := l.facts[s.file].symbols[s.sym].kind; k != "function" && k != "method" {
				continue
			}
			if seen[p.prop] == nil {
				seen[p.prop] = map[symRef]bool{}
			}
			if !seen[p.prop][s] {
				seen[p.prop][s] = true
				l.props[p.prop] = append(l.props[p.prop], s)
			}
		}
	}
	return nil
}

// propCall links a call of an object property no receiver type resolves
// (schema.printApiFunction(p)) to every function bound to that property:
// name-only edges, the way a bare name defined in a few files is linked.
func (l *linker) propCall(i int, c call) string {
	cands := l.props[c.name]
	if len(cands) == 0 || len(cands) > maxPropTargets {
		return ""
	}
	l.stats.Calls.NameOnly++
	for _, s := range cands {
		l.edges = append(l.edges, edgeRow{fromFile: i, fromSym: c.owner, toFileID: l.files[s.file].id, to: s,
			kind: "call_name_only", certainty: "name_only", line: c.line,
			detail: map[string]any{"name": c.name, "property": true, "candidates": len(cands)}})
	}
	return "name_only"
}

// eventCallback: on + capitalised event name (onClick, onSubmit, on_change).
func eventCallback(p string) bool {
	if len(p) < 3 || !strings.HasPrefix(p, "on") {
		return false
	}
	r := rune(p[2])
	return r == '_' || unicode.IsUpper(r)
}
