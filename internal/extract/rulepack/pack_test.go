package rulepack

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBuiltinPacksLoad(t *testing.T) {
	s := Builtin()
	want := []string{"client-routers@1.0.0", "drizzle@1.1.0", "http-clients@1.2.0", "kysely@1.0.0", "nestjs@1.0.0", "nextjs@1.0.0", "node-server@1.0.0", "nuxt@1.0.0",
		"openapi-request@1.0.0", "prisma-client@1.1.0", "prisma-schema@1.0.0", "test-clients@1.0.0", "typeorm@1.0.0"}
	if got := strings.Join(s.Names(), " "); got != strings.Join(want, " ") {
		t.Fatalf("names = %s", got)
	}
	if s.MethodCalls["del"].Method != "DELETE" || s.MethodCalls["get"].HandlerArg != -1 {
		t.Errorf("methodCalls: %+v", s.MethodCalls["del"])
	}
	if got := s.ServerFramework(map[string]bool{"koa-router": true}); got != "koa" {
		t.Errorf("koa-router → %s", got)
	}
	if got := s.ServerFramework(map[string]bool{"@nestjs/core": true}); got != "unknown" || !s.Server(map[string]bool{"@nestjs/core": true}) {
		t.Errorf("nest deps: framework %s, server %v", got, s.Server(map[string]bool{"@nestjs/core": true}))
	}
	has := func(keys ...string) func(string) bool {
		return func(k string) bool { return strings.Contains(" "+strings.Join(keys, " ")+" ", " "+k+" ") }
	}
	vue := map[string]bool{"vue-router": true}
	if got := s.ClientFramework(vue, has("path", "component")); got != "vue-router" {
		t.Errorf("vue record → %s", got)
	}
	if got := s.ClientFramework(vue, has("path", "element")); got != "react-router" {
		t.Errorf("element marker → %s", got)
	}
	if !IsServerFramework("nest") || !IsServerFramework("fastify") || !IsServerFramework("next") || IsServerFramework("unknown") ||
		IsServerFramework("vue-router") || IsServerFramework("nuxt-page") {
		t.Error("IsServerFramework")
	}
	if got := ScreenFrameworksSQL(); got != "('next-page','nuxt-page','react-router','vue-router')" {
		t.Errorf("screen sql = %s", got)
	}
	// drizzle queries come from the drizzle pack (schema 2 sections).
	if s.TableRefOps["innerJoin"] != (TableStringOp{Op: "select"}) || s.TableRefOps["delete"].Op != "delete" ||
		!s.RelationalProp["query"] || s.RelationalOps["findFirst"] != "select" {
		t.Errorf("drizzle queries: refs %v, relational %v %v", s.TableRefOps, s.RelationalProp, s.RelationalOps)
	}
}

func TestParseReportsEveryProblem(t *testing.T) {
	_, err := Parse("bad.json", []byte(`{
	  "schema": 1, "name": "My Pack", "version": "", "language": "python",
	  "serverRoutes": { "frameworks": [], "methodCalls": { "get": "GOT" }, "pathArg": -2, "handlerArg": -1,
	    "mounts": [ { "property": "use", "form": "attach" }, { "property": "register", "form": "prefix-option" } ] },
	  "tableStrings": { "ops": { "selectFrom": "read" }, "tableArg": 0 }
	}`))
	var pe *Error
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v", err)
	}
	msg := err.Error()
	for _, want := range []string{
		"bad.json (My Pack)",
		`name: "My Pack" must be lower case`,
		"version: required",
		`language: "python" has no grammar (known: javascript, prisma)`,
		"serverRoutes.frameworks: needs at least one entry",
		`serverRoutes.methodCalls["get"]: "GOT" is not an HTTP method`,
		"serverRoutes.pathArg: -2 is not an argument position",
		`serverRoutes.mounts[0].form: "attach" is not a mount form`,
		"serverRoutes.mounts[1].prefixKey: required",
		`tableStrings.ops["selectFrom"]: "read" is not a db op`,
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in\n%s", want, msg)
		}
	}
}

