package extract

import (
	"cmp"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
)

// roleNames is the binding set of an HTTP client role.
func (a *analyzer) roleNames(role string) map[string]bool {
	switch role {
	case rulepack.RoleAxios:
		return a.axiosNames
	case rulepack.RoleKy:
		return a.kyNames
	}
	return a.fetchNames
}

// noteClientImport remembers bindings of HTTP client and table modules (rule packs).
func (a *analyzer) noteClientImport(spec string, b binding) {
	for _, w := range a.rules.HTTPWrappers {
		if w.Matches(spec, b.imported) {
			a.wrapperFns[b.local] = w
			return
		}
	}
	for _, m := range a.rules.ClientModules {
		if m.Module == spec && slices.Contains(m.Imports, b.imported) {
			a.roleNames(m.Role)[b.local] = true
			return
		}
	}
	for _, m := range a.rules.TestClientModules {
		if m.Module == spec && slices.Contains(m.Imports, b.imported) {
			a.testClientNames[b.local] = true
			return
		}
	}
	for _, prefix := range a.rules.TableModulePrefixes {
		if strings.HasPrefix(spec, prefix) {
			if ta, ok := a.rules.TableFunctions[b.imported]; ok {
				a.tableFns[b.local] = ta
			}
			return
		}
	}
}

// factoryKey is the base URL option of a client instance factory call
// recv.prop(…), "" when it is not one.
func (a *analyzer) factoryKey(recv, prop string) string {
	for _, m := range a.rules.ClientModules {
		if k, ok := m.Factories[prop]; ok && a.roleNames(m.Role)[recv] {
			return k
		}
	}
	if a.clientNames[recv] {
		return a.rules.InstanceFactories[prop]
	}
	return ""
}

// isClientNode: o is an HTTP client (axios, ky, an instance, or an imported binding named like one).
func (a *analyzer) isClientNode(o int) bool {
	n := a.baseName(o)
	return a.axiosNames[n] || a.kyNames[n] || a.clientNames[n]
}

// hookVerb is a verb function taken from a client hook: get in
// const { get } = useApi().
type hookVerb struct{ method, hook string }

// onDeclarator records const api = axios.create({ baseURL }), const s =
// pgSchema('x') and client hooks: const api = useApi() / const { get } = useApi().
func (a *analyzer) onDeclarator(i int) {
	name, val := a.field(i, "name"), a.field(i, "value")
	for val >= 0 && a.kind(val) == "await_expression" {
		if c := a.named(val); len(c) == 1 {
			val = c[0]
		} else {
			break
		}
	}
	if name < 0 || val < 0 || a.kind(val) != "call_expression" {
		return
	}
	fn := a.callee(val)
	n := a.text(name)
	if fn >= 0 && a.kind(fn) == "identifier" {
		if a.rules.SchemaFunctions[a.text(fn)] {
			a.schemaNames[n] = true
		}
		a.onClientHook(name, a.text(fn))
		return
	}
	o, prop, ok := a.memberParts(fn)
	if !ok {
		return
	}
	baseKey := a.factoryKey(a.baseName(o), prop)
	if baseKey == "" {
		return
	}
	base := ""
	if as := a.args(val); len(as) > 0 && a.kind(as[0]) == "object" {
		if v, ok := a.objectProps(as[0])[baseKey]; ok {
			base, _ = a.urlValue(v, 0)
		}
	}
	a.clientNames[n] = true
	a.f.clients = append(a.f.clients, clientDef{local: n, base: urlPath(base)})
}

// onClientHook: the result of a client hook (httpClients.clientHooks) is a
// client; its destructured verbs are HTTP functions.
func (a *analyzer) onClientHook(name int, hook string) {
	if a.rules.ClientHooks == nil || !a.rules.ClientHooks.MatchString(hook) || !(a.imported[hook] || a.topLevel[hook]) {
		return
	}
	switch a.kind(name) {
	case "identifier":
		a.clientNames[a.text(name)] = true
	case "object_pattern":
		for _, p := range a.named(name) {
			key, local := "", ""
			switch a.kind(p) {
			case "shorthand_property_identifier_pattern":
				key, local = a.text(p), a.text(p)
			case "pair_pattern":
				k, v := a.field(p, "key"), a.field(p, "value")
				if k < 0 || v < 0 || a.kind(v) != "identifier" {
					continue
				}
				key, local = a.text(k), a.text(v)
			}
			if m, ok := a.rules.Verbs[key]; ok {
				a.hookVerbs[local] = hookVerb{method: m, hook: hook}
			}
		}
	}
}

