package extract

import (
	"strings"
	"testing"
)

// registerRoutes with its map in hand gives each plugin its key as prefix; with
// the map passed in from another file (createPublicApp({ routes })) the
// prefix is unknown, and says so: the FE's /desk/v2/receipts must still reach
// the desk plugin's /v2/receipts.
func TestRouteMapPrefix(t *testing.T) {
	d := deps{"fastify": true}
	known := analyzeWith(t, "src/app.ts", `import desk from './desk/index.js';
const publicRoutes = { desk };
export function build(app) { app.registerRoutes({ prefixBase: '/', routes: publicRoutes }); }
`, d)
	if len(known.mounts) != 1 || known.mounts[0].prefix != "/desk" || known.mounts[0].child != "desk" {
		t.Errorf("mounts = %+v", known.mounts)
	}
	for _, u := range known.unseen {
		if u.kind == UnseenRoutePrefix {
			t.Errorf("a map in hand is not an unknown prefix: %+v", u)
		}
	}

	passed := analyzeWith(t, "src/app-factory.ts", `export function createPublicApp({ routes, databases }) {
  const app = fastify();
  app.registerRoutes({ routes });
  return app;
}
`, d)
	if len(passed.mounts) != 0 {
		t.Errorf("mounts = %+v", passed.mounts)
	}
	found := false
	for _, u := range passed.unseen {
		found = found || u.kind == UnseenRoutePrefix
	}
	if !found {
		t.Errorf("a map from elsewhere leaves the prefix unknown: %+v", passed.unseen)
	}
}

// A route whose path is configured at run time (fastify.route in a loop over
// the paths a config allows) is still the place its handler is served: it is
// a route named by the expression that holds the path, and stays unseen as a
// dynamic path. Without a handler it is no route. A request is never matched
// to it, even one whose own path is a parameter.
func TestDynamicRoutePath(t *testing.T) {
	f := analyzeWith(t, "src/cti/routes/callback.ts", `const callback = async (fastify, opts) => {
  const paths = allowedPaths(opts.config);
  const handler = async (request, reply) => reply.code(200).send();
  for (const url of paths) {
    fastify.route({ method: ['GET', 'POST'], url, handler });
  }
  fastify.route({ method: 'GET', url: opts.healthPath });
};
export default callback;
`, deps{"fastify": true})
	got := routesOf(f)
	want := []string{" GET <url>", " POST <url>"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("routes = %q, want %q", got, want)
	}
	if f.routes[0].handler != "handler" {
		t.Errorf("handler = %q", f.routes[0].handler)
	}
	n := 0
	for _, u := range f.unseen {
		if u.kind == UnseenRouteDynamic {
			n++
		}
	}
	if n != 2 {
		t.Errorf("unseen dynamic paths = %d, want 2", n)
	}
	for _, p := range []string{"<url>", "/cti/<url>", "/a/<b c>"} {
		if !isDynamicPath(p) {
			t.Errorf("isDynamicPath(%q) = false", p)
		}
	}
	if isDynamicPath("/users/:id") || isDynamicPath("/a/{b}") {
		t.Error("a parameter path is not dynamic")
	}
}

// A URL built by a path builder of the file — a const arrow whose body is the
// path — is the path it builds, alone or inside a template; a builder with a
// block body, or one building nothing fixed, stays unknown.
func TestBuiltURL(t *testing.T) {
	f := analyzeWith(t, "src/apis/ring.ts", "import axios from 'axios'\n"+
		"const logPath = (id: string) => `/cti/ring-logs/${encodeURIComponent(id)}`\n"+
		"const anyPath = (p: string) => p\n"+
		"const blockPath = (id: string) => { return `/x/${id}` }\n"+
		"export const answer = (id: string) => axios.post(`${logPath(id)}/answer`)\n"+
		"export const one = (id: string) => axios.get(logPath(id))\n"+
		"export const other = (p: string) => axios.get(anyPath(p))\n"+
		"export const block = (id: string) => axios.get(blockPath(id))\n", deps{"axios": true})
	got := httpOf(f)
	want := []string{
		"POST /cti/ring-logs/:param/answer  @answer",
		"GET /cti/ring-logs/:param  @one",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("http calls:\n got %q\nwant %q", got, want)
	}
}
