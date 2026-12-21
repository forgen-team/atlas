package extract

import "strings"

// A call whose URL starts with a value the extractor cannot read (an env
// variable, a config getter) goes to another host. Its client is recorded as
// "base:<name>" — the env variable, config key or getter that holds the
// address — so the workspace link can tell which service it names (see
// baseSources) and keep calls to outside services off internal routes.
const basePrefix = "base:"

func baseClient(hint string) string { return basePrefix + hint }

// genericNames say nothing about which service an address points to.
var genericNames = map[string]bool{"url": true, "uri": true, "base": true, "baseurl": true, "baseuri": true, "endpoint": true,
	"host": true, "apiurl": true, "apibase": true, "path": true, "href": true, "origin": true, "root": true, "prefix": true,
	"env": true, "vars": true, "process": true, "config": true, "options": true, "opts": true, "this": true}

func generic(name string) bool { return genericNames[strings.ToLower(name)] }

// baseHint names the address of a dynamic URL head: the env variable or
// config key it reads (env.vars.X_URL, requireEnv('X_URL'), process.env.X),
// following local consts, getters (this.baseUrl) and same-file helper
// functions to where the value comes from; "" when only generic names show.
func (a *analyzer) baseHint(n, depth int) string {
	if n <= 0 || depth > 4 {
		return ""
	}
	switch a.kind(n) {
	case "member_expression":
		obj, prop, _ := a.memberParts(n)
		if obj >= 0 && a.kind(obj) == "this" {
			if h := a.returnHint(a.classOf(a.owner[n])+"."+prop, depth); h != "" {
				return h
			}
		}
		if !generic(prop) {
			return prop
		}
	case "identifier":
		name := a.text(n)
		if v, ok := a.local(n, name); ok {
			if h := a.baseHint(v, depth+1); h != "" {
				return h
			}
		}
		if !generic(name) {
			return name
		}
	case "call_expression":
		if as := a.args(n); len(as) > 0 {
			if s, ok := a.stringValue(as[0]); ok {
				return s // requireEnv('X_URL'), config.get('x.url')
			}
			if len(as) == 1 {
				if h := a.baseHint(as[0], depth+1); h != "" {
					return h // String(env.X_URL)
				}
			}
		}
		fn := a.callee(n)
		if fn >= 0 && a.kind(fn) == "identifier" {
			if h := a.returnHint(a.text(fn), depth); h != "" {
				return h
			}
		}
	case "template_string":
		for _, c := range a.named(n) {
			if a.kind(c) == "template_substitution" {
				if inner := a.named(c); len(inner) == 1 {
					return a.baseHint(inner[0], depth+1)
				}
			}
			if a.kind(c) == "string_fragment" {
				return ""
			}
		}
	case "binary_expression":
		return a.baseHint(a.field(n, "left"), depth+1)
	case "ternary_expression": // env.X ? String(env.X) : ''
		if h := a.baseHint(a.field(n, "consequence"), depth+1); h != "" {
			return h
		}
		return a.baseHint(a.field(n, "condition"), depth+1)
	case "await_expression", "parenthesized_expression", "as_expression", "satisfies_expression", "non_null_expression":
		if c := a.named(n); len(c) > 0 {
			return a.baseHint(c[0], depth+1)
		}
	}
	return ""
}

// returnHint: the base hint of what a same-file function or method (by
// qualified name) returns.
func (a *analyzer) returnHint(qual string, depth int) string {
	for s, sym := range a.f.symbols {
		if sym.qual != qual || (sym.kind != "function" && sym.kind != "method") {
			continue
		}
		if r := a.returned(a.symDecl[int32(s)]); r > 0 {
			return a.baseHint(r, depth+1)
		}
	}
	return ""
}

// returned: the expression of a function's first return (or its arrow body).
func (a *analyzer) returned(decl int) int {
	fn := decl
	if a.kind(decl) == "variable_declarator" {
		fn = a.field(decl, "value")
	}
	if fn <= 0 {
		return 0
	}
	body := a.field(fn, "body")
	if body < 0 {
		return 0
	}
	if a.kind(body) != "statement_block" {
		return body
	}
	out := 0
	a.t.Walk(body, func(j int) bool {
		if out > 0 {
			return false
		}
		if a.kind(j) == "return_statement" {
			if c := a.named(j); len(c) > 0 {
				out = c[0]
			}
			return false
		}
		return !a.isFunc(j)
	})
	return out
}

