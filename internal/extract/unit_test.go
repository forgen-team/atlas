package extract

import (
	"strings"
	"testing"
)

func TestURLSegments(t *testing.T) {
	cases := map[string]string{
		"https://api.example.com/v1/users/:param?x=1": "v1/users/:",
		"/a//b/{id}/c":       "a/b/:/c",
		"/files/:param.json": "files/:",
		"":                   "",
	}
	for in, want := range cases {
		if got := strings.Join(urlSegments(in), "/"); got != want {
			t.Errorf("%q: %q want %q", in, got, want)
		}
	}
}

func TestStripJSONC(t *testing.T) {
	in := `{ "a": "x//y", /* c */ "b": [1, 2,], // d
	"c": "/*not*/", }`
	got := string(stripJSONC([]byte(in)))
	for _, want := range []string{`"x//y"`, `"/*not*/"`, `[1, 2]`} {
		if !strings.Contains(got, want) {
			t.Errorf("stripJSONC lost %s: %s", want, got)
		}
	}
}

func TestPackageExports(t *testing.T) {
	exp := map[string]any{".": map[string]any{"types": "./dist/i.d.ts", "import": "./src/index.ts"}, "./utils/*": "./src/utils/*.ts"}
	if got := exportTargets(exp, ".", "pkg"); len(got) == 0 || got[0] != "pkg/src/index.ts" {
		t.Errorf(". → %v", got)
	}
	if got := exportTargets(exp, "./utils/date", "pkg"); len(got) != 1 || got[0] != "pkg/src/utils/date.ts" {
		t.Errorf("./utils/date → %v", got)
	}
}

func TestMatchRoutesPrefersParams(t *testing.T) {
	routes := []wsRoute{
		{id: 1, method: "PATCH", segs: urlSegments("/settings/products/variants")},
		{id: 2, method: "PATCH", segs: urlSegments("/settings/products/:id")},
		{id: 3, method: "GET", segs: urlSegments("/settings/products/:id")},
	}
	by := map[int][]int{3: {0, 1, 2}}
	all := func(wsRoute) bool { return true }
	if got := matchRoutes(urlSegments("/settings/products/:param"), "PATCH", routes, by, all); len(got) != 1 || got[0] != 1 {
		t.Errorf("param call: %v", got)
	}
	if got := matchRoutes(urlSegments("/settings/products/variants"), "PATCH", routes, by, all); len(got) != 1 || got[0] != 0 {
		t.Errorf("literal call: %v", got)
	}
}

func TestPreferClientSource(t *testing.T) {
	routes := []wsRoute{
		{source: "shop", segs: urlSegments("/customers/:id")},
		{source: "ins", segs: urlSegments("/customers/:id")},
		{source: "shop", segs: urlSegments("/desk/list")},
	}
	calls := []wsCall{{client: "1:api"}, {client: "1:api"}, {client: ""}}
	matches := [][]int{{2}, {0, 1}, {0, 1}}
	preferClientSource(calls, routes, matches)
	if len(matches[1]) != 1 || matches[1][0] != 0 {
		t.Errorf("instance call keeps its backend: %v", matches[1])
	}
	if len(matches[2]) != 2 {
		t.Errorf("call without an instance stays ambiguous: %v", matches[2])
	}
}
