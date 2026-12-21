package extract

import (
	"slices"
	"strings"
)

// A transport is a call that hands data to something outside the function:
// a call or construction whose callee is an imported binding (or an
// instance a top-level const builds from one) — new InvokeCommand(…),
// client.send(…), an imported helper. JSON.stringify, console.log and
// same-file functions are not; a value passes through them.
//
// Two facts are read at transports:
//
//   - a request written as an object (requestEvent keys: { httpMethod, path })
//     that flows into a transport is an HTTP call to that path (a function
//     invoke that carries an API Gateway event). When the path is a
//     parameter of its function, the function is a wrapper and each call of
//     it in the file with a literal path is the HTTP call (noteWrapper).
//   - the outside target a transport names: a name built per deployment
//     (a template with a substitution, held in a binding) passed to it, as
//     its argument or a value of its object argument. The key is that
//     name's shape. A function that passes one of its parameters there is a
//     target wrapper; a call of it in the file names the target with its
//     argument (expandTargetWrappers). The calls an imported helper gets
//     are transports themselves, so a wrapper in another file needs nothing more.

// targetFact: the symbol at line sends to the outside target key (see
// targetKey); via is "invoke" (a transport argument) or "http" (an HTTP
// call's address, see httpTargetKey).
type targetFact struct {
	sym  int32
	line int
	key  string
	via  string
}

// targetWrapper: a function that passes its parameter param to a transport's target.
type targetWrapper struct {
	sym   int32
	param int
}

// minKeyText: a target name needs this many literal characters.
const minKeyText = 6

// transportCallee reports whether call / new expression i is a transport.
func (a *analyzer) transportCallee(i int) bool {
	fn := a.field(i, "constructor")
	if a.kind(i) == "call_expression" {
		fn = a.callee(i)
	}
	root := a.rootName(fn)
	if root == "" {
		return false
	}
	if a.imported[root] {
		return true
	}
	if v, ok := a.consts[root]; ok {
		switch a.kind(v) {
		case "new_expression":
			return a.imported[a.rootName(a.field(v, "constructor"))]
		case "call_expression":
			return a.imported[a.rootName(a.callee(v))]
		}
	}
	return false
}

// rootName is the identifier a callee starts from (a.b.c → a), "" for this,
// calls and anything else.
func (a *analyzer) rootName(n int) string {
	for n > 0 {
		switch a.kind(n) {
		case "identifier":
			return a.text(n)
		case "member_expression":
			n = a.field(n, "object")
		case "parenthesized_expression", "non_null_expression":
			c := a.named(n)
			if len(c) == 0 {
				return ""
			}
			n = c[0]
		default:
			return ""
		}
	}
	return ""
}

// --- requests written as objects ---

// onRequestObject records a request object that flows into a transport as
// an HTTP call (or its function as a wrapper when the path is a parameter).
func (a *analyzer) onRequestObject(i int) {
	if len(a.rules.EventMethodKeys) == 0 || len(a.rules.EventPathKeys) == 0 {
		return
	}
	mv, pv, ok := a.requestKeys(i)
	if !ok || a.hasFunctionValue(i) || a.insideRequestObject(i) {
		return
	}
	tr, start := a.requestFlow(i)
	if tr < 0 {
		return
	}
	h := httpFact{line: a.line(tr), sym: a.owner[i]}
	method, methodNode, methodKey := a.eventMethod(mv, 0)
	h.method = cmpOr(method, "GET")
	if hint := a.transportTarget(tr, start); hint != "" {
		h.client = baseClient(hint)
	}
	parts := a.eventPath(pv)
	before := len(a.wrappers)
	if a.noteWrapper(i, h, parts, methodNode) {
		if len(a.wrappers) > before && a.wrappers[before].methodParam >= 0 {
			a.wrappers[before].methodKey = methodKey
		}
		return
	}
	u, ok := joinURLParts(parts)
	if !ok || !strings.HasPrefix(u, "/") {
		return
	}
	for _, o := range a.f.http {
		if o.line == h.line && o.url == u && o.method == h.method {
			return // the transport is an HTTP client read already (axios({ method, url }))
		}
	}
	h.url = u
	a.f.http = append(a.f.http, h)
}

func cmpOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// requestKeys: the method and path values of a request object.
func (a *analyzer) requestKeys(obj int) (method, path int, ok bool) {
	props := a.objectProps(obj)
	method, path = -1, -1
	for _, k := range a.rules.EventMethodKeys {
		if v, ok := props[k]; ok {
			method = v
			break
		}
	}
	for _, k := range a.rules.EventPathKeys {
		if v, ok := props[k]; ok {
			path = v
			break
		}
	}
	return method, path, method > 0 && path > 0
}