// httpCall records axios/ky/fetch/$fetch calls and instance calls.
func (a *analyzer) httpCall(i, fn int) {
	as := a.args(i)
	if len(as) == 0 {
		return
	}
	h := httpFact{line: a.line(i), sym: a.owner[i]}
	urlArg, cfg := -1, -1
	switch a.kind(fn) {
	case "identifier":
		n := a.text(fn)
		switch {
		case a.fetchNames[n] || a.rules.ClientFunctions[n] || a.kyNames[n]:
			h.method, urlArg = "GET", as[0]
			if len(as) > 1 {
				cfg = as[1]
			}
		case a.axiosNames[n] || a.clientNames[n]:
			h.method, urlArg, h.client, h.viaInstance = "GET", as[0], n, a.clientNames[n] || !a.axiosNames[n]
			if len(as) > 1 {
				cfg = as[1]
			}
		default:
			if w, ok := a.wrapperFns[n]; ok {
				a.declaredWrapperCall(i, h, w)
				return
			}
			v, ok := a.hookVerbs[n]
			if !ok || !a.looksLikeURL(as[0]) && a.kind(as[0]) != "identifier" {
				return
			}
			h.method, urlArg, h.client = v.method, as[0], v.hook
		}
	case "member_expression":
		o, prop, _ := a.memberParts(fn)
		bn := a.baseName(o)
		known := a.axiosNames[bn] || a.kyNames[bn] || a.clientNames[bn] || a.fetchNames[bn]
		if !known && !(a.imported[bn] || a.rules.HeuristicReceiver != nil && a.rules.HeuristicReceiver.MatchString(a.text(o))) {
			return
		}
		if m, ok := a.rules.Verbs[prop]; ok {
			h.method, urlArg = m, as[0]
		} else if prop == a.rules.RequestProperty && prop != "" && known {
			h.method, cfg = "GET", as[0]
		} else {
			return
		}
		if !a.axiosNames[bn] && !a.kyNames[bn] && !a.fetchNames[bn] {
			h.client, h.viaInstance = bn, true
		}
		if !known && !a.looksLikeURL(urlArg) {
			return
		}
	default:
		return
	}
	a.finishHTTP(i, h, urlArg, cfg)
}

// httpVerbs are the methods a verbPathCall argument names.
var httpVerbs = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true}

// verbPathCall records a call handing an HTTP verb and a path as its
// arguments — makeRestApiRequest(ctx, 'GET', '/tags'), api.call('/x',
// 'POST') — as a request through the project's own request function,
// whatever its name or however it builds the request inside (in another
// file, through config objects). A call handing a function too registers a
// handler (a server route), not a request.
func (a *analyzer) verbPathCall(i int) {
	method, urlArg := "", -1
	for _, x := range a.args(i) {
		switch a.kind(x) {
		case "arrow_function", "function_expression", "function":
			return
		case "string":
			if s, ok := a.stringValue(x); ok && httpVerbs[strings.ToUpper(s)] {
				if method != "" {
					return
				}
				method = strings.ToUpper(s)
				continue
			}
		}
		if urlArg < 0 && a.looksLikeURL(x) {
			urlArg = x
		}
	}
	if method == "" || urlArg < 0 {
		return
	}
	n := len(a.f.http)
	a.finishHTTP(i, httpFact{line: a.line(i), sym: a.owner[i], method: method}, urlArg, -1)
	if len(a.f.http) > n {
		if a.verbCalls == nil {
			a.verbCalls = map[int]bool{}
		}
		for k := n; k < len(a.f.http); k++ {
			a.verbCalls[k] = true
		}
	}
}

