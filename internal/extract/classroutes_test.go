package extract

import (
	"fmt"
	"slices"
	"testing"
)

func routesOf(f *facts) []string {
	var out []string
	for _, r := range f.routes {
		out = append(out, fmt.Sprintf("%s %s %s", r.framework, r.method, r.path))
	}
	return out
}

// TestClassRoutesByShape: a controller class under a decorator of another
// name than the pack's (n8n's @RestController, routing-controllers'
// @JsonController) is read by its shape — a class decorator taking a path,
// methods under the HTTP verb decorators — not only by the pack's name.
// A class with verb-named method decorators but no path decorator is none.
func TestClassRoutesByShape(t *testing.T) {
	src := "import { RestController, Get, Post, GlobalScope } from '@n8n/decorators'\n" +
		"@RestController('/tags')\nexport class TagsController {\n" +
		"  @Get('/')\n  @GlobalScope('tag:list')\n  async getAll() { return [] }\n\n" +
		"  @Post('/:id/copy')\n  async copy() { return 1 }\n}\n" +
		"@Injectable()\nexport class Cache {\n  @Get('x')\n  read() { return 1 }\n}\n"
	got := routesOf(analyzeSnippet(t, "packages/cli/src/controllers/tags.controller.ts", src))
	want := []string{"nest GET /tags", "nest POST /tags/:id/copy"}
	if !slices.Equal(got, want) {
		t.Errorf("routes = %v, want %v", got, want)
	}
}

// TestVerbPathCall: a call handing an HTTP verb and a path to the project's
// own request function (any name, built inside from config objects) is a
// request; a call handing a handler too is a server route, a verb without a
// path (or a path without a verb) is neither.
func TestVerbPathCall(t *testing.T) {
	src := "import { makeRestApiRequest } from '../utils'\n" +
		"export async function getTags(context, params) {\n" +
		"  return await makeRestApiRequest(context, 'GET', '/tags', params)\n}\n" +
		"export async function copy(context, id) {\n" +
		"  return await makeRestApiRequest(context, 'post', `/workflows/${id}/copy`)\n}\n" +
		"export function reg(server) {\n  server.on('GET', '/health', () => 1)\n}\n" +
		"export function other(store) {\n  store.set('GET', 1)\n  store.load('/assets/x.png')\n}\n"
	got := httpOf(analyzeSnippet(t, "packages/frontend/src/api/tags.ts", src))
	want := []string{"GET /tags  @getTags", "POST /workflows/:param/copy  @copy"}
	if !slices.Equal(got, want) {
		t.Errorf("http = %q, want %q", got, want)
	}
}