// hasFunctionValue: a route definition ({ method, url, handler }) carries
// its handler; a request does not.
func (a *analyzer) hasFunctionValue(obj int) bool {
	for _, c := range a.named(obj) {
		switch a.kind(c) {
		case "method_definition":
			return true
		case "pair":
			if v := a.field(c, "value"); v > 0 && a.isFunc(v) {
				return true
			}
		}
	}
	return false
}

// insideRequestObject: obj is a value of another request object (the
// event's requestContext repeats its method and path).
func (a *analyzer) insideRequestObject(obj int) bool {
	for n := a.parent(obj); n > 0 && a.kind(n) == "pair"; {
		o := a.parent(n)
		if o <= 0 || a.kind(o) != "object" {
			return false
		}
		if _, _, ok := a.requestKeys(o); ok {
			return true
		}
		n = a.parent(o)
	}
	return false
}

// requestFlow finds the transport a request object reaches: the object
// itself, or the const it is bound to at each of its uses in the same
// symbol. start is the node that flows (the object or the use).
func (a *analyzer) requestFlow(obj int) (tr, start int) {
	starts := []int{obj}
	if d := a.parent(obj); d > 0 && a.kind(d) == "variable_declarator" && a.field(d, "value") == obj {
		nm := a.field(d, "name")
		if nm < 0 || a.kind(nm) != "identifier" {
			return -1, -1
		}
		starts = a.usesInOwner(nm)
	}
	for _, s := range starts {
		if t := a.flowUp(s); t >= 0 {
			return t, s
		}
	}
	return -1, -1
}

// usesInOwner lists the other identifiers with the name of nm in nm's symbol.
func (a *analyzer) usesInOwner(nm int) []int {
	name, owner := a.text(nm), a.owner[nm]
	var out []int
	for j := nm + 1; j < len(a.t.Nodes); j++ {
		k := a.kind(j)
		if (k == "identifier" || k == "shorthand_property_identifier") && a.owner[j] == owner && a.text(j) == name {
			out = append(out, j)
		}
	}
	return out
}

// flowUp climbs from s through arguments, object values, arrays and calls
// that are not transports (JSON.stringify(x)) to the first transport whose
// arguments hold s; -1 when s ends anywhere else.
func (a *analyzer) flowUp(s int) int {
	child := s
	for n := a.parent(s); n > 0; child, n = n, a.parent(n) {
		switch a.kind(n) {
		case "arguments", "object", "array", "spread_element", "parenthesized_expression", "await_expression",
			"as_expression", "satisfies_expression", "non_null_expression":
		case "pair":
			if a.field(n, "value") != child {
				return -1
			}
		case "call_expression", "new_expression":
			if a.field(n, "arguments") != child {
				return -1
			}
			if a.transportCallee(n) {
				return n
			}
		default:
			return -1
		}
	}
	return -1
}

// transportTarget names the address of a transport: the first of its
// arguments, or values of its object arguments, other than the request
// itself whose value is a deployment name (targetKey) — the env variable
// or config name behind it when there is one (baseHint), else the key.
func (a *analyzer) transportTarget(tr, start int) string {
	for _, v := range a.transportValues(tr) {
		if a.inside(start, v) {
			continue
		}
		key := a.targetKey(v, 0)
		if key == "" {
			continue
		}
		if h := a.baseHint(v, 0); h != "" && !generic(h) {
			return h
		}
		return key
	}
	return ""
}

// transportValues: a transport's arguments, an object argument by its values.
func (a *analyzer) transportValues(tr int) []int {
	var out []int
	for _, v := range a.args(tr) {
		if a.kind(v) != "object" {
			out = append(out, v)
			continue
		}
		for _, c := range a.named(v) {
			if a.kind(c) == "pair" {
				if x := a.field(c, "value"); x > 0 {
					out = append(out, x)
				}
			}
		}
	}
	return out
}