// dropWrappedVerbCalls drops a verbPathCall fact when the same call was read
// through a wrapper of this file too (send('POST', '/x') where send is a local
// wrapper): the wrapper's fact, which knows the client and its base, stays.
func (a *analyzer) dropWrappedVerbCalls() {
	if len(a.verbCalls) == 0 {
		return
	}
	drop := map[int]bool{}
	for j, h := range a.f.http {
		if a.verbCalls[j] && a.readElsewhere(j, h) {
			drop[j] = true
		}
	}
	kept := a.f.http[:0]
	for j, h := range a.f.http {
		if !drop[j] {
			kept = append(kept, h)
		}
	}
	a.f.http = kept
	a.verbCalls = nil
}

func (a *analyzer) readElsewhere(j int, h httpFact) bool {
	for k, o := range a.f.http {
		if k != j && !a.verbCalls[k] && o.line == h.line && o.sym == h.sym && o.method == h.method {
			return true
		}
	}
	return false
}

// testHTTPCall records, in a test a runner runs, a request the test sends
// to the app it tests (testClients rules) as a test HTTP call:
// app.inject({ method, url }) and app.inject('/x') (a testClients method),
// app.inject().post('/x') (a verb on that method called with no argument),
// request(app).post('/x') (a verb on a call of a testClients module binding).
// The verbs and the method / url keys are those of httpClients. A method call
// whose argument is neither a URL nor a config with the url key
// (TestBed.inject(Service)) is not a request.
func (a *analyzer) testHTTPCall(i, fn int) {
	if a.kind(fn) != "member_expression" {
		return
	}
	o, prop, ok := a.memberParts(fn)
	as := a.args(i)
	if !ok || len(as) == 0 {
		return
	}
	h := httpFact{line: a.line(i), sym: a.owner[i], test: true}
	if a.rules.TestClientMethods[prop] {
		switch {
		case a.kind(as[0]) == "object":
			if _, ok := a.objectProps(as[0])[a.rules.URLKey]; !ok {
				return
			}
		case !a.looksLikeURL(as[0]):
			return
		}
		h.method = "GET"
		a.finishHTTP(i, h, as[0], -1)
		return
	}
	m, ok := a.rules.Verbs[prop]
	if !ok || a.kind(o) != "call_expression" {
		return
	}
	switch inner := a.callee(o); a.kind(inner) {
	case "member_expression": // app.inject().post('/x')
		if _, ip, ok := a.memberParts(inner); !ok || !a.rules.TestClientMethods[ip] || len(a.args(o)) > 0 {
			return
		}
	case "identifier": // request(app).post('/x')
		if !a.testClientNames[a.text(inner)] {
			return
		}
	default:
		return
	}
	h.method = m
	a.finishHTTP(i, h, as[0], -1)
}

// declaredWrapperCall reads a call of a declared wrapper (httpWrappers):
// the URL at urlArg (or a config object there), the method from methodArg,
// the config object or the declared method.
func (a *analyzer) declaredWrapperCall(i int, h httpFact, w rulepack.HTTPWrapper) {
	as := a.args(i)
	if w.URLArg >= len(as) {
		return
	}
	h.method, h.prefix, h.client = cmp.Or(w.Method, "GET"), w.Prefix, ""
	cfg := -1
	if w.ConfigArg != nil && *w.ConfigArg < len(as) {
		cfg = as[*w.ConfigArg]
	}
	if w.MethodArg != nil && *w.MethodArg < len(as) {
		if s, ok := a.stringValue(as[*w.MethodArg]); ok {
			h.method = strings.ToUpper(s)
		}
	}
	a.finishHTTP(i, h, as[w.URLArg], cfg)
}

// finishHTTP fills url/method from the url argument and/or a config object.
func (a *analyzer) finishHTTP(i int, h httpFact, urlArg, cfg int) {
	if urlArg >= 0 && a.kind(urlArg) == "object" {
		cfg, urlArg = urlArg, -1
	}
	methodNode := -1
	if cfg >= 0 && a.kind(cfg) == "object" {
		props := a.objectProps(cfg)
		if m, ok := props[a.rules.MethodKey]; ok {
			methodNode = m
			if s, ok := a.stringValue(m); ok {
				h.method = strings.ToUpper(s)
			}
		}
		if u, ok := props[a.rules.URLKey]; ok && urlArg < 0 {
			urlArg = u
		}
	}
	if urlArg < 0 {
		return
	}
	parts := a.urlParts(urlArg, 0)
	if lits := a.urlLiterals(firstPart(parts)); len(lits) > 0 {
		// a URL parameter typed '/tags' | '/annotation-tags': a request to each
		for _, l := range lits {
			a.addHTTP(h, urlArg, append([]urlPart{{text: l}}, parts[1:]...))
		}
		return
	}
	if a.noteWrapper(i, h, parts, methodNode) {
		return
	}
	a.addHTTP(h, urlArg, parts)
}

