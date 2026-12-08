package extract_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/evidence"
	. "github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newRepo(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "add", "-A")
}

var sharedFiles = map[string]string{
	"package.json":  `{"name": "@acme/shared"}`,
	"src/format.ts": "export function format(x: unknown): string {\n  if (x) {\n    return String(x)\n  }\n  return ''\n}\n",
}

var appFiles = map[string]string{
	"package.json": `{"name": "acme", "private": true}`,
	"tsconfig.base.json": `{
  // comments and trailing commas are allowed
  "compilerOptions": { "baseUrl": ".", "paths": { "@/*": ["packages/web/src/*"], "@shared/*": ["libs/shared/src/*"], }, },
}`,
	"packages/web/package.json":  `{"name": "@acme/web", "dependencies": {"vue": "^3", "vue-router": "^4", "axios": "^1"}}`,
	"packages/web/tsconfig.json": `{"extends": "../../tsconfig.base.json"}`,
	"packages/web/src/api/client.ts": "import axios from 'axios'\n" +
		"export const api = axios.create({ baseURL: import.meta.env.VITE_API + '/v1' })\n",
	"packages/web/src/api/index.ts": "export * from './client'\n",
	"packages/web/src/api/users.ts": "import { api } from '@/api'\n" +
		"export async function getUser(id: string) {\n  const { data } = await api.get<User>(`/users/${id}`)\n  return data\n}\n" +
		"export const searchOrders = () => api.post('/orders/search', {})\n",
	"packages/web/src/pages/UserPage.vue": "<template><div>{{ u }}</div></template>\n" +
		"<script setup lang=\"ts\">\nimport { getUser } from '@/api/users'\nimport { format } from '@shared/format'\n" +
		"const u = format(await getUser('1'))\n</script>\n",
	"packages/web/src/pages/UserList.vue": "<template>\n  <div>\n    <UserCard :u=\"1\" />\n    <user-card />\n" +
		"    <!-- <Ghost /> -->\n    <BaseIcon />\n    <router-view />\n    <component :is=\"dyn\" />\n" +
		"    <template #footer><UserCard /></template>\n  </div>\n</template>\n" +
		"<script setup lang=\"ts\">\nimport UserCard from '../components/UserCard.vue'\nconst dyn = 'x'\n</script>\n",
	"packages/web/src/pages/LegacyPage.vue": "<template><legacy-item /></template>\n" +
		"<script>\nimport Item from '../components/Item.vue'\nexport default { components: { LegacyItem: Item } }\n</script>\n",
	"packages/web/src/components/UserCard.vue": "<template><span /></template>\n",
	"packages/web/src/components/Item.vue":     "<template><i /></template>\n",
	"packages/web/src/components/BaseIcon.vue": "<template><b /></template>\n",
	"packages/web/src/main.ts": "import { createApp } from 'vue'\nimport BaseIcon from './components/BaseIcon.vue'\n" +
		"const app = createApp({})\napp.component('BaseIcon', BaseIcon)\n",
	"packages/web/src/router.ts": "import { createRouter } from 'vue-router'\nimport UserPage from './pages/UserPage.vue'\n" +
		"export default createRouter({ routes: [{ path: '/users', component: UserPage, children: [\n" +
		"  { path: ':id', component: () => import('./pages/UserPage.vue') }] }] })\n",
	"packages/web/src/misc.ts": "export function misc(obj: any, key: string, name: string) {\n" +
		"  import(name)\n  obj[key]()\n  eventBus.$emit('saved')\n}\n",
	"packages/web/src/broken.ts": "export const ok = 1\nconst = ;\n",
	"packages/api/package.json":  `{"name": "@acme/api", "dependencies": {"express": "^4", "drizzle-orm": "^0.4", "@nestjs/common": "^10"}}`,
	"packages/api/src/app.ts": "import express from 'express'\nimport users from './routes/users'\n" +
		"const app = express()\napp.use('/v1/users', users)\nexport default app\n",
	"packages/api/src/routes/users.ts": "import { Router } from 'express'\nimport { findUser } from '../db/queries'\n" +
		"const router = Router()\nrouter.get('/:id', async (req, res) => {\n  res.json(await findUser(req.params.id))\n})\nexport default router\n",
	"packages/api/src/db/schema.ts": "import { pgTable, serial, text, integer, primaryKey } from 'drizzle-orm/pg-core'\n" +
		"export const users = pgTable('users', {\n  id: serial('id').primaryKey(),\n  name: text('name').notNull(),\n})\n" +
		"export const posts = pgTable('posts', {\n  id: serial('id'),\n  authorId: integer('author_id').notNull().references(() => users.id),\n" +
		"}, (t) => [primaryKey({ columns: [t.id] })])\n",
	"packages/api/src/db/queries.ts": "import { users, posts } from './schema'\nimport { db } from './index'\n" +
		"export function findUser(id: string) {\n  return db.select().from(users).where(id ? eq(users.id, id) : undefined)\n}\n" +
		"export function countUsers() {\n  return db.selectFrom('public.users as u').select('id')\n}\n" +
		"export function addPost(a: number) {\n  return db.insert(posts).values({ authorId: a })\n}\n" +
		"export function postsOf() {\n  return db.query.posts.findMany()\n}\n",
	"packages/api/src/db/index.ts": "export const db = connect()\n",
	"packages/api/src/routes/profile.ts": "import { Router } from 'express'\nimport { UserService } from '../services/user-service'\n" +
		"const router = Router()\nconst service = new UserService()\n" +
		"router.get('/me', async (req, res) => {\n  res.json(await service.me())\n})\nexport default router\n",
	"packages/api/src/services/user-service.ts": "export class UserService {\n  constructor(private readonly repo: UserRepo) {}\n" +
		"  me() { return this.repo.load() }\n}\nexport class UserRepo {\n  load() { return 1 }\n}\n",
	"packages/api/src/orders.controller.ts": "import { Controller, Get, Post } from '@nestjs/common'\n" +
		"@Controller('v1/orders')\nexport class OrdersController {\n  @Post('search')\n  search() { return [] }\n\n  @Get(':id')\n  one() { return null }\n}\n",
	".gitmodules": "[submodule \"libs/shared\"]\n\tpath = libs/shared\n\turl = git@example.com:acme/shared.git\n",
}

