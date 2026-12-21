package extract

import (
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
)

// serverCall detects route registrations and plugin/router mounts by the
// serverRoutes rules (rule packs).
func (a *analyzer) serverCall(i, fn int) {
	if !a.rules.Server(a.deps) {
		return
	}
	o, prop, ok := a.memberParts(fn)
	if !ok || a.isClientNode(o) {
		return
	}
	as := a.args(i)
	if m, ok := a.rules.Mounts[prop]; ok {
		switch m.Form {
		case rulepack.MountPrefixOption:
			a.fastifyRegister(i, o, as, m)
		case rulepack.MountUse:
			a.useMount(i, o, as, m)
		case rulepack.MountRoute:
			a.routeCall(i, o, as, m)
		case rulepack.MountRouteMap:
			a.routeMap(i, o, as, m)
		}
		return
	}
	if a.rules.GlobalPrefix[prop] {
		if len(as) > 0 {
			if s, ok := a.stringValue(as[0]); ok {
				a.f.nestRoots = append(a.f.nestRoots, s)
			} else {
				// setGlobalPrefix(config value): the routes have a prefix the
				// extractor cannot read; the workspace link lets calls carry one.
				a.f.unseen = append(a.f.unseen, unseenFact{line: a.line(i), kind: UnseenRoutePrefix, note: clip(a.text(as[0]), 80)})
			}
		}
		return
	}
	if mc, ok := a.rules.MethodCalls[prop]; ok {
		a.methodRoute(i, o, as, mc)
	}
}

// argAt is the argument at pos (-1: the last), or -1.
func argAt(as []int, pos int) int {
	if pos < 0 {
		pos = len(as) + pos
	}
	if pos < 0 || pos >= len(as) {
		return -1
	}
	return as[pos]
}

// methodRoute: app.get('/p', [opts,] handler).
func (a *analyzer) methodRoute(i, o int, as []int, mc rulepack.MethodCall) {
	if len(as) < max(2, mc.PathArg+1) {
		return
	}
	last, pathArg := argAt(as, mc.HandlerArg), as[mc.PathArg]
	if last < 0 || !a.isFunc(last) && !a.rules.Receivers[a.baseName(o)] {
		return
	}
	p, ok := a.pathValue(pathArg)
	if !ok {
		a.f.unseen = append(a.f.unseen, unseenFact{line: a.line(i), kind: UnseenRouteDynamic, note: clip(a.text(pathArg), 80)})
		p = dynamicPath(a.text(pathArg))
	}
	r := routeFact{method: mc.Method, path: p, line: a.line(i), owner: a.ownerKey(i, o), sym: a.owner[i]}
	if a.kind(last) == "identifier" {
		r.handler = a.text(last)
	}
	a.f.routes = append(a.f.routes, r)
}

// routeCall: fastify instance.route({ method, url, handler }) or hono app.route('/p', sub).
func (a *analyzer) routeCall(i, o int, as []int, m rulepack.Mount) {
	if len(as) == 0 {
		return
	}
	if p, ok := a.pathValue(as[0]); ok && len(as) >= 2 {
		a.addMount(i, o, as[len(as)-1], p)
		return
	}
	if a.kind(as[0]) != "object" {
		return
	}
	props := a.objectProps(as[0])
	u, ok := -1, false
	for _, k := range m.PathKeys {
		if u, ok = props[k]; ok {
			break
		}
	}
	if !ok {
		return
	}
	p, ok := a.pathValue(u)
	if !ok {
		a.f.unseen = append(a.f.unseen, unseenFact{line: a.line(i), kind: UnseenRouteDynamic, note: clip(a.text(u), 80)})
		if _, has := props[m.HandlerKey]; m.HandlerKey == "" || !has {
			return
		}
		p = dynamicPath(a.text(u))
	}
	mv, has := props[m.MethodKey]
	if !has {
		mv = -1
	}
	for _, method := range a.methodsOf(mv) {
		r := routeFact{method: method, path: p, line: a.line(i), owner: a.ownerKey(i, o), sym: a.owner[i]}
		if h, ok := props[m.HandlerKey]; ok && m.HandlerKey != "" && (a.kind(h) == "identifier" || a.kind(h) == "shorthand_property_identifier") {
			r.handler = a.text(h)
		}
		a.f.routes = append(a.f.routes, r)
	}
}