// addHTTP records the request of URL parts, or the URL as unseen when it is
// built at run time.
func (a *analyzer) addHTTP(h httpFact, urlArg int, parts []urlPart) {
	u, ok := joinURLParts(parts)
	if !ok && h.test {
		return // a test's request built at run time: nothing the app depends on goes unseen
	}
	if !ok {
		a.f.unseen = append(a.f.unseen, unseenFact{line: h.line, kind: UnseenHTTPDynamic, note: clip(a.text(urlArg), 80)})
		return
	}
	h.url = withPrefix(h.prefix, u)
	if h.client == "" && parts[0].dynamic {
		h.client = baseClient(a.baseHint(parts[0].node, 0))
	}
	a.f.http = append(a.f.http, h)
}

// withPrefix puts a declared wrapper's base before a path URL ("/api" +
// "/websites"), unless the URL already starts with it.
func withPrefix(prefix, u string) string {
	if prefix == "" || !strings.HasPrefix(u, "/") || u == prefix || strings.HasPrefix(u, strings.TrimSuffix(prefix, "/")+"/") {
		return u
	}
	return strings.TrimSuffix(prefix, "/") + u
}

// looksLikeURL: an argument whose value starts with "/" or http(s)://: a
// literal or template, or a same-file string const alone or leading a
// template (QUOTATIONS, `${QUOTATIONS}/${id}` with const
// QUOTATIONS = '/dojang/quotations') — urlParts resolves the
// consts — or a concatenation that starts with such a literal ('/x/' + id).
func (a *analyzer) looksLikeURL(i int) bool {
	if i < 0 {
		return false
	}
	switch a.kind(i) {
	case "string", "template_string", "identifier", "binary_expression":
		parts := a.urlParts(i, 0)
		if len(parts) == 0 {
			return false
		}
		if parts[0].dynamic {
			return len(a.urlLiterals(parts[0])) > 0
		}
		return urlLike(parts[0].text)
	}
	return false
}

func firstPart(parts []urlPart) urlPart {
	if len(parts) == 0 {
		return urlPart{}
	}
	return parts[0]
}