// wrapperDef is a function that makes an HTTP call with one of its
// parameters as the URL (or its tail): getJson(path) → fetch(`${base}${path}`).
// Each call of it in the file is an HTTP call with the argument as the URL.
type wrapperDef struct {
	sym         int32
	urlParam    int
	methodParam int // -1: method fixed (method)
	// methodKey: the method is that key of the methodParam object
	// (options.method ?? 'POST'), method its default
	methodKey string
	method    string
	post      []urlPart // URL parts after the parameter
	client    string
	prefix    string // declared wrapper base (httpWrappers prefix)
	test      bool   // a test helper around a test client (app.inject)
	// a local wrapper — a function const declared inside another function
	// (const send = (method, url) => app.inject({ method, url })), not a
	// symbol (sym -1): its name, the block that declares it (calls of the
	// name inside it are its calls) and its own function node
	local         string
	scope, fnNode int
}

// symParams lists a function symbol's parameter names by position ("" for
// destructured ones).
func (a *analyzer) symParams(sym int32) []string {
	decl, ok := a.symDecl[sym]
	if !ok {
		return nil
	}
	fn := decl
	switch a.kind(decl) {
	case "variable_declarator", "public_field_definition":
		fn = a.field(decl, "value")
	}
	return a.fnParams(fn)
}

// fnParams lists a function node's parameter names by position ("" for
// destructured ones).
func (a *analyzer) fnParams(fn int) []string {
	if fn < 0 {
		return nil
	}
	if p := a.field(fn, "parameter"); p >= 0 { // x => …
		return []string{a.text(p)}
	}
	ps := a.field(fn, "parameters")
	if ps < 0 {
		return nil
	}
	var out []string
	for _, c := range a.named(ps) {
		name := ""
		switch a.kind(c) {
		case "required_parameter", "optional_parameter":
			if pat := a.field(c, "pattern"); pat >= 0 && a.kind(pat) == "identifier" {
				name = a.text(pat)
			}
		case "identifier":
			name = a.text(c)
		}
		out = append(out, name)
	}
	return out
}

// noteWrapper records the HTTP call's function as a wrapper when the URL
// path comes from one of its parameters — the URL is the parameter, or a
// dynamic base followed by it (`${base}${path}`); a parameter further in
// (`/customers/${id}`) is only an id. true means the call itself is not a fact.
func (a *analyzer) noteWrapper(i int, h httpFact, parts []urlPart, methodNode int) bool {
	if len(parts) == 0 {
		return false
	}
	if h.sym >= 0 {
		if w, ok := a.wrapperOf(a.symParams(h.sym), h, parts, methodNode); ok {
			w.sym = h.sym
			a.wrappers = append(a.wrappers, w)
			return true
		}
	}
	if fn, name, scope := a.localFunction(i); fn >= 0 {
		if w, ok := a.wrapperOf(a.fnParams(fn), h, parts, methodNode); ok {
			w.sym, w.local, w.scope, w.fnNode = -1, name, scope, fn
			a.wrappers = append(a.wrappers, w)
			return true
		}
	}
	return false
}

// wrapperOf is the wrapper a function with params is when the URL parts
// come from one of them (see noteWrapper).
func (a *analyzer) wrapperOf(params []string, h httpFact, parts []urlPart, methodNode int) (wrapperDef, bool) {
	index := func(n int) int {
		if n <= 0 || (a.kind(n) != "identifier" && a.kind(n) != "shorthand_property_identifier") {
			return -1
		}
		for k, p := range params {
			if p != "" && p == a.text(n) {
				return k
			}
		}
		return -1
	}
	for k, p := range parts {
		if k > 1 || (k == 1 && !parts[0].dynamic) {
			break
		}
		pi := -1
		if p.dynamic {
			pi = index(p.node)
		}
		if pi < 0 {
			continue
		}
		w := wrapperDef{urlParam: pi, methodParam: index(methodNode), method: h.method, post: parts[k+1:], client: h.client, prefix: h.prefix, test: h.test}
		if k == 1 && w.client == "" {
			w.client = baseClient(a.baseHint(parts[0].node, 0))
		}
		return w, true
	}
	return wrapperDef{}, false
}

