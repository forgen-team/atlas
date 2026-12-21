# Rule packs — writing extraction rules

[한국어](RULE-PACKS.ko.md)

The code extractor (`internal/extract`) reads routes, outgoing HTTP calls,
table definitions and table uses through **rule packs**: JSON files that say
which call shapes, argument positions and object keys mean what. The
built-in packs live in `internal/extract/rulepack/packs/` (embedded in the
binary). You can add your own without rebuilding.

## Where packs are read from

| Folder | Applies to |
|---|---|
| built-in (`internal/extract/rulepack/packs/*.json`) | every workspace |
| `<data folder>/rules/*.json` | every workspace |
| `<data folder>/workspaces/<workspace id>/rules/*.json` | one workspace |

Folders are read in that order, files by name. A pack with the **same name**
as one read before replaces it (to change a built-in pack, copy it, keep the
name, raise `version`). Other packs add to the rule set: maps merge, lists
append, frameworks keep pack order.

`atlas rules <workspace>` lists the packs an extract job would use and the
folders it looked in, and prints every problem of a broken pack. A broken
user pack fails the extract job with the same message. After changing a pack,
run `atlas extract <workspace> --force` (packs are not part of the job hash).

## Pack format

```json
{
  "schema": 2,
  "name": "polka",
  "version": "0.1.0",
  "language": "javascript",
  "description": "polka routers",
  "serverRoutes": { … }
}
```