// eventMethod reads a request object's method: a literal, a const, a
// parameter (methodNode) or a parameter's property with a default
// (options.method ?? 'POST': methodNode options, key method, method POST).
func (a *analyzer) eventMethod(v, depth int) (method string, methodNode int, key string) {
	if v <= 0 || depth > 3 {
		return "", -1, ""
	}
	if s, ok := a.stringValue(v); ok {
		return strings.ToUpper(s), -1, ""
	}
	switch a.kind(v) {
	case "identifier", "shorthand_property_identifier":
		if val, ok := a.local(v, a.text(v)); ok {
			return a.eventMethod(val, depth+1)
		}
		return "", v, ""
	case "member_expression":
		o, prop, _ := a.memberParts(v)
		if o > 0 && a.kind(o) == "identifier" {
			return "", o, prop
		}
	case "binary_expression":
		m, node, k := a.eventMethod(a.field(v, "left"), depth+1)
		if r, _, _ := a.eventMethod(a.field(v, "right"), depth+1); m == "" {
			m = r
		}
		return m, node, k
	case "parenthesized_expression", "as_expression", "satisfies_expression", "non_null_expression":
		if c := a.named(v); len(c) > 0 {
			return a.eventMethod(c[0], depth+1)
		}
	}
	return "", -1, ""
}

// eventPath: the URL parts of a request object's path (a shorthand
// property reads its const, or stays the parameter it names).
func (a *analyzer) eventPath(v int) []urlPart {
	if a.kind(v) == "shorthand_property_identifier" {
		if val, ok := a.local(v, a.text(v)); ok {
			return a.urlParts(val, 1)
		}
		return []urlPart{{dynamic: true, node: v}}
	}
	return a.urlParts(v, 0)
}

// --- outside targets ---

// noteTargets records the outside target a transport names (an argument
// or object argument value that is a deployment name), and the function as
// a target wrapper when that value is one of its parameters.
func (a *analyzer) noteTargets(i int) {
	if !a.transportCallee(i) {
		return
	}
	for _, v := range a.transportValues(i) {
		if key := a.targetKey(v, 0); key != "" {
			a.addTarget(a.owner[i], a.line(i), key)
		} else if p := a.paramIndex(v); p >= 0 {
			a.targetWrappers = append(a.targetWrappers, targetWrapper{sym: a.owner[i], param: p})
		}
	}
}

func (a *analyzer) addTarget(sym int32, line int, key string) {
	t := targetFact{sym: sym, line: line, key: key, via: "invoke"}
	if !slices.Contains(a.f.targets, t) {
		a.f.targets = append(a.f.targets, t)
	}
}

// paramIndex: the position of identifier v among its symbol's parameters, -1 if none.
func (a *analyzer) paramIndex(v int) int {
	if v <= 0 || a.kind(v) != "identifier" || a.owner[v] < 0 {
		return -1
	}
	if _, ok := a.local(v, a.text(v)); ok {
		return -1
	}
	return slices.Index(a.symParams(a.owner[v]), a.text(v))
}

// expandTargetWrappers: each call of a same-file target wrapper names the
// target with its argument; a caller that passes its own parameter there
// is a target wrapper in turn.
func (a *analyzer) expandTargetWrappers() {
	for round := 0; round < 3 && len(a.targetWrappers) > 0; round++ {
		added := false
		for i := range a.t.Nodes {
			if a.kind(i) != "call_expression" {
				continue
			}
			fn := a.callee(i)
			if fn < 0 || a.kind(fn) != "identifier" {
				continue
			}
			as := a.args(i)
			for _, w := range a.targetWrappers {
				if w.sym < 0 || a.f.symbols[w.sym].qual != a.text(fn) || a.owner[i] == w.sym || w.param >= len(as) {
					continue
				}
				if key := a.targetKey(as[w.param], 0); key != "" {
					a.addTarget(a.owner[i], a.line(i), key)
				} else if p := a.paramIndex(as[w.param]); p >= 0 {
					nw := targetWrapper{sym: a.owner[i], param: p}
					if !slices.Contains(a.targetWrappers, nw) {
						a.targetWrappers, added = append(a.targetWrappers, nw), true
					}
				}
			}
		}
		if !added {
			return
		}
	}
}