// dynamicPath names a route whose path is only known at run time
// (`fastify.route({ url, handler })` in a loop over configured paths) by
// the expression that holds it: `<url>`. The route still has a handler
// people ask about, but no request can be matched to it (httplink.go
// loadRoutes skips it).
func dynamicPath(expr string) string {
	return "<" + clip(strings.ReplaceAll(expr, "/", " "), 40) + ">"
}

// isDynamicPath reports a path made by dynamicPath, alone or behind a prefix.
func isDynamicPath(p string) bool {
	return strings.HasSuffix(p, ">") && strings.Contains(p, "<")
}

// methodsOf reads method: 'GET' or ['GET', 'HEAD'].
func (a *analyzer) methodsOf(v int) []string {
	if v < 0 {
		return []string{"ALL"}
	}
	if s, ok := a.stringValue(v); ok {
		return []string{strings.ToUpper(s)}
	}
	var out []string
	if a.kind(v) == "array" {
		for _, e := range a.named(v) {
			if s, ok := a.stringValue(e); ok {
				out = append(out, strings.ToUpper(s))
			}
		}
	}
	if len(out) == 0 {
		return []string{"ALL"}
	}
	return out
}

// fastifyRegister: instance.register(plugin, { prefix: 'p' }).
func (a *analyzer) fastifyRegister(i, o int, as []int, m rulepack.Mount) {
	if len(as) == 0 {
		return
	}
	prefix := ""
	if len(as) >= 2 && a.kind(as[1]) == "object" {
		if v, ok := a.objectProps(as[1])[m.PrefixKey]; ok {
			s, ok := a.pathValue(v)
			if !ok {
				return
			}
			prefix = s
		}
	}
	a.addMount(i, o, as[0], prefix)
}

// useMount: app.use('/p', mw, sub) / app.use(sub) / koa app.use(sub.routes()).
func (a *analyzer) useMount(i, o int, as []int, m rulepack.Mount) {
	if len(as) == 0 {
		return
	}
	prefix := ""
	if p, ok := a.pathValue(as[0]); ok {
		prefix = p
	}
	child := as[len(as)-1]
	if a.kind(child) == "call_expression" {
		// koa: router.routes() / router.middleware()
		co, prop, ok := a.memberParts(a.callee(child))
		if !ok || !slices.Contains(m.Unwrap, prop) {
			return
		}
		child = co
	}
	if a.kind(child) != "identifier" {
		return
	}
	a.addMount(i, o, child, prefix)
}

// routeMap: app.registerRoutes({ prefixBase: '/', routes: { name: plugin } }) —
// a route-map helper where each key is the prefix of its plugin.
func (a *analyzer) routeMap(i, o int, as []int, m rulepack.Mount) {
	if len(as) == 0 || a.kind(as[0]) != "object" {
		return
	}
	props := a.objectProps(as[0])
	base := ""
	if v, ok := props[m.BaseKey]; ok && m.BaseKey != "" {
		base, _ = a.pathValue(v)
	}
	routes, ok := props[m.MapKey]
	if !ok {
		return
	}
	if k := a.kind(routes); k == "identifier" || k == "shorthand_property_identifier" {
		if v, ok := a.localObject(a.text(routes)); ok {
			routes = v
		}
	}
	if a.kind(routes) != "object" {
		// registerRoutes({ routes }) with the map passed in from another file:
		// every plugin gets a key of it ("desk") before its paths, and the
		// extractor cannot read which. The workspace link lets calls carry one.
		a.f.unseen = append(a.f.unseen, unseenFact{line: a.line(i), kind: UnseenRoutePrefix, note: clip(a.text(routes), 80)})
		return
	}
	for key, v := range a.objectProps(routes) {
		a.addMount(i, o, v, joinPath(base, key))
	}
}