func urlLike(s string) bool {
	return strings.HasPrefix(s, "/") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// urlLiterals are the URLs a dynamic leading URL part can be when it is a
// function parameter whose declared type is a union of string literals that
// look like URLs (endpoint: '/tags' | '/annotation-tags', or a same-file
// type alias of it); nil otherwise.
func (a *analyzer) urlLiterals(p urlPart) []string {
	if !p.dynamic || p.node <= 0 || a.kind(p.node) != "identifier" {
		return nil
	}
	lits := a.paramLiterals(p.node)
	for _, l := range lits {
		if !urlLike(l) {
			return nil
		}
	}
	return lits
}

// paramLiterals: the string literals the declared type of the parameter an
// identifier names allows, from the innermost function declaring it.
func (a *analyzer) paramLiterals(id int) []string {
	name := a.text(id)
	for n := a.parent(id); n > 0; n = a.parent(n) {
		ps := a.field(n, "parameters")
		if ps < 0 {
			continue
		}
		for _, c := range a.named(ps) {
			if k := a.kind(c); k != "required_parameter" && k != "optional_parameter" {
				continue
			}
			if pat := a.field(c, "pattern"); pat < 0 || a.text(pat) != name {
				continue
			}
			if ty := a.field(c, "type"); ty >= 0 {
				return a.typeLiterals(ty, 0)
			}
			return nil
		}
	}
	return nil
}

// typeLiterals: the strings a type allows when it is a string literal or a
// union of them, through same-file type aliases; nil for any other type.
func (a *analyzer) typeLiterals(t, depth int) []string {
	if depth > 3 {
		return nil
	}
	switch a.kind(t) {
	case "type_annotation", "parenthesized_type", "literal_type":
		if c := a.named(t); len(c) == 1 {
			if s, ok := a.stringValue(c[0]); ok {
				return []string{s}
			}
			return a.typeLiterals(c[0], depth)
		}
	case "union_type":
		var out []string
		for _, c := range a.named(t) {
			ls := a.typeLiterals(c, depth)
			if ls == nil {
				return nil
			}
			out = append(out, ls...)
		}
		return out
	case "type_identifier":
		for i := range a.t.Nodes {
			if a.kind(i) != "type_alias_declaration" {
				continue
			}
			if nm := a.field(i, "name"); nm >= 0 && a.text(nm) == a.text(t) {
				if v := a.field(i, "value"); v >= 0 {
					return a.typeLiterals(v, depth+1)
				}
			}
		}
	}
	return nil
}

// urlValue turns a URL expression into a pattern: literals kept, ${…} and
// other dynamic parts become :param, a leading dynamic part (a host from
// env/config) is dropped. Identifiers resolve to same-file string consts.
func (a *analyzer) urlValue(i, depth int) (string, bool) {
	return joinURLParts(a.urlParts(i, depth))
}

// joinURLParts builds the pattern of urlValue from its parts.
func joinURLParts(parts []urlPart) (string, bool) {
	if len(parts) == 0 {
		return "", false
	}
	allDynamic := true
	for _, p := range parts {
		if !p.dynamic {
			allDynamic = false
		}
	}
	if allDynamic {
		return "", false
	}
	if parts[0].dynamic && (len(parts) == 1 || strings.HasPrefix(parts[1].text, "/") || strings.HasPrefix(parts[1].text, "?")) {
		parts = parts[1:]
	}
	var b strings.Builder
	for _, p := range parts {
		if p.dynamic {
			b.WriteString(":param")
		} else {
			b.WriteString(p.text)
		}
	}
	return b.String(), true
}

type urlPart struct {
	text    string
	dynamic bool
	node    int // the expression of a dynamic part (0 = unknown)
}

func (a *analyzer) urlParts(i, depth int) []urlPart {
	if s, ok := a.stringValue(i); ok {
		return []urlPart{{text: s}}
	}
	switch a.kind(i) {
	case "template_string":
		var out []urlPart
		for _, c := range a.named(i) {
			switch a.kind(c) {
			case "string_fragment", "escape_sequence":
				out = append(out, urlPart{text: a.text(c)})
			case "template_substitution":
				out = append(out, a.substitution(c, depth)...)
			}
		}
		return out
	case "binary_expression":
		l, r := a.field(i, "left"), a.field(i, "right")
		op := a.field(i, "operator")
		if l < 0 || r < 0 || op < 0 || a.text(op) != "+" {
			return []urlPart{{dynamic: true, node: i}}
		}
		return append(a.urlParts(l, depth), a.urlParts(r, depth)...)
	case "identifier":
		if v, ok := a.local(i, a.text(i)); ok && depth < 3 {
			if ps := a.urlParts(v, depth+1); len(ps) > 0 {
				return ps
			}
		}
	case "parenthesized_expression", "as_expression", "satisfies_expression", "non_null_expression":
		if c := a.named(i); len(c) > 0 {
			return a.urlParts(c[0], depth)
		}
	case "call_expression":
		if ps := a.builtURL(i, depth); len(ps) > 0 {
			return ps
		}
	}
	return []urlPart{{dynamic: true, node: i}}
}

// builtURL: a call of a path builder of the file — a const arrow function
// whose body is the path (`const logPath = (id) => "/logs/" + id`) — is
// the path its body builds, its parameters dynamic. Nil for anything else.
func (a *analyzer) builtURL(call, depth int) []urlPart {
	fn := a.callee(call)
	if fn < 0 || a.kind(fn) != "identifier" || depth >= 3 {
		return nil
	}
	v, ok := a.local(fn, a.text(fn))
	if !ok || a.kind(v) != "arrow_function" {
		return nil
	}
	body := a.field(v, "body")
	if body < 0 || a.kind(body) == "statement_block" {
		return nil
	}
	ps := a.urlParts(body, depth+1)
	if len(ps) == 0 || len(ps) == 1 && ps[0].dynamic {
		return nil
	}
	return ps
}

// substitution: ${CONST} resolves to its value, ${pathOf(x)} to the path a
// path builder of the file makes (builtURL), anything else is dynamic.
func (a *analyzer) substitution(c, depth int) []urlPart {
	inner := a.named(c)
	if len(inner) == 1 && a.kind(inner[0]) == "identifier" {
		if v, ok := a.local(inner[0], a.text(inner[0])); ok && depth < 3 {
			ps := a.urlParts(v, depth+1)
			if len(ps) > 0 && !(len(ps) == 1 && ps[0].dynamic) {
				return ps
			}
		}
	}
	if len(inner) == 1 && a.kind(inner[0]) == "call_expression" {
		if ps := a.builtURL(inner[0], depth); len(ps) > 0 {
			return ps
		}
	}
	if len(inner) == 1 {
		return []urlPart{{dynamic: true, node: inner[0]}}
	}
	return []urlPart{{dynamic: true}}
}

// urlPath keeps only the path of an absolute URL ("https://h/v1" → "/v1").
func urlPath(u string) string {
	for _, s := range []string{"https://", "http://", "//"} {
		if rest, ok := strings.CutPrefix(u, s); ok {
			if j := strings.IndexByte(rest, '/'); j >= 0 {
				return rest[j:]
			}
			return ""
		}
	}
	return u
}

// onRouteObject reads client router route records { path, component, children }
// by the clientRoutes rules (Vue Router, React Router).
func (a *analyzer) onRouteObject(i int) {
	if !a.rules.Client(a.deps) {
		return
	}
	props := a.objectProps(i)
	pv, ok := props[a.rules.ClientPathKey]
	if !ok {
		return
	}
	p, ok := a.stringValue(pv)
	if !ok || !hasAnyKey(props, a.rules.RouteKeys) {
		return
	}
	fw := a.rules.ClientFramework(a.deps, func(k string) bool { _, ok := props[k]; return ok })
	full := p
	if !strings.HasPrefix(p, "/") {
		if parent, ok := a.parentRoutePath(i); ok {
			full = joinPath(parent, p)
		}
	}
	r := routeFact{framework: fw, method: "GET", path: full, line: a.line(i), sym: a.owner[i], title: a.routeTitle(props)}
	for _, k := range a.rules.ComponentKeys {
		if v, ok := props[k]; ok {
			a.routeComponent(&r, v)
			break
		}
	}
	a.f.routes = append(a.f.routes, r)
}

func hasAnyKey(m map[string]int, keys []string) bool {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

// parentRoutePath: the full path of the route record whose children array holds i.
func (a *analyzer) parentRoutePath(i int) (string, bool) {
	arr := a.parent(i)
	if arr < 0 || a.kind(arr) != "array" {
		return "", false
	}
	pair := a.parent(arr)
	if pair < 0 || a.kind(pair) != "pair" {
		return "", false
	}
	k := a.field(pair, "key")
	if k < 0 || a.rules.ChildrenKey == "" || a.text(k) != a.rules.ChildrenKey {
		return "", false
	}
	obj := a.parent(pair)
	pv, ok := a.objectProps(obj)[a.rules.ClientPathKey]
	if !ok {
		return "", false
	}
	p, ok := a.stringValue(pv)
	if !ok {
		return "", false
	}
	if strings.HasPrefix(p, "/") {
		return p, true
	}
	if pp, ok := a.parentRoutePath(obj); ok {
		return joinPath(pp, p), true
	}
	return p, true
}

// routeComponent: component: Comp | () => import('./X.vue') | <Comp />.
func (a *analyzer) routeComponent(r *routeFact, v int) {
	switch a.kind(v) {
	case "identifier":
		r.handler = a.text(v)
		return
	}
	a.t.Walk(v, func(j int) bool {
		if r.handler != "" || r.spec != "" {
			return false
		}
		switch a.kind(j) {
		case "call_expression":
			if fn := a.callee(j); fn >= 0 && a.kind(fn) == "import" {
				if as := a.args(j); len(as) > 0 {
					r.spec, _ = a.stringValue(as[0])
				}
				return false
			}
		case "jsx_self_closing_element", "jsx_opening_element":
			if n := a.field(j, "name"); n >= 0 && a.kind(n) == "identifier" {
				r.handler = a.text(n)
			}
			return false
		}
		return true
	})
}