// fixture registers a shared library repo and a monorepo whose libs/shared
// submodule points at it, and snapshots both.
func fixture(t *testing.T) (*sql.DB, string, string) {
	t.Helper()
	root := t.TempDir()
	shared, app := filepath.Join(root, "shared"), filepath.Join(root, "app")
	newRepo(t, shared, sharedFiles)
	gitRun(t, shared, "commit", "-q", "-m", "init")
	newRepo(t, app, appFiles)
	gitRun(t, app, "update-index", "--add", "--cacheinfo", "160000,"+gitRun(t, shared, "rev-parse", "HEAD")+",libs/shared")
	gitRun(t, app, "commit", "-q", "-m", "init")

	st, err := store.Open(filepath.Join(root, "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	var snaps []string
	for _, dir := range []string{shared, app} {
		src, _, err := git.Register(ctx, db, "ws", dir)
		if err != nil {
			t.Fatal(err)
		}
		res, err := snapshot.Take(ctx, db, src.ID)
		if err != nil {
			t.Fatal(err)
		}
		snaps = append(snaps, res.SnapshotID)
	}
	return db, snaps[0], snaps[1]
}

func query(t *testing.T, db *sql.DB, q string, args ...any) []string {
	t.Helper()
	rows, err := db.Query(q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var out []string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		parts := make([]string, len(vals))
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			parts[i] = fmt.Sprint(v)
		}
		out = append(out, strings.Join(parts, " | "))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func contains(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	set := map[string]bool{}
	for _, g := range got {
		set[g] = true
	}
	for _, w := range want {
		if !set[w] {
			t.Errorf("%s: missing %q\ngot:\n  %s", what, w, strings.Join(got, "\n  "))
		}
	}
}

func TestExtractMonorepo(t *testing.T) {
	db, sharedSnap, appSnap := fixture(t)
	ctx := context.Background()
	if _, err := Run(ctx, db, sharedSnap); err != nil {
		t.Fatal(err)
	}
	res, err := Run(ctx, db, appSnap)
	if err != nil {
		t.Fatal(err)
	}
	if res.Imports.Unresolved != 0 || res.Imports.Submodule != 1 {
		t.Errorf("imports: %+v", res.Imports)
	}

	contains(t, "symbols", query(t, db, `SELECT symbol_path, kind, start_line, end_line, exported, COALESCE(complexity,'-') FROM symbols`),
		"src/format.ts#format | function | 1 | 6 | 1 | 2",
		"packages/web/src/api/client.ts#api | const | 2 | 2 | 1 | -",
		"packages/web/src/api/users.ts#getUser | function | 2 | 5 | 1 | 1",
		"packages/web/src/api/users.ts#searchOrders | function | 6 | 6 | 1 | 1",
		"packages/web/src/pages/UserPage.vue#UserPage | component | 1 | 6 | 1 | -",
		"packages/api/src/orders.controller.ts#OrdersController | class | 2 | 9 | 1 | -",
		"packages/api/src/orders.controller.ts#OrdersController.search | method | 5 | 5 | 1 | 1",
		"packages/api/src/db/schema.ts#users | const | 2 | 5 | 1 | -",
		"packages/api/src/db/queries.ts#findUser | function | 3 | 5 | 1 | 2",
	)
	var hash string
	if err := db.QueryRow(`SELECT span_hash FROM symbols WHERE symbol_path = 'src/format.ts#format'`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if want := evidence.SpanHash(sharedFiles["src/format.ts"], 1, 6); hash != want {
		t.Errorf("span_hash %s, want %s", hash, want)
	}

	edges := `SELECT e.kind, e.certainty, ff.path, COALESCE(fs.symbol_path,'-'), tf.path, COALESCE(ts.symbol_path,'-')
		FROM edges e JOIN files ff ON ff.id = e.from_file LEFT JOIN files tf ON tf.id = e.to_file
		LEFT JOIN symbols fs ON fs.id = e.from_symbol LEFT JOIN symbols ts ON ts.id = e.to_symbol`
	contains(t, "edges", query(t, db, edges),
		// tsconfig paths inherited through extends; index.ts; .vue; re-export barrel
		"import | static | packages/web/src/pages/UserPage.vue | - | packages/web/src/api/users.ts | -",
		"import | static | packages/web/src/api/users.ts | - | packages/web/src/api/index.ts | -",
		"import | static | packages/web/src/api/index.ts | - | packages/web/src/api/client.ts | -",
		"import | static | packages/web/src/router.ts | - | packages/web/src/pages/UserPage.vue | -",
		"import | static | packages/api/src/db/queries.ts | - | packages/api/src/db/index.ts | -",
		// submodule path → file of the linked source
		"submodule | static | packages/web/src/pages/UserPage.vue | - | src/format.ts | -",
		// calls: imported function, through a barrel, and across the submodule
		"call_resolved | static | packages/web/src/pages/UserPage.vue | - | packages/web/src/api/users.ts | packages/web/src/api/users.ts#getUser",
		"call_resolved | static | packages/web/src/pages/UserPage.vue | - | src/format.ts | src/format.ts#format",
		"call_resolved | static | packages/web/src/api/users.ts | packages/web/src/api/users.ts#getUser | packages/web/src/api/index.ts | packages/web/src/api/client.ts#api",
		"call_resolved | static | packages/api/src/routes/users.ts | - | packages/api/src/db/queries.ts | packages/api/src/db/queries.ts#findUser",
		// method calls on typed receivers: a `new` local, a constructor parameter property
		"call_resolved | static | packages/api/src/routes/profile.ts | - | packages/api/src/services/user-service.ts | packages/api/src/services/user-service.ts#UserService.me",
		"call_resolved | static | packages/api/src/services/user-service.ts | packages/api/src/services/user-service.ts#UserService.me | packages/api/src/services/user-service.ts | packages/api/src/services/user-service.ts#UserRepo.load",
		// db: identifier use (static) and kysely table string (string_match)
		"db | static | packages/api/src/db/queries.ts | packages/api/src/db/queries.ts#findUser | packages/api/src/db/schema.ts | packages/api/src/db/schema.ts#users",
		"db | string_match | packages/api/src/db/queries.ts | packages/api/src/db/queries.ts#countUsers | packages/api/src/db/schema.ts | packages/api/src/db/schema.ts#users",
		// Vue <template> tags: <script setup> import, components: {} registration (static), global app.component (name_only)
		"import | static | packages/web/src/pages/UserList.vue | packages/web/src/pages/UserList.vue#UserList | packages/web/src/components/UserCard.vue | packages/web/src/components/UserCard.vue#UserCard",
		"import | static | packages/web/src/pages/LegacyPage.vue | packages/web/src/pages/LegacyPage.vue#LegacyPage | packages/web/src/components/Item.vue | packages/web/src/components/Item.vue#Item",
		"import | name_only | packages/web/src/pages/UserList.vue | packages/web/src/pages/UserList.vue#UserList | packages/web/src/components/BaseIcon.vue | packages/web/src/components/BaseIcon.vue#BaseIcon",
		// FE call ↔ BE route
		"http | string_match | packages/web/src/api/users.ts | packages/web/src/api/users.ts#getUser | packages/api/src/routes/users.ts | -",
		"http | string_match | packages/web/src/api/users.ts | packages/web/src/api/users.ts#searchOrders | packages/api/src/orders.controller.ts | packages/api/src/orders.controller.ts#OrdersController.search",
	)
	contains(t, "routes", query(t, db, `SELECT r.framework, r.method, r.path_pattern, f.path, COALESCE(s.symbol_path,'-')
		FROM routes r JOIN files f ON f.id = r.file_id LEFT JOIN symbols s ON s.id = r.handler_symbol`),
		"express | GET | /v1/users/:id | packages/api/src/routes/users.ts | -",
		"nest | POST | /v1/orders/search | packages/api/src/orders.controller.ts | packages/api/src/orders.controller.ts#OrdersController.search",
		"nest | GET | /v1/orders/:id | packages/api/src/orders.controller.ts | packages/api/src/orders.controller.ts#OrdersController.one",
		"vue-router | GET | /users | packages/web/src/router.ts | packages/web/src/pages/UserPage.vue#UserPage",
		"vue-router | GET | /users/:id | packages/web/src/router.ts | packages/web/src/pages/UserPage.vue#UserPage",
	)
	contains(t, "http_calls", query(t, db, `SELECT h.method, h.url_pattern, f.path, h.line FROM http_calls h JOIN files f ON f.id = h.file_id`),
		"GET | /v1/users/:param | packages/web/src/api/users.ts | 3",
		"POST | /v1/orders/search | packages/web/src/api/users.ts | 6",
	)
	contains(t, "db_tables", query(t, db, `SELECT t.name, t.columns_json, f.path FROM db_tables t JOIN files f ON f.id = t.file_id`),
		`users | [{"name":"id","type":"serial","dbName":"id","pk":true},{"name":"name","type":"text","dbName":"name","notNull":true}] | packages/api/src/db/schema.ts`,
		`posts | [{"name":"id","type":"serial","dbName":"id","pk":true},`+
			`{"name":"authorId","type":"integer","dbName":"author_id","notNull":true,"ref":{"table":"users","column":"id"}}] | packages/api/src/db/schema.ts`)
	contains(t, "db ops", query(t, db, `SELECT fs.symbol_path, e.certainty, json_extract(e.detail_json, '$.via'), COALESCE(json_extract(e.detail_json, '$.op'), '-')
		FROM edges e JOIN symbols fs ON fs.id = e.from_symbol WHERE e.kind = 'db'`),
		"packages/api/src/db/queries.ts#findUser | static | ident | select",
		"packages/api/src/db/queries.ts#countUsers | string_match | string | select",
		"packages/api/src/db/queries.ts#addPost | static | ident | insert",
		"packages/api/src/db/queries.ts#postsOf | string_match | query | select",
	)
	// a table declaration naming another table is a foreign key, not a use
	if n := query(t, db, `SELECT COUNT(*) FROM edges e JOIN symbols s ON s.id = e.from_symbol WHERE e.kind = 'db' AND s.symbol_path LIKE '%schema.ts#%'`); n[0] != "0" {
		t.Errorf("db edges from table declarations: %v", n)
	}
	contains(t, "unseen", query(t, db, `SELECT u.kind, f.path, u.line FROM unseen u JOIN files f ON f.id = u.file_id`),
		"dynamic_import | packages/web/src/misc.ts | 2",
		"computed_call | packages/web/src/misc.ts | 3",
		"event_string | packages/web/src/misc.ts | 4",
		"parse_error | packages/web/src/broken.ts | 2",
		"dynamic_component | packages/web/src/pages/UserList.vue | 8",
	)
	if n := query(t, db, `SELECT COUNT(*) FROM unseen WHERE kind = 'http_unmatched'`); n[0] != "0" {
		t.Errorf("unmatched http calls: %v", n)
	}
}

// dump is every extraction row of the workspace, without row ids.
func dump(t *testing.T, db *sql.DB) []string {
	var out []string
	for _, q := range []string{
		`SELECT 's', f.path, s.kind, s.symbol_path, s.start_line, s.end_line, s.exported, s.span_hash, COALESCE(s.complexity,'') FROM symbols s JOIN files f ON f.id = s.file_id`,
		`SELECT 'e', e.kind, e.certainty, e.from_file, COALESCE(fs.symbol_path,''), COALESCE(e.to_file,''), COALESCE(ts.symbol_path,''), COALESCE(e.site_line,''),
			json_remove(json_remove(e.detail_json, '$.httpCall'), '$.route') FROM edges e LEFT JOIN symbols fs ON fs.id = e.from_symbol LEFT JOIN symbols ts ON ts.id = e.to_symbol`,
		`SELECT 'r', r.file_id, r.method, r.path_pattern, COALESCE(s.symbol_path,''), r.framework FROM routes r LEFT JOIN symbols s ON s.id = r.handler_symbol`,
		`SELECT 'h', h.file_id, h.method, h.url_pattern, COALESCE(s.symbol_path,''), h.line FROM http_calls h LEFT JOIN symbols s ON s.id = h.symbol`,
		`SELECT 't', file_id, name, columns_json, line FROM db_tables`,
		`SELECT 'u', snapshot_id, file_id, line, kind, note FROM unseen`,
	} {
		out = append(out, query(t, db, q)...)
	}
	return out
}

func TestExtractIdempotent(t *testing.T) {
	db, sharedSnap, appSnap := fixture(t)
	ctx := context.Background()
	for _, s := range []string{sharedSnap, appSnap} {
		if _, err := Run(ctx, db, s); err != nil {
			t.Fatal(err)
		}
	}
	first := dump(t, db)
	if len(first) < 40 {
		t.Fatalf("too few rows: %d", len(first))
	}
	// Re-running either snapshot, in either order, gives the same rows.
	for _, s := range []string{appSnap, sharedSnap, appSnap} {
		if _, err := Run(ctx, db, s); err != nil {
			t.Fatal(err)
		}
	}
	if second := dump(t, db); !reflect.DeepEqual(first, second) {
		t.Errorf("results differ after re-run:\nfirst %d rows, second %d rows", len(first), len(second))
		for i := range min(len(first), len(second)) {
			if first[i] != second[i] {
				t.Errorf("first difference:\n  %s\n  %s", first[i], second[i])
				break
			}
		}
	}
}

// TestSpanHashMatchesEvidence: every stored span_hash equals what the
// re-anchoring engine computes with evidence.SpanHash on the stored (masked)
// file content and the symbol's line range — Vue SFCs included.
func TestSpanHashMatchesEvidence(t *testing.T) {
	db, sharedSnap, appSnap := fixture(t)
	ctx := context.Background()
	for _, s := range []string{sharedSnap, appSnap} {
		if _, err := Run(ctx, db, s); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.Query(`SELECT s.symbol_path, s.start_line, s.end_line, s.span_hash, b.content
		FROM symbols s JOIN files f ON f.id = s.file_id JOIN file_blobs b ON b.content_hash = f.content_hash`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var p, hash, content string
		var start, end int
		if err := rows.Scan(&p, &start, &end, &hash, &content); err != nil {
			t.Fatal(err)
		}
		n++
		if want := evidence.SpanHash(content, start, end); hash != want {
			t.Errorf("%s: span_hash %s, evidence.SpanHash %s", p, hash, want)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var total int
	if err := db.QueryRow(`SELECT COUNT(*) FROM symbols`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if n != total || n < 12 {
		t.Errorf("checked %d of %d symbols", n, total)
	}
}

func TestTemplateEdgesCounted(t *testing.T) {
	db, sharedSnap, appSnap := fixture(t)
	ctx := context.Background()
	if _, err := Run(ctx, db, sharedSnap); err != nil {
		t.Fatal(err)
	}
	res, err := Run(ctx, db, appSnap)
	if err != nil {
		t.Fatal(err)
	}
	// One count per tag name per SFC. UserList: <UserCard> and <user-card> (static; the slot's second
	// <UserCard> is not counted again), <BaseIcon> (global), <router-view> (unbound); LegacyPage: <legacy-item> (static).
	if res.Templates.Global != 1 || res.Templates.Unbound != 1 || res.Templates.Static != 3 {
		t.Errorf("templates: %+v", res.Templates)
	}
	got := query(t, db, `SELECT json_extract(detail_json, '$.tag') FROM edges WHERE json_extract(detail_json, '$.form') = 'template'`)
	if strings.Contains(strings.Join(got, ","), "Ghost") {
		t.Errorf("commented-out tag linked: %v", got)
	}
}