// localObject finds `const name = { … }` anywhere in this tree.
func (a *analyzer) localObject(name string) (int, bool) {
	for j := range a.t.Nodes {
		if a.kind(j) != "variable_declarator" {
			continue
		}
		n, v := a.field(j, "name"), a.field(j, "value")
		if n >= 0 && v >= 0 && a.text(n) == name && a.kind(v) == "object" {
			return v, true
		}
	}
	return 0, false
}

// addMount records parent(owner of the call) → child at prefix.
func (a *analyzer) addMount(i, o, child int, prefix string) {
	m := mountFact{parent: a.ownerKey(i, o), prefix: prefix, line: a.line(i)}
	switch {
	case a.kind(child) == "identifier" || a.kind(child) == "shorthand_property_identifier":
		m.child = a.text(child)
	case a.isFunc(child):
		m.child = inlineKey(a, child)
	case a.kind(child) == "call_expression" && a.kind(a.callee(child)) == "import":
		cas := a.args(child)
		if len(cas) == 0 {
			return
		}
		s, ok := a.stringValue(cas[0])
		if !ok {
			return
		}
		m.spec = s
	case a.kind(child) == "await_expression":
		if inner := a.named(child); len(inner) == 1 {
			a.addMount(i, o, inner[0], prefix)
		}
		return
	default:
		return
	}
	a.f.mounts = append(a.f.mounts, m)
}

func inlineKey(a *analyzer, fn int) string {
	return "#fn@" + itoa(int(a.t.Nodes[fn].Start)+a.lineOff*1_000_000)
}

// ownerKey names the router/plugin a call on receiver o registers into: the
// function whose parameter o is (fastify plugin style), else the top-level
// binding o itself (express/koa router variable).
func (a *analyzer) ownerKey(i, o int) string {
	r := a.baseName(o)
	if r == "" || r == "this" {
		return a.topDecl(i)
	}
	for p := a.parent(i); p > 0; p = a.parent(p) {
		if !a.isFunc(p) && a.kind(p) != "function_declaration" && a.kind(p) != "method_definition" {
			continue
		}
		if !a.hasParam(p, r) {
			continue
		}
		if a.isRegisterArg(p) {
			return inlineKey(a, p)
		}
		return a.topDecl(p)
	}
	if a.topLevel[r] || a.imported[r] {
		return r
	}
	return a.topDecl(i)
}

// isRegisterArg: fn is the plugin argument of x.register(fn, …).
func (a *analyzer) isRegisterArg(fn int) bool {
	args := a.parent(fn)
	if args < 0 || a.kind(args) != "arguments" {
		return false
	}
	c := a.parent(args)
	_, prop, ok := a.memberParts(a.callee(c))
	return ok && a.rules.MountProperty(prop)
}

func (a *analyzer) hasParam(fn int, name string) bool {
	if p := a.field(fn, "parameter"); p >= 0 {
		return a.text(p) == name
	}
	ps := a.field(fn, "parameters")
	if ps < 0 {
		return false
	}
	for _, p := range a.named(ps) {
		pat := a.field(p, "pattern")
		if pat < 0 {
			pat = p
		}
		if a.kind(pat) == "identifier" && a.text(pat) == name {
			return true
		}
	}
	return false
}

// topDecl names the top-level declaration that contains node i.
func (a *analyzer) topDecl(i int) string {
	top := i
	for top > 0 && a.parent(top) != 0 {
		top = a.parent(top)
	}
	if top <= 0 {
		return "#top"
	}
	d := top
	if a.kind(top) == "export_statement" {
		if a.hasToken(top, "default") {
			if l, ok := a.f.exports["default"]; ok {
				return l
			}
			return defaultLocal
		}
		if d = a.field(top, "declaration"); d < 0 {
			return "#top"
		}
	}
	switch a.kind(d) {
	case "lexical_declaration", "variable_declaration":
		for _, v := range a.named(d) {
			n := a.t.Nodes[v]
			if n.Start <= a.t.Nodes[i].Start && a.t.Nodes[i].End <= n.End {
				if name := a.field(v, "name"); name >= 0 {
					return a.text(name)
				}
			}
		}
	default:
		if name := a.field(d, "name"); name >= 0 {
			return a.text(name)
		}
	}
	return "#top"
}