- `schema` — pack format version. This build reads `1` to `4`; a newer
  schema is refused with "update atlas". Schema 2 adds `tableRefs` and
  `relationalQueries`; a schema 1 pack is read as before (it cannot hold
  those sections, and one that replaces a built-in pack keeps the built-in
  pack's — drizzle query ops were part of the extractor in schema 1).
  Schema 3 adds `httpWrappers` and `httpClients.clientHooks`; schema 4
  adds `testClients`.
- `name` — lower case letters, digits, `.`, `_`, `-`. Replaces a pack of the
  same name read before.
- `version` — the pack's own version; recorded on every extract run
  (`Result.packs`, `"name@version"`).
- `language` — `javascript` (TS/TSX/JS/JSX/MJS/CJS and Vue `<script>`). It is
  the only language with a grammar today; other values are refused. Opening a
  language means a grammar in `internal/parse`, an analyzer in
  `internal/extract` and an entry in `rulepack.languages`.
- One or more rule sections, below. Unknown fields are refused (typos show up).

### `serverRoutes` — router calls and mounts

```json
"serverRoutes": {
  "frameworks": [ { "name": "polka", "deps": ["polka"] } ],
  "extraDeps": [],
  "methodCalls": { "get": "GET", "subscribe": "GET" },
  "pathArg": 0,
  "handlerArg": -1,
  "receivers": ["app", "router"],
  "mounts": [
    { "property": "use", "form": "use", "unwrap": ["routes"] },
    { "property": "register", "form": "prefix-option", "prefixKey": "prefix" },
    { "property": "route", "form": "route", "pathKeys": ["url", "path"], "methodKey": "method", "handlerKey": "handler" },
    { "property": "registerRoutes", "form": "route-map", "baseKey": "prefixBase", "mapKey": "routes" }
  ],
  "globalPrefix": ["setGlobalPrefix"]
}
```

The rules apply to files whose nearest `package.json` (plus the root one) has
a dependency of any framework (or `extraDeps`). The first framework with a
dependency present names the routes (`routes.framework`).
`x.<methodCall>(path, …, handler)` is a route when the handler argument is a
function or the receiver is one of `receivers`. Argument positions count from
0; `-1` is the last argument. Mount forms:

| form | shape |
|---|---|
| `use` | `x.use('/p', mw, child)`, `x.use(child)`, `x.use(child.<unwrap>())` |
| `prefix-option` | `x.register(child, { <prefixKey>: '/p' })` |
| `route` | `x.route('/p', child)` or `x.route({ <methodKey>, <pathKeys…>, <handlerKey> })` |
| `route-map` | `x.registerRoutes({ <baseKey>: '/', <mapKey>: { '/p': child } })` |

### `decoratorRoutes` — decorated controllers

```json
"decoratorRoutes": {
  "framework": "nest",
  "deps": [],
  "classDecorators": ["Controller"],
  "methods": { "Get": "GET", "Post": "POST" }
}
```

`@Controller('p') class … { @Get(':id') m() {} }` → `GET /p/:id`. Paths may be
a string, `['p', …]` or `{ path: 'p' }`. Empty `deps` means every file.

### `clientRoutes` — client router records

```json
"clientRoutes": {
  "frameworks": [
    { "name": "vue-router", "deps": ["vue-router"] },
    { "name": "react-router", "deps": ["react-router-dom"], "markerKeys": ["element"] }
  ],
  "pathKey": "path",
  "childrenKey": "children",
  "routeKeys": ["component", "children", "redirect", "element"],
  "componentKeys": ["component", "element"]
}
```

An object with a string `pathKey` and any of `routeKeys` is a screen route;
nested records under `childrenKey` join their parent's path. A record with a
framework's marker key belongs to it, else to the first framework present.
Client router routes are screens: the HTTP linker skips them.

### `httpClients` — outgoing HTTP calls

```json
"httpClients": {
  "modules": [ { "module": "redaxios", "imports": ["default"], "role": "axios", "factories": { "create": "baseURL" } } ],
  "globals": { "fetch": "fetch" },
  "functions": ["useFetch"],
  "verbs": { "get": "GET", "post": "POST" },
  "requestProperty": "request",
  "methodKey": "method",
  "urlKey": "url",
  "instanceFactories": { "extend": "prefixUrl" },
  "heuristicReceiver": "(?i)(api|client)$"
}
```

`role` says how calls through the binding read: `axios` (`axios(url|config)`,
`.get(url)`, `.request(config)`), `ky` (`ky(url)`, `.get(url)`), `fetch`
(`fetch(url, init)`). `factories` / `instanceFactories` make client instances
whose base URL option is prepended to their calls.

`clientHooks` (schema 3) is a regexp of hook names that return a client
(`"(?i)^use\\w*(api|http|client)$"`): `const api = useApi()` makes `api` a
client, and `const { get, del: remove } = useApi()` makes `get` / `remove`
HTTP functions with the method of their `verbs` entry.

### `httpWrappers` — project functions that send a request (schema 3)

```json
"httpWrappers": [
  { "function": "request", "modules": ["umi", "*/request"], "urlArg": 0, "configArg": 1 },
  { "function": "useUpdateQuery", "modules": ["@/components/hooks"], "urlArg": 0, "method": "POST", "prefix": "/api" }
]
```

A call of a binding imported under `function` (`"default"` for the default
export) from one of `modules` is an HTTP call. `"*/request"` matches any
specifier ending in `/request` (`@/utils/request`, `../utils/request`); no
`modules` matches any import. The URL is the argument at `urlArg` (an object
there is read as the config, with the `httpClients` `urlKey`/`methodKey`);
the method comes from `methodArg`, the config object at `configArg`, or
`method` (default `GET`). `prefix` is put before a URL that starts with `/`
and does not already have it — the base the wrapper adds.

The extractor finds a wrapper in the same file by itself (a function that
passes a parameter as the URL); declare one that is imported from another
file or that calls a client the extractor cannot read. Built-in:
`openapi-request` (`request(url, { method })` / `request({ url, method })` of
umi, `@umijs/max`, `umi-request` and a project `…/request` module, as
`@umijs/openapi` generates) and SWR keys in `http-clients`
(`useSWR('/api/user', fetcher)`).

When a call matches no route by its own path, the workspace link also tries
`/api` + the path against the routes of the caller's own repository (a
full-stack app's client helper puts `/api` first: the edge has `apiPrefix`),
and, for a back end whose global prefix is a config value
(`app.setGlobalPrefix(globalPrefix)`, unseen `route_prefix_unknown`), the
path without its first one or two segments (the edge has `gatewayPrefix`).

### `testClients` — a server test's requests to its app (schema 4)

```json
"testClients": {
  "methods": ["inject"],
  "modules": [{ "module": "supertest", "imports": ["default"] }]
}
```

Read in test files a runner runs only (not mocks, fixtures or stories), and
stored as test HTTP calls (`http_calls.test = 1`), apart from the app's calls:
they are never http edges, so the call graph, feature chains and a route's
caller count do not see them. A `methods` entry takes the URL or a
`{ method, url }` config (`app.inject({ method: 'POST', url: '/x' })`,
`app.inject('/x')`), or starts a chain whose `httpClients` verb takes the URL
(`app.inject().post('/x')`); a call whose argument is neither
(`TestBed.inject(Service)`) is not a request. A binding imported from a
`modules` entry, called with the app, starts a chain the same way
(`request(app).post('/x')`). A test helper in the same file that passes a
parameter as the URL is followed like a wrapper.

The workspace link matches a test request to the routes of its own
repository only — exactly, or without one or two leading segments for a
routes plugin mounted under a prefix the extractor cannot read
(`register(routes, { prefix })`); of several such routes the ones in a
directory named like a dropped segment are kept. The matches are stored in
`test_http_links`; change impact lists a test that calls a route of a
changed or reached node as reaching it over `http`. Built-in: `test-clients`
(Fastify / light-my-request `inject`, supertest).

### `tables` — table definitions

```json
"tables": {
  "modulePrefix": "drizzle-orm",
  "functions": ["pgTable"],
  "schemaFunctions": ["pgSchema"],
  "schemaMethod": "table",
  "nameArg": 0,
  "columnsArg": 1,
  "columns": "drizzle-builder"
}
```

`columns` names the column reader (`drizzle-builder`: `{ col: type('db').notNull() }`).

### `tableStrings` — tables named by a string

```json
"tableStrings": { "ops": { "selectFrom": "select", "insertInto": "insert" }, "tableArg": 0 }
```

`ops` is described in [Query ops](#query-ops--ops).

### `tableRefs` — query methods that take a table definition (schema 2)

```json
"tableRefs": {
  "ops": { "from": "select", "innerJoin": "select", "insert": "insert", "update": "update", "delete": "delete" },
  "tableArg": 0
}
```

`db.select().from(users)`, `.innerJoin(users, …)`, `db.insert(users)`: when
argument `tableArg` of a call to one of the `ops` properties is a table
binding (an imported or top-level name — a `tables` definition), the
calling function's `db` edge to that table gets the op.

### `relationalQueries` — `db.query.<table>.<method>()` (schema 2)

```json
"relationalQueries": { "properties": ["query"], "ops": { "findMany": "select", "findFirst": "select" } }
```

`<client>.<property>.<table>.<method>()` with `property` one of
`properties` and `method` one of `ops`: `<table>` is the key of the table in
the schema object (drizzle: the table binding's exported name).

### Query ops — `ops`

Every section that reads queries maps a method name to its db op with one
field, `ops`: `tableStrings`, `tableRefs`, `relationalQueries`,
`repositories`, `modelClients`. An op is one of

| op | meaning |
|---|---|
| `select` | reads rows (find, count, join, query builder) |
| `insert` | adds rows |
| `update` | changes rows (soft delete too) |
| `delete` | removes rows |
| `merge` | insert or update (upsert, TypeORM `save`) |

The op lands on the `db` edge (`detail.op`). Maps of several packs merge (a later pack's entry wins),
so a user pack can add a method (`"findFirstOrThrow": "select"`) or change
one without copying the built-in pack. Built-in: `drizzle` (`tableRefs`,
`relationalQueries`), `kysely` (`tableStrings`), `typeorm` (`repositories`),
`prisma-client` (`modelClients`).

### `fileRoutes` — routes from file paths

```json
"fileRoutes": [
  { "framework": "next-page", "kind": "screen", "deps": ["next"],
    "roots": ["app", "src/app"], "extensions": [".tsx", ".jsx"], "files": ["page"], "privatePrefix": "_", "method": "GET" },
  { "framework": "next", "kind": "server", "deps": ["next"],
    "roots": ["app", "src/app"], "extensions": [".ts", ".js"], "files": ["route"], "methodExports": true },
  { "framework": "nuxt", "kind": "server", "deps": ["nuxt"],
    "roots": ["server/api"], "prefix": "/api", "extensions": [".ts"], "index": "index", "methodSuffix": true, "method": "ALL" }
]
```

A file under one of `roots` (relative to its nearest `package.json`) whose
package has one of `deps` is a route. Its path is `prefix` plus the folders
and file name: `[id]` → `:id`, `[...slug]` / `[[...slug]]` → `:slug*`,
`(group)` and `@slot` folders are dropped, `(.)x` → `x`. With `files`, only
those file names are routes (of their folder); `index` stands for its folder;
`ignore` skips first-level names (`api`); anything starting with
`privatePrefix` is not a route. The method is `method`, one route per
exported `GET`/`POST`/… (`methodExports`), or a file suffix
`users.get.ts` (`methodSuffix`). `kind: screen` routes are pages (their
handler is the default export); `kind: server` routes are endpoints the HTTP
linker matches calls to. Built-in: `nextjs` (app router pages and route
handlers, pages router and `pages/api`), `nuxt` (`pages/`, `server/api`,
`server/routes`).

### ORM rules — `entities`, `repositories`, `modelClients`, `schemaTables`

Tables and their uses from ORMs. Column keys use the shape of
`db_tables.columns_json`: `name`, `type`, `dbName`, `pk`, `notNull`,
`ref { table, column }`. Uses become `db` edges with `op`
(`select`/`insert`/`update`/`delete`/`merge`).

- `entities` (TypeORM): `classDecorators` (`Entity`) make a class a table
  (name from the decorator, else `tableNaming`: `snake_case` / `class`);
  `columns` maps column decorators to `""`, `pk` or `nullable`; `relations`
  maps relation decorators to `owner` (`ManyToOne`, always holds the foreign
  key `<prop>Id` or the `joinColumn` name) or `join-column` (`OneToOne`, only
  with `@JoinColumn`). Option keys: `nameKey`, `typeKey`, `nullableKey`,
  `primaryKey`, `referencedColumn`.
- `repositories`: `ops` (method → op, see [Query ops](#query-ops--ops)) on `getRepository(User)` (`factories`),
  receivers typed `Repository<User>` (`types`) or injected with
  `@InjectRepository(User)` (`injectDecorators`), `manager.find(User, …)`
  (`managers`) and `User.find()` (`activeRecord`). Edges are `static`
  (through the class binding), `via: entity`.
- `modelClients` (Prisma): `receivers.<model>.<op>()` — `prisma.user.findMany()`,
  `this.prisma.…`, `prisma.client.…`, `client.…`, `tx.…`; the model accessor matches a schema model.
  Edges are `string_match`, `via: model`.
- `schemaTables` (`language: "prisma"`): `format: "prisma"` reads `.prisma`
  files — models are tables (`@@map` name, `@id`/`@@id`, optional `?`,
  `@map`, `@relation(fields, references)`) and `model` symbols. Schema
  language packs hold only `schemaTables`.

Built-in: `typeorm`, `prisma-schema`, `prisma-client`.

## Checking a pack

1. Put the file in `<data folder>/rules/` (or the workspace folder).
2. `atlas rules <workspace>` — fix every problem it prints.
3. `atlas extract <workspace> --force`, then look at the routes / HTTP calls
   / tables screens or `atlas audit <workspace>`.