// targetKey is the outside target a value names: the shape of a name built
// per deployment — a template with a substitution
// (`integration-x-${stage}-Post` → "name:integration-x-*-post"), reached
// through a const, a same-file function's return or the fallback of an env
// read (env.X ?? `…`). A template written in place (a log line, a cache key
// built inline) is not a target name; neither is a fixed string or a bare
// env read (those name a region, a table, a secret as well).
func (a *analyzer) targetKey(v, depth int) string {
	if v <= 0 || depth > 4 {
		return ""
	}
	switch a.kind(v) {
	case "template_string":
		if depth == 0 {
			return ""
		}
		return a.templateShape(v)
	case "identifier", "shorthand_property_identifier":
		if val, ok := a.local(v, a.text(v)); ok {
			return a.targetKey(val, depth+1)
		}
	case "binary_expression":
		if op := a.field(v, "operator"); op < 0 || (a.text(op) != "??" && a.text(op) != "||") {
			return ""
		}
		if k := a.targetKey(a.field(v, "right"), depth+1); k != "" {
			return k
		}
		return a.targetKey(a.field(v, "left"), depth+1)
	case "ternary_expression":
		if k := a.targetKey(a.field(v, "consequence"), depth+1); k != "" {
			return k
		}
		return a.targetKey(a.field(v, "alternative"), depth+1)
	case "call_expression":
		fn := a.callee(v)
		if fn < 0 || a.kind(fn) != "identifier" {
			return ""
		}
		for s, sym := range a.f.symbols {
			if sym.qual == a.text(fn) && (sym.kind == "function" || sym.kind == "method") {
				return a.targetKey(a.returned(a.symDecl[int32(s)]), depth+1)
			}
		}
	case "await_expression", "parenthesized_expression", "as_expression", "satisfies_expression", "non_null_expression":
		if c := a.named(v); len(c) > 0 {
			return a.targetKey(c[0], depth+1)
		}
	}
	return ""
}

// templateShape: a template's literal text, lower-cased, with * for each
// substitution — when it reads as a deployment name: a variable part
// between fixed words (prefix-${stage}-suffix) in letters, digits, - _ and :
// only (no space, path, file extension or other text).
func (a *analyzer) templateShape(v int) string {
	var b strings.Builder
	lit := 0
	for _, c := range a.named(v) {
		switch a.kind(c) {
		case "string_fragment":
			t := strings.ToLower(a.text(c))
			if strings.IndexFunc(t, func(r rune) bool { return !nameRune(r) }) >= 0 {
				return ""
			}
			lit += len(t)
			b.WriteString(t)
		case "template_substitution":
			b.WriteString("*")
		default:
			return ""
		}
	}
	s := b.String()
	if lit < minKeyText || !strings.Contains(s, "*") || !nameEnd(s[0]) || !nameEnd(s[len(s)-1]) {
		return ""
	}
	return "name:" + s
}

func nameRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == ':'
}

// nameEnd: a deployment name starts and ends with a fixed letter or digit.
func nameEnd(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }

// --- workspace rows ---

// targetRow is one external_targets row.
type targetRow struct {
	file     int
	sym      int32
	line     int
	key, via string
}

// linkTargets collects the transports' targets and the outside address of
// each HTTP call (httpTargetKey) as external_targets rows.
func (l *linker) linkTargets(out *linkOutput) {
	for fi, f := range l.facts {
		for _, t := range f.targets {
			out.targets = append(out.targets, targetRow{file: fi, sym: t.sym, line: t.line, key: t.key, via: t.via})
		}
	}
	for _, h := range out.http {
		if h.test {
			continue
		}
		if key := httpTargetKey(h.client, h.url); key != "" {
			out.targets = append(out.targets, targetRow{file: h.file, sym: h.sym, line: h.line, key: key, via: "http"})
		}
	}
}

// addressWords say nothing about which outside service an address names.
var addressWords = map[string]bool{"url": true, "uri": true, "base": true, "host": true, "endpoint": true, "api": true,
	"address": true, "addr": true, "origin": true, "server": true, "domain": true, "http": true, "https": true,
	"www": true, "rest": true, "com": true, "net": true, "org": true, "io": true, "co": true, "kr": true,
	"env": true, "vars": true, "process": true, "config": true, "name": true}

// httpTargetKey is the outside address of an HTTP call as one key, the same
// however the code holds it: the words of its env/config name
// (base:SMSGW_URL, SMSGW_BASE_URL) or of its concrete host (rest.smsgw.com)
// without the address words — "addr:smsgw" for all three. "" for a call to
// a relative path or a placeholder host.
func httpTargetKey(client, u string) string {
	var words []string
	if hint, ok := strings.CutPrefix(client, basePrefix); ok {
		words = splitWords(hint)
	} else if externalHost(u) {
		h, _, _ := strings.Cut(urlHostOf(u), ":")
		words = splitWords(h)
	}
	words = slices.DeleteFunc(words, func(w string) bool { return addressWords[w] || len(w) < 2 })
	if len(words) == 0 {
		return ""
	}
	return "addr:" + strings.Join(words, "-")
}