// pathValue reads a route path: a string, or a template whose ${…} parts become :param.
func (a *analyzer) pathValue(i int) (string, bool) {
	if s, ok := a.stringValue(i); ok {
		return s, true
	}
	if a.kind(i) != "template_string" {
		return "", false
	}
	var b strings.Builder
	for _, c := range a.named(i) {
		switch a.kind(c) {
		case "string_fragment":
			b.WriteString(a.text(c))
		case "template_substitution":
			b.WriteString(":param")
		}
	}
	return b.String(), true
}

// onClassRoutes reads Nest controllers: @Controller('p') class with @Get(':id') methods,
// and controllers of that shape under a class decorator of another name.
func (a *analyzer) onClassRoutes(i int) {
	decs := a.decorators(i)
	if p := a.parent(i); p >= 0 && a.kind(p) == "export_statement" {
		decs = append(decs, a.decorators(p)...)
	}
	prefix, cls := "", ""
	for _, d := range decs {
		if name, arg := a.decoratorCall(d); a.rules.ClassDecorator(name, a.deps) {
			prefix, cls = a.decoratorPath(arg), name
		}
	}
	body := a.field(i, "body")
	if body < 0 {
		return
	}
	shape := false
	if cls == "" {
		// a controller under a decorator of another name (@RestController,
		// @JsonController): a class decorator taking a path, over methods
		// under the verb decorators
		for _, d := range decs {
			if name, arg := a.decoratorCall(d); arg >= 0 {
				if p, ok := a.pathValue(arg); ok && strings.HasPrefix(p, "/") {
					prefix, cls, shape = p, name, true
					break
				}
			}
		}
		if cls == "" {
			return
		}
	}
	var pending []int
	for _, m := range a.named(body) {
		switch a.kind(m) {
		case "decorator":
			pending = append(pending, m)
		case "method_definition":
			a.nestMethod(m, cls, prefix, pending, shape)
			pending = nil
		default:
			pending = nil
		}
	}
}

func (a *analyzer) nestMethod(m int, cls, prefix string, decs []int, shape bool) {
	for _, d := range decs {
		name, arg := a.decoratorCall(d)
		fw, method, ok := a.rules.DecoratorMethod(cls, name)
		if shape {
			fw, method, ok = a.rules.VerbDecorator(name)
		}
		if !ok {
			continue
		}
		a.f.routes = append(a.f.routes, routeFact{framework: fw, method: method,
			path: joinPath(prefix, a.decoratorPath(arg)), line: a.line(m), sym: a.symNode[m]})
	}
}

func (a *analyzer) decorators(i int) []int {
	var out []int
	for _, c := range a.t.Children(i) {
		if a.kind(c) == "decorator" {
			out = append(out, c)
		}
	}
	return out
}

// decoratorCall returns the decorator name and its first argument (-1 if none).
func (a *analyzer) decoratorCall(d int) (string, int) {
	for _, c := range a.named(d) {
		switch a.kind(c) {
		case "identifier":
			return a.text(c), -1
		case "call_expression":
			fn := a.callee(c)
			if fn < 0 || a.kind(fn) != "identifier" {
				return "", -1
			}
			if as := a.args(c); len(as) > 0 {
				return a.text(fn), as[0]
			}
			return a.text(fn), -1
		}
	}
	return "", -1
}

// decoratorPath reads 'p', ['p', …] or { path: 'p' }.
func (a *analyzer) decoratorPath(arg int) string {
	if arg < 0 {
		return ""
	}
	if s, ok := a.pathValue(arg); ok {
		return s
	}
	switch a.kind(arg) {
	case "array":
		if es := a.named(arg); len(es) > 0 {
			return a.decoratorPath(es[0])
		}
	case "object":
		if v, ok := a.objectProps(arg)["path"]; ok {
			return a.decoratorPath(v)
		}
	}
	return ""
}

// joinPath joins route path pieces with single slashes ("" and "/" are neutral).
func joinPath(parts ...string) string {
	var segs []string
	for _, p := range parts {
		for s := range strings.SplitSeq(p, "/") {
			if s != "" {
				segs = append(segs, s)
			}
		}
	}
	return "/" + strings.Join(segs, "/")
}