// localFunction is the innermost function around node i when it is a
// named function declared inside another function and not a symbol:
// const send = (…) => …, const send = function (…) {…}, function send(…) {…}
// in a function body. scope is the block that declares it.
func (a *analyzer) localFunction(i int) (fn int, name string, scope int) {
	for n := a.parent(i); n > 0; n = a.parent(n) {
		switch a.kind(n) {
		case "arrow_function", "function_expression", "function", "function_declaration":
		default:
			continue
		}
		decl := n
		if a.kind(n) != "function_declaration" {
			decl = a.parent(n)
			if decl <= 0 || a.kind(decl) != "variable_declarator" || a.field(decl, "value") != n {
				return -1, "", 0
			}
		}
		nm := a.field(decl, "name")
		if nm < 0 || a.kind(nm) != "identifier" {
			return -1, "", 0
		}
		for _, d := range a.symDecl {
			if d == decl {
				return -1, "", 0 // a symbol: noteWrapper's own case
			}
		}
		block := a.parent(decl)
		if a.kind(block) == "lexical_declaration" || a.kind(block) == "variable_declaration" {
			block = a.parent(block)
		}
		if block <= 0 || a.kind(block) != "statement_block" {
			return -1, "", 0 // declared at the top level: a symbol's business
		}
		return n, a.text(nm), block
	}
	return -1, "", 0
}

// inside reports whether node i lies within node anc.
func (a *analyzer) inside(i, anc int) bool {
	for n := i; n > 0; n = a.parent(n) {
		if n == anc {
			return true
		}
	}
	return false
}

// expandWrappers turns every call of a wrapper in the file — getJson(…) for
// a function, this.fetch(…) for a method of the same class — into an HTTP
// call with the argument as the URL.
func (a *analyzer) expandWrappers() {
	if len(a.wrappers) == 0 {
		return
	}
	for i := range a.t.Nodes {
		if a.kind(i) != "call_expression" {
			continue
		}
		fn := a.callee(i)
		qual := ""
		switch {
		case fn < 0:
			continue
		case a.kind(fn) == "identifier":
			qual = a.text(fn)
		default:
			if o, prop, ok := a.memberParts(fn); ok && a.kind(o) == "this" {
				qual = a.classOf(a.owner[i]) + "." + prop
			}
		}
		if qual == "" {
			continue
		}
		for _, w := range a.wrappers {
			if w.sym < 0 {
				if w.local != qual || !a.inside(i, w.scope) || a.inside(i, w.fnNode) {
					continue
				}
			} else if a.f.symbols[w.sym].qual != qual || a.owner[i] == w.sym {
				continue
			}
			a.wrapperCall(i, w)
			break
		}
	}
}

func (a *analyzer) wrapperCall(i int, w wrapperDef) {
	as := a.args(i)
	if w.urlParam >= len(as) {
		return
	}
	arg := a.urlParts(as[w.urlParam], 0)
	h := httpFact{line: a.line(i), sym: a.owner[i], method: w.method, client: w.client, test: w.test}
	if w.methodParam >= 0 && w.methodParam < len(as) {
		m := as[w.methodParam]
		if w.methodKey != "" {
			m = -1
			if o := as[w.methodParam]; a.kind(o) == "object" {
				if v, ok := a.objectProps(o)[w.methodKey]; ok {
					m = v
				}
			}
		}
		if m > 0 {
			if s, ok := a.stringValue(m); ok {
				h.method = strings.ToUpper(s)
			}
		}
	}
	parts := append(append([]urlPart{}, arg...), w.post...)
	u, ok := joinURLParts(parts)
	if !ok {
		if !h.test {
			a.f.unseen = append(a.f.unseen, unseenFact{line: h.line, kind: UnseenHTTPDynamic, note: clip(a.text(as[w.urlParam]), 80)})
		}
		return
	}
	if h.client == "" && arg[0].dynamic {
		h.client = baseClient(a.baseHint(arg[0].node, 0))
	}
	h.url = withPrefix(w.prefix, u)
	a.f.http = append(a.f.http, h)
}