func TestParseRejects(t *testing.T) {
	for name, tc := range map[string]struct{ json, want string }{
		"unknown field": {`{"schema":1,"name":"a","version":"1","language":"javascript","tableStrings":{"ops":{"from":"select"}},"tabelStrings":{}}`, `unknown field "tabelStrings"`},
		"newer schema":  {`{"schema":6,"name":"a","version":"1","language":"javascript","tableStrings":{"ops":{"from":"select"}}}`, "schema: 6 is newer than this build reads (5)"},
		"schema 5 sections in schema 4": {`{"schema":4,"name":"a","version":"1","language":"javascript","httpClients":{"requestEvent":{"methodKeys":["method"],"pathKeys":["path"]}}}`,
			"httpClients.requestEvent: needs schema 5 (the pack says 4)"},
		"schema 4 sections in schema 3": {`{"schema":3,"name":"a","version":"1","language":"javascript","testClients":{"methods":["inject"]}}`,
			"testClients: needs schema 4 (the pack says 3)"},
		"empty test clients": {`{"schema":4,"name":"a","version":"1","language":"javascript","testClients":{"modules":[{"module":""}]}}`,
			"testClients.modules[0].module: required; testClients.modules[0].imports: needs at least one entry"},
		"schema 3 sections in schema 2": {`{"schema":2,"name":"a","version":"1","language":"javascript","httpWrappers":[{"function":"request","urlArg":0}],"httpClients":{"clientHooks":"^useApi$"}}`,
			"httpWrappers: needs schema 3 (the pack says 2); httpClients.clientHooks: needs schema 3 (the pack says 2)"},
		"client hooks regexp": {`{"schema":3,"name":"a","version":"1","language":"javascript","httpClients":{"clientHooks":"(use"}}`,
			`httpClients.clientHooks: error parsing regexp`},
		"schema 2 sections in schema 1": {`{"schema":1,"name":"a","version":"1","language":"javascript","tableRefs":{"ops":{"from":"select"}},"relationalQueries":{"properties":["query"],"ops":{"findMany":"select"}}}`,
			"tableRefs: needs schema 2 (the pack says 1); relationalQueries: needs schema 2 (the pack says 1)"},
		"query ops": {`{"schema":2,"name":"a","version":"1","language":"javascript","tableRefs":{"ops":{"from":"read"},"tableArg":-1},"relationalQueries":{"properties":[],"ops":{}}}`,
			`tableRefs.ops["from"]: "read" is not a db op (delete, insert, merge, select, update); tableRefs.tableArg: -1 is not an argument position (0, 1, …); relationalQueries.properties: needs at least one entry; relationalQueries.ops: needs at least one entry`},
		"no schema":     {`{"name":"a","version":"1","language":"javascript","tableStrings":{"ops":{"from":"select"}}}`, "schema: required"},
		"no rules":      {`{"schema":1,"name":"a","version":"1","language":"javascript"}`, "no rule section"},
		"bad regexp":    {`{"schema":1,"name":"a","version":"1","language":"javascript","httpClients":{"heuristicReceiver":"(api"}}`, "httpClients.heuristicReceiver"},
		"bad role":      {`{"schema":1,"name":"a","version":"1","language":"javascript","httpClients":{"modules":[{"module":"got","imports":["default"],"role":"got"}]}}`, `httpClients.modules[0].role: "got" is not a client role`},
		"file route":    {`{"schema":1,"name":"a","version":"1","language":"javascript","fileRoutes":[{"framework":"x","kind":"page","deps":[],"roots":["/app/"],"extensions":["tsx"],"prefix":"api","method":"GOT"}]}`, `fileRoutes[0].kind: "page" is not a route kind (screen, server); fileRoutes[0].deps: needs at least one entry; fileRoutes[0].extensions[0]: "tsx" must start with '.'; fileRoutes[0].roots[0]: "/app/" must be a relative folder without a leading or trailing '/'; fileRoutes[0].prefix: "api" must start with '/'; fileRoutes[0].method: "GOT" is not an HTTP method`},
		"orm":           {`{"schema":1,"name":"a","version":"1","language":"javascript","entities":{"classDecorators":["Entity"],"tableNaming":"kebab","columns":{"Column":"maybe"},"relations":{"OneToOne":"join-column"}},"repositories":{"ops":{"find":"read"}},"modelClients":{"receivers":[],"ops":{"findMany":"select"}}}`, `entities.tableNaming: "kebab" is not a naming (class, snake_case); entities.columns["Column"]: "maybe" is not a column flag ("", pk, nullable); entities.joinColumn: required by relations["OneToOne"]; repositories.ops["find"]: "read" is not a db op (delete, insert, merge, select, update); modelClients.receivers: needs at least one entry`},
		"schema in js":  {`{"schema":1,"name":"a","version":"1","language":"javascript","schemaTables":{"format":"prisma"}}`, "schemaTables: belongs to a schema language pack (prisma), not javascript"},
		"js in prisma":  {`{"schema":1,"name":"a","version":"1","language":"prisma","schemaTables":{"format":"sql"},"tableStrings":{"ops":{"from":"select"}}}`, `schemaTables.format: "sql" is not a schema format (prisma); language "prisma": only schemaTables`},
		"trailing data": {`{"schema":1,"name":"a","version":"1","language":"javascript","tableStrings":{"ops":{"from":"select"}}} {}`, "extra data"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse("x.json", []byte(tc.json))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func writePack(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadUserPacks(t *testing.T) {
	data := t.TempDir()
	dirs := Dirs(data, "ws1")
	if want := filepath.Join(data, "workspaces", "ws1", "rules"); dirs[1] != want {
		t.Fatalf("dirs = %v", dirs)
	}
	// every workspace: a new server framework; this workspace: replaces the built-in kysely pack.
	writePack(t, dirs[0], "polka.json", `{"schema":1,"name":"polka","version":"0.1.0","language":"javascript",
	  "serverRoutes":{"frameworks":[{"name":"polka","deps":["polka"]}],"methodCalls":{"subscribe":"GET"},"pathArg":0,"handlerArg":-1}}`)
	writePack(t, dirs[1], "kysely.json", `{"schema":1,"name":"kysely","version":"2.0.0","language":"javascript",
	  "tableStrings":{"ops":{"selectFrom":"select"},"tableArg":0}}`)
	s, err := Load(dirs...)
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Join(s.Names(), " ")
	if !strings.Contains(names, "polka@0.1.0") || !strings.Contains(names, "kysely@2.0.0") || strings.Contains(names, "kysely@1.0.0") {
		t.Fatalf("names = %s", names)
	}
	if _, ok := s.TableStringOps["insertInto"]; ok {
		t.Error("replaced kysely pack still has insertInto")
	}
	if s.MethodCalls["subscribe"].Method != "GET" || s.MethodCalls["get"].Method != "GET" {
		t.Error("user method calls should add to the built-in ones")
	}
	if s.ServerFramework(map[string]bool{"polka": true}) != "polka" || !IsServerFramework("polka") {
		t.Error("polka framework")
	}

	// a schema 1 drizzle pack (written before tableRefs) replaces the
	// built-in one and keeps its queries; a schema 2 one says its own.
	writePack(t, dirs[1], "drizzle.json", `{"schema":1,"name":"drizzle","version":"0.9.0","language":"javascript",
	  "tables":{"functions":["pgTable"],"nameArg":0,"columnsArg":1,"columns":"drizzle-builder"}}`)
	s, err = Load(dirs...)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.TableFunctions["sqliteTable"]; ok || s.TableRefOps["from"].Op != "select" || s.RelationalOps["findMany"] != "select" {
		t.Errorf("schema 1 drizzle pack: tables %v, refs %v, relational %v", s.TableFunctions, s.TableRefOps, s.RelationalOps)
	}
	writePack(t, dirs[1], "drizzle.json", `{"schema":2,"name":"drizzle","version":"2.0.0","language":"javascript",
	  "tables":{"functions":["pgTable"],"nameArg":0,"columnsArg":1,"columns":"drizzle-builder"},
	  "tableRefs":{"ops":{"from":"select"},"tableArg":0}}`)
	s, err = Load(dirs...)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.TableRefOps["insert"]; ok || s.TableRefOps["from"].Op != "select" || len(s.RelationalOps) != 0 {
		t.Errorf("schema 2 drizzle pack: refs %v, relational %v", s.TableRefOps, s.RelationalOps)
	}
	if err := os.Remove(filepath.Join(dirs[1], "drizzle.json")); err != nil {
		t.Fatal(err)
	}

	writePack(t, dirs[1], "broken.json", `{"schema":1,"name":"broken","version":"1","language":"javascript"}`)
	if _, err := Load(dirs...); err == nil || !strings.Contains(err.Error(), "broken.json (broken): no rule section") {
		t.Fatalf("broken pack err = %v", err)
	}
	if s, err := Load(filepath.Join(data, "missing")); err != nil || len(s.Packs) != len(BuiltinPacks()) {
		t.Fatalf("missing dir: %v", err)
	}
}

// TestTestClientsSection checks the schema 4 testClients section merges
// into the Set (built-in: Fastify app.inject and supertest).
func TestTestClientsSection(t *testing.T) {
	s := Builtin()
	if !s.TestClientMethods["inject"] || !slices.ContainsFunc(s.TestClientModules, func(m TestClientModule) bool {
		return m.Module == "supertest" && slices.Contains(m.Imports, "default")
	}) {
		t.Errorf("builtin test clients: %v %+v", s.TestClientMethods, s.TestClientModules)
	}
}

// TestHTTPWrappersSection checks the schema 3 httpWrappers section: field
// checks, module matching ("*/request" = any specifier ending in /request)
// and the merged Set.
func TestHTTPWrappersSection(t *testing.T) {
	_, err := Parse("x.json", []byte(`{"schema":3,"name":"a","version":"1","language":"javascript",
		"httpWrappers":[{"function":"","urlArg":-1,"configArg":-2,"method":"ALL","prefix":"api","modules":["*"]}]}`))
	if err == nil {
		t.Fatal("bad wrapper accepted")
	}
	for _, want := range []string{"httpWrappers[0].function: required", "httpWrappers[0].urlArg: -1 is not an argument position",
		"httpWrappers[0].configArg: -2 is not an argument position", `httpWrappers[0].method: "ALL" is not an HTTP method`,
		`httpWrappers[0].prefix: "api" must start with /`, "httpWrappers[0].modules: empty module"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	w := HTTPWrapper{Function: "request", Modules: []string{"umi", "*/request"}}
	for spec, want := range map[string]bool{"umi": true, "@/utils/request": true, "../utils/request": true, "umi-request": false, "@/utils/requests": false} {
		if got := w.Matches(spec, "request"); got != want {
			t.Errorf("Matches(%q) = %v, want %v", spec, got, want)
		}
	}
	if w.Matches("umi", "default") || !(HTTPWrapper{Function: "useUpdateQuery"}).Matches("anything", "useUpdateQuery") {
		t.Error("Matches: function name / any module")
	}
	s := Builtin()
	if s.ClientHooks == nil || !s.ClientHooks.MatchString("useApi") || s.ClientHooks.MatchString("useStore") || s.Verbs["del"] != "DELETE" {
		t.Errorf("clientHooks / del verb: %v %q", s.ClientHooks, s.Verbs["del"])
	}
	if !slices.ContainsFunc(s.HTTPWrappers, func(w HTTPWrapper) bool { return w.Matches("swr", "default") }) ||
		!slices.ContainsFunc(s.HTTPWrappers, func(w HTTPWrapper) bool { return w.Matches("@/utils/request", "request") }) {
		t.Errorf("builtin wrappers: %+v", s.HTTPWrappers)
	}
}
