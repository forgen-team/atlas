package flow

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/terms"
)

// keyIndex is an index of server routes "<source>|<METHOD> <path>" (one file per source).
func keyIndex(routes ...string) *index {
	ix := &index{routes: map[int64]*route{}, files: map[int64]*file{}, srcByID: map[string]*source{}, httpByRt: map[int64][]httpEdge{}}
	fileOf := map[string]int64{}
	for i, s := range routes {
		src, label, _ := strings.Cut(s, "|")
		method, path, _ := strings.Cut(label, " ")
		if _, ok := fileOf[src]; !ok {
			fid := int64(100 + len(fileOf))
			fileOf[src] = fid
			ix.files[fid] = &file{id: fid, path: "src/" + src + ".ts", sourceID: "id-" + src}
			ix.srcByID["id-"+src] = &source{id: "id-" + src, name: src}
		}
		id := int64(i + 1)
		ix.routes[id] = &route{id: id, fileID: fileOf[src], method: method, path: path, server: true}
	}
	return ix
}

func keysByPath(ix *index) map[string]string {
	keys, _ := ix.featureKeys()
	out := map[string]string{}
	for id, k := range keys {
		r := ix.routes[id]
		out[ix.sourceName(ix.files[r.fileID].sourceID)+"|"+r.method+" "+r.path] = k
	}
	return out
}

// An action under a grouping part (/files/copy) stays in its feature; it is
// not a feature of one API. Resources under a grouping part still are.
func TestFeatureKeysActionsStayWithGroup(t *testing.T) {
	ix := keyIndex(
		"be|POST /files/copy", "be|POST /files/cut", "be|POST /files/delete", "be|GET /files/download", "be|GET /files/info",
		"be|GET /files/list", "be|POST /files/mkdir", "be|POST /files/rename", "be|GET /files/token",
		"be|GET /auth/captcha/img", "be|POST /auth/email/send", "be|POST /auth/login", "be|POST /auth/register",
		"be|GET /shop/orders", "be|GET /shop/payments", "be|GET /shop/shipments", "be|GET /shop/refunds", "be|POST /shop/orders/cancel",
	)
	got := keysByPath(ix)
	for k, want := range map[string]string{
		"be|POST /files/copy": "file", "be|POST /files/mkdir": "file", "be|GET /files/download": "file", "be|GET /files/token": "file",
		"be|POST /auth/login": "auth", "be|POST /auth/register": "auth", "be|GET /auth/captcha/img": "auth",
		"be|GET /shop/orders": "order", "be|GET /shop/payments": "payment", "be|POST /shop/orders/cancel": "order",
	} {
		if got[k] != want {
			t.Errorf("%s: feature %q, want %q", k, got[k], want)
		}
	}
}

// The same resource word in two repositories that do not call each other is
// two features; a repository calling the other's API of it is one.
func TestFeatureKeysSplitRepositories(t *testing.T) {
	ix := keyIndex("be|GET /orders", "be|POST /orders", "be|GET /orders/:id", "web|GET /api/order", "gw|GET /api/orders")
	got := keysByPath(ix)
	if got["be|GET /orders"] != "order" || got["web|GET /api/order"] != "order~web" || got["gw|GET /api/orders"] != "order~gw" {
		t.Fatalf("unrelated repositories: %v", got)
	}
	_, repo := ix.featureKeys()
	if repo["order~web"] != "web" || repo["order"] != "" {
		t.Errorf("repo names: %v", repo)
	}
	if got := idSafe("team/web app"); got != "team-web-app" {
		t.Errorf("idSafe = %q", got)
	}
	// the gateway's file calls the back end's GET /orders
	ix.httpByRt[1] = []httpEdge{{fromFile: 102, route: 1}}
	got = keysByPath(ix)
	if got["gw|GET /api/orders"] != "order" || got["be|GET /orders"] != "order" || got["web|GET /api/order"] != "order~web" {
		t.Fatalf("gateway in front of the back end: %v", got)
	}
}

