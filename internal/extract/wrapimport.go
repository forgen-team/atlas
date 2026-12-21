package extract

import "strings"

// A request wrapper (wrapperDef) declared at the top level of one file is
// called from others: useUpdateQuery(path) → post(path) in one file,
// useUpdateQuery('/websites') in a screen. The file declaring it keeps the
// wrapper as an exportedWrapper; a file calling an imported name with a URL
// argument keeps the call as a wrapCall; the snapshot link (linkHTTP) turns
// a wrapCall whose name resolves to an exportedWrapper into an HTTP call.

// exportedWrapper is a top-level wrapperDef with its parts read to text.
type exportedWrapper struct {
	sym         int32
	urlParam    int
	methodParam int
	method      string
	post        string // URL after the parameter, :param for dynamic parts
	client      string
	prefix      string
}

// wrapCall is a call of an imported name handing a URL (urls, by argument
// position) and maybe a verb (verbs, by position).
type wrapCall struct {
	name  string
	line  int
	sym   int32
	urls  map[int]string
	verbs map[int]string
}

// keepWrappers records the file's top-level request wrappers for the link.
func (a *analyzer) keepWrappers() {
	for _, w := range a.wrappers {
		if w.sym < 0 || w.test || w.methodKey != "" {
			continue
		}
		post, ok := "", true
		if len(w.post) > 0 {
			post, ok = joinURLParts(w.post)
		}
		if !ok {
			continue
		}
		a.f.wrappers = append(a.f.wrappers, exportedWrapper{sym: w.sym, urlParam: w.urlParam, methodParam: w.methodParam,
			method: w.method, post: post, client: w.client, prefix: w.prefix})
	}
}

// collectWrapCalls records calls of imported names with a URL argument
// (useUpdateQuery('/websites'), useDeleteQuery(`/users/${id}`)) whose name
// is no HTTP client of this file: the link decides whether the name is a
// request wrapper.
func (a *analyzer) collectWrapCalls() {
	for i := range a.t.Nodes {
		if a.kind(i) != "call_expression" {
			continue
		}
		fn := a.callee(i)
		if fn < 0 || a.kind(fn) != "identifier" {
			continue
		}
		n := a.text(fn)
		if !a.imported[n] || a.fetchNames[n] || a.axiosNames[n] || a.kyNames[n] || a.clientNames[n] || a.rules.ClientFunctions[n] {
			continue
		}
		if _, ok := a.wrapperFns[n]; ok {
			continue
		}
		if _, ok := a.hookVerbs[n]; ok {
			continue
		}
		c := wrapCall{name: n, line: a.line(i), sym: a.owner[i]}
		for k, x := range a.args(i) {
			if a.kind(x) == "string" {
				if s, ok := a.stringValue(x); ok && httpVerbs[strings.ToUpper(s)] {
					if c.verbs == nil {
						c.verbs = map[int]string{}
					}
					c.verbs[k] = strings.ToUpper(s)
					continue
				}
			}
			if !a.looksLikeURL(x) {
				continue
			}
			if u, ok := a.urlValue(x, 0); ok {
				if c.urls == nil {
					c.urls = map[int]string{}
				}
				c.urls[k] = u
			}
		}
		if len(c.urls) > 0 {
			a.f.wrapCalls = append(a.f.wrapCalls, c)
		}
	}
}

// linkWrapCalls turns each wrapCall whose name resolves to an exported
// request wrapper of another file into an HTTP call of the calling file.
func (l *linker) linkWrapCalls(out *linkOutput) error {
	for fi, f := range l.facts {
		for _, c := range f.wrapCalls {
			b, ok := l.bindings[fi][c.name]
			if !ok || b.res.status != resOK {
				continue
			}
			s, err := l.exportSym(b.res, b.imported, 0)
			if err != nil {
				return err
			}
			if s.file < 0 || s.file == fi {
				continue
			}
			for _, w := range l.facts[s.file].wrappers {
				if w.sym != s.sym {
					continue
				}
				u, ok := c.urls[w.urlParam]
				if !ok {
					continue
				}
				method := w.method
				if v, ok := c.verbs[w.methodParam]; ok && w.methodParam >= 0 {
					method = v
				}
				row := httpRow{file: fi, method: method, url: withPrefix(w.prefix, u+w.post), sym: c.sym, line: c.line}
				if strings.HasPrefix(w.client, basePrefix) {
					row.client = w.client
				}
				out.http = append(out.http, row)
				break
			}
		}
	}
	return nil
}