func TestHumanize(t *testing.T) {
	for in, want := range map[string]string{"dict-item": "Dict item", "user": "User", "auth": "Authentication", "param_config": "Param config", "signup": "Sign up"} {
		if got, ok := humanize(in); !ok || got != want {
			t.Errorf("humanize(%q) = %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"v2x", "a", "주문", "", "o2o"} {
		if got, ok := humanize(in); ok {
			t.Errorf("humanize(%q) = %q, want no name", in, got)
		}
	}
}

// Without AI a feature named by no table or screen gets its path word in plain
// words (NameBy path, not a code word); a feature named in people's words keeps it.
func TestNameByPath(t *testing.T) {
	list := []Feature{
		{ID: "order", Name: "주문", Named: true, NameBy: "table", Routes: []FeatureRoute{{Label: "POST /orders"}}},
		{ID: "dict-item", Name: "dict-item", Routes: []FeatureRoute{{Label: "GET /dict-item"}}},
		{ID: "auth", Name: "auth", Routes: []FeatureRoute{{Label: "POST /auth/login"}, {Label: "POST /auth/register"}}},
		{ID: "user~web", Name: "user~web", repo: "web", Routes: []FeatureRoute{{Label: "GET /api/user"}}},
		{ID: "x1", Name: "x1", Routes: []FeatureRoute{{Label: "GET /x1"}}},
	}
	nameByPath(list)
	if list[0].Name != "주문" || list[0].NameBy != "table" || !list[0].Named {
		t.Errorf("table name changed: %+v", list[0])
	}
	if list[1].Name != "Dict item" || list[1].NameBy != "path" || list[1].Named {
		t.Errorf("path name: %+v", list[1])
	}
	if list[2].Name != "Authentication" || !slices.Contains(list[2].Aliases, "Register") || !slices.Contains(list[2].Aliases, "Sign up") {
		t.Errorf("auth: name %q aliases %v", list[2].Name, list[2].Aliases)
	}
	if list[3].Name != "User (web)" {
		t.Errorf("other repository's feature: %q", list[3].Name)
	}
	if list[4].Name != "x1" || list[4].NameBy != "" {
		t.Errorf("code word: %+v", list[4])
	}
}

// Aliases keep the path words people look a feature up by, not the verbs
// and abbreviations every feature has (oss-r7 N18: Img, Send, Update).
func TestFeatureAliasesSkipNoise(t *testing.T) {
	ft := Feature{ID: "order", Routes: []FeatureRoute{{Label: "GET /orders/img"}, {Label: "POST /orders/send"}, {Label: "PUT /orders/update"},
		{Label: "GET /orders/desc"}, {Label: "GET /orders/download"}, {Label: "POST /orders/shipments"}}}
	got := featureAliases(&ft, "order")
	if !slices.Equal(got, []string{"Download", "Shipments"}) {
		t.Errorf("aliases = %v, want [Download Shipments]", got)
	}
}

// A feature's search words: its own files' words the dictionary knows (not
// a shared component's or a kind of file) and the dictionary's words for them.
func TestSearchTerms(t *testing.T) {
	list := []Feature{
		{ID: "gateway", Name: "Gateway", Aliases: []string{"Checkout"}, Files: []string{"be:lib/payments/gateway.ts", "be:app/gateway/checkout/route.ts", "be:app/gateway/hook/route.ts"}},
		{ID: "storage", Name: "Storage", Files: []string{"web:views/file-upload-drawer.vue", "web:views/file-preview-drawer.vue", "web:views/storage.vue"}},
		{ID: "order", Name: "Order", Aliases: []string{"Register"}, Files: []string{"web:views/file-preview-drawer.vue", "be:orders/order.service.ts", "be:orders/order.controller.ts"}},
		{ID: "shipment", Name: "Shipment", Files: []string{"be:shipments/route.ts"}},
	}
	SearchTerms(list, terms.New(map[string][]string{"출고": {"shipment"}}, nil))
	has := func(i int, words ...string) {
		t.Helper()
		for _, w := range words {
			if !slices.Contains(list[i].Terms, w) {
				t.Errorf("%s: terms %v miss %q", list[i].ID, list[i].Terms, w)
			}
		}
	}
	hasNot := func(i int, words ...string) {
		t.Helper()
		for _, w := range words {
			if slices.Contains(list[i].Terms, w) {
				t.Errorf("%s: terms %v have %q", list[i].ID, list[i].Terms, w)
			}
		}
	}
	has(0, "payments", "payment", "billing", "결제")
	hasNot(0, "route", "path", "라우트")
	has(1, "file", "파일")
	hasNot(1, "drawer")
	has(2, "주문", "회원가입")
	hasNot(2, "file", "파일", "create", "sort")
	has(3, "출고")
}

// A route whose path has no resource word (DELETE /:rid of the record
// router) belongs to the resource its callers mount it under (/record);
// routes with a word of their own keep it.
func TestFeatureKeysMountedResource(t *testing.T) {
	ix := keyIndex("be|DELETE /:rid", "be|GET /records", "be|POST /:rid/save", "be|GET /:id")
	ix.httpByRt[1] = []httpEdge{{route: 1, method: "DELETE", url: "/record/:param"}}
	ix.httpByRt[3] = []httpEdge{{route: 3, method: "POST", url: "/record/:param/save"}}
	got := keysByPath(ix)
	if got["be|DELETE /:rid"] != "record" {
		t.Errorf("DELETE /:rid: feature %q, want record", got["be|DELETE /:rid"])
	}
	if got["be|POST /:rid/save"] != "save" {
		t.Errorf("POST /:rid/save: feature %q, want save (its own word)", got["be|POST /:rid/save"])
	}
	if got["be|GET /:id"] != "" {
		t.Errorf("GET /:id with no caller: feature %q", got["be|GET /:id"])
	}
}
