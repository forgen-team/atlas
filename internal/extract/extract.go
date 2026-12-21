// Package extract is the TS/JS/Vue static extractor (design §5.3, §10 S4·S5).
// For one snapshot it parses every stored code file (masked contents from
// file_blobs) with internal/parse, one file at a time — the tree is dropped
// as soon as the file's facts are taken — and writes:
//
//   - symbols: functions, classes, methods, arrow-function consts, exported
//     consts, interfaces, types, enums, Vue components; symbol_path
//     "path#Class.method", line range, export flag, span_hash (evidence.SpanHash over the masked
//     file content — the re-anchoring engine recomputes it the same way),
//     complexity (1 + branch points).
//   - edges: import (resolved file: relative, extension-less, index,
//     tsconfig paths/baseUrl with extends and references, package.json
//     exports/main), submodule (an import that crosses a submodule path into
//     the linked source's latest snapshot; also a Vue <template> component
//     tag → the component it binds, from the SFC's component symbol, detail
//     form "template": static when imported / registered in the SFC,
//     name_only when it only matches a global app.component), call_resolved (callee bound by an
//     import or a same-file declaration, certainty static), call_name_only
//     (only the name matches an exported symbol elsewhere, name_only), db
//     (symbol uses a drizzle table binding = static, names it in a kysely
//     call = string_match) and, workspace-wide, http (FE call URL ↔ BE route
//     pattern, string_match; see LinkWorkspace).
//   - routes (fastify/express/hono/koa with mount prefixes, Nest, Vue Router,
//     React Router), http_calls (axios/ky/fetch/$fetch and client instances
//     with their baseURL), db_tables (drizzle pgTable/mysqlTable/sqliteTable,
//     schema.table).
//   - unseen: parse errors, dynamic import(var), obj[key](), event-bus
//     strings, unresolved imports, imports into unregistered submodules,
//     dynamic route paths and URLs, and HTTP calls no route matched.
//
// The framework patterns (routes, HTTP calls, tables) come from rule packs
// (internal/extract/rulepack, docs/RULE-PACKS.md): built-in packs plus the
// user packs of the data folder.
//
// Running a snapshot again replaces its previous results (idempotent).
package extract

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
	"github.com/forgen-team/atlas/internal/graph/graphjob"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/parse"
)

// Version is the extractor version (extract_runs.version, job input hash).
// 2: Vue <template> component edges. 3: typed receivers (svc.m(), this.svc.m()),
// URL wrappers (getJson(path) → fetch(`${base}${path}`)), local URL consts and
// env/config address names on HTTP calls (client "base:…"). 4: framework
// patterns skip every filerole test file (mocks, stories, fixtures too).
// 5: drizzle query reads vs writes and table keys (primary key, NOT NULL, foreign keys).
// 6: journey material — client route titles, menu labels, screen headings,
// screen actions (@click / onClick and button text), branch conditions.
// 7: rule packs — Next.js / Nuxt file routes, Prisma schema models and
// client calls, TypeORM entities and repository calls (with their ops and keys).
// 8: real Next.js / Prisma apps — declared HTTP wrappers and client hooks
// (rule pack schema 3), Prisma calls through prisma.client / client, /api
// prefix and gateway-prefix workspace links, per-component fe/be roles in
// full-stack monorepo repos.
// 9: import edges name what they bind (detail names / symbols / open / star /
// reexports) — a symbol's impact keeps only the files that import that name.
// 10: test HTTP calls — a test's requests to the app it tests (rule pack
// schema 4 testClients: app.inject, supertest) as http_calls.test = 1,
// linked to their routes in test_http_links, never as http edges.
// 11: drizzle table columns spread from a same-file object (...공통칼럼)
// are the table's columns too.
// 12: a request URL passed as a same-file constant (alone or heading a
// template) to an imported api client is the call's path.
// 13: requests written as objects (httpClients.requestEvent: { httpMethod,
// path } handed to a function invoke) are HTTP calls, through path-parameter
// wrappers too; transports' outside targets and HTTP calls' outside
// addresses as external_targets keys (transport.go).
// 14: a call of an object property holding a function (schema.printApiFunction(p),
// or through a local alias) reaches the functions object literals bind to
// that property name, as name-only call edges (propcalls.go).
// 15: a call of what a hook handed back (`const { mutate: save } =
// useSaveMutation(); save()`, `m.mutate()` on `const m = useX()`) is a call
// of the hook itself (receivers.go hookCalled); a router file's all-parameter
// route is reached behind the mount its sibling routes were called under
// (httplink.go matchLearnedMounts).
// 16: a class whose decorator takes a path ('/tags') is a controller and its
// methods decorated with an HTTP verb of a known framework are its routes
// (server.go onClassRoutes); a call with one HTTP verb string and a URL
// argument is an HTTP call (client.go verbPathCall).
// 17: a top-level request wrapper of one file called with a URL from
// another file is an HTTP call of the calling file (wrapimport.go).
// 18: a request built from a bundler's build-time constant goes to the path
// its config gives (buildconst.go).
// 19: a back end's request to an address nothing names (a page script's own
// host) reaches its own route of that path (services.go matchCall); a URL
// parameter typed as a union of URL literals ('/tags' | '/annotation-tags')
// makes a request to each (client.go urlLiterals).
// 20: the functions a hook or setup store returns are its methods, Hook.m
// (symbols.go hookMethods); `useX().m()` and a destructured `m()` call that
// method, and the hook calls each of its methods.
// 21: a local holding what a function returns, its return type written as a
// class (`const svc = getSvc()`, `getSvc(): Svc`), calls that class's method
// (receivers.go calledFn, linkcalls.go typedCall); a method a typed
// receiver's class inherits (`this.repo.save()` on `extends Repository<T>`)
// reaches the class's constructor, which configures what it runs on.
// 22: a route whose path is configured at run time is still a route, named
// by the expression holding its path (`<url>`, server.go dynamicPath) and
// never matched to a request; a shorthand `{ url, handler }` names its handler;
// a URL built by a path builder of the file (`${logPath(id)}/answer`, a const
// arrow whose body is the path) is the path it builds (client.go builtURL).
// 23: a request whose URL is put together with + ('/waiting/' + id,
// '/waiting?date=' + d) is a request (client.go looksLikeURL).
const Version = "23"

// JobKind is the jobs.kind of an extract job (one snapshot).
const JobKind = "extract"

// Result is what an extract job reports.
type Result struct {
	SnapshotID string `json:"snapshotId"`
	SourceName string `json:"sourceName"`
	Files      int    `json:"files"`
	Symbols    int    `json:"symbols"`
	Imports    struct {
		Internal   int `json:"internal"`   // relative / alias / package / submodule specifiers
		Resolved   int `json:"resolved"`   // of Internal
		Submodule  int `json:"submodule"`  // of Resolved, into a linked submodule source
		Unlinked   int `json:"unlinked"`   // into a submodule that is not a registered source
		Unresolved int `json:"unresolved"` // of Internal
		External   int `json:"external"`   // npm packages
	} `json:"imports"`
	Calls struct {
		Total      int `json:"total"`
		Resolved   int `json:"resolved"`   // call_resolved
		NameOnly   int `json:"nameOnly"`   // call_name_only
		External   int `json:"external"`   // callee imported from an npm package
		Unresolved int `json:"unresolved"` // locals, parameters, globals, unknown receivers
	} `json:"calls"`
	// Templates counts Vue <template> component tags (one per tag name per SFC).
	Templates struct {
		Static  int `json:"static"`  // bound in the SFC (import / components:{})
		Global  int `json:"global"`  // matched a global app.component registration only
		Unbound int `json:"unbound"` // neither (npm UI library plugins, built-ins)
	} `json:"templates"`
	// Journey material (ui_labels, ui_actions, branch_points).
	Journey struct {
		RouteTitles int `json:"routeTitles"` // client routes with a human-written title
		Menus       int `json:"menus"`
		Headings    int `json:"headings"`
		Actions     int `json:"actions"`
		Bound       int `json:"bound"` // of Actions, bound to a function by name
		Branches    int `json:"branches"`
	} `json:"journey"`
	Routes    int `json:"routes"`
	HTTPCalls int `json:"httpCalls"`
	// TestHTTPCalls are the requests tests send to the app they test
	// (testClients: app.inject, supertest), not in HTTPCalls.
	TestHTTPCalls int            `json:"testHttpCalls"`
	Tables        int            `json:"tables"`
	DBEdges       int            `json:"dbEdges"`
	Edges         map[string]int `json:"edges"`
	Unseen        map[string]int `json:"unseen"`
	// Packs are the rule packs the extraction ran with ("name@version").
	Packs      []string `json:"packs"`
	ParseMS    int64    `json:"parseMs"`
	DurationMS int64    `json:"durationMs"`
}

var (
	poolOnce sync.Once
	pool     *parse.Pool
	poolErr  error
)

// workers is the number of files parsed at once (shared by concurrent jobs).
func workers() int { return max(2, runtime.NumCPU()/2) }

func sharedPool() (*parse.Pool, error) {
	poolOnce.Do(func() { pool, poolErr = parse.NewPool(workers()) })
	return pool, poolErr
}

// Run extracts one done snapshot with the built-in rule packs.
func Run(ctx context.Context, db *sql.DB, snapshotID string) (Result, error) {
	return RunWith(ctx, db, rulepack.Builtin(), snapshotID)
}

// RunWith extracts one done snapshot with the rules rs, replacing earlier
// results, then relinks the workspace-wide HTTP edges.
func RunWith(ctx context.Context, db *sql.DB, rs *rulepack.Set, snapshotID string) (Result, error) {
	started := time.Now()
	p, err := sharedPool()
	if err != nil {
		return Result{}, err
	}
	snap, err := loadSnapshot(ctx, db, snapshotID)
	if err != nil {
		return Result{}, err
	}
	fs, code, err := loadFileSet(ctx, db, snap, true)
	if err != nil {
		return Result{}, err
	}
	fa, err := analyzeAll(ctx, db, p, rs, fs, code)
	if err != nil {
		return Result{}, err
	}
	if err := p.Release(); err != nil {
		return Result{}, err
	}
	parseMS := time.Since(started).Milliseconds()
	l := newLinker(ctx, db, rs, fs, code, fa)
	out, err := l.run()
	if err != nil {
		return Result{}, err
	}
	res := l.stats
	res.SnapshotID, res.SourceName, res.Files, res.ParseMS = snap.id, snap.sourceName, len(code), parseMS
	res.Packs = rs.Names()
	summarize(&res, fa, out)
	res.DurationMS = time.Since(started).Milliseconds()
	if err := write(ctx, db, snap, code, fa, out, &res); err != nil {
		return Result{}, err
	}
	if _, err := LinkWorkspace(ctx, db); err != nil {
		return Result{}, err
	}
	res.DurationMS = time.Since(started).Milliseconds()
	return res, nil
}

func summarize(res *Result, fa []*facts, out *linkOutput) {
	res.Edges, res.Unseen = map[string]int{}, map[string]int{}
	for _, f := range fa {
		res.Symbols += len(f.symbols)
	}
	for _, e := range out.edges {
		res.Edges[e.kind]++
	}
	for _, u := range out.unseen {
		res.Unseen[u.kind]++
	}
	res.Routes, res.Tables, res.DBEdges = len(out.routes), len(out.tables), res.Edges["db"]
	for _, h := range out.http {
		if h.test {
			res.TestHTTPCalls++
		} else {
			res.HTTPCalls++
		}
	}
	for _, r := range out.routes {
		if r.title != "" {
			res.Journey.RouteTitles++
		}
	}
	for _, f := range fa {
		for _, l := range f.labels {
			if l.kind == LabelMenu {
				res.Journey.Menus++
			} else {
				res.Journey.Headings++
			}
		}
		for _, a := range f.actions {
			res.Journey.Actions++
			if a.bound == BoundName {
				res.Journey.Bound++
			}
		}
		res.Journey.Branches += len(f.branches)
	}
}

// batchFiles is how many files' contents are held in memory at once.
const batchFiles = 256

// analyzeAll parses the code files batch by batch on the worker pool.
func analyzeAll(ctx context.Context, db *sql.DB, p *parse.Pool, rs *rulepack.Set, fs *fileSet, code []fileRef) ([]*facts, error) {
	out := make([]*facts, len(code))
	depsByDir := map[string]deps{}
	for i := 0; i < len(code); i += batchFiles {
		part := code[i:min(i+batchFiles, len(code))]
		contents, err := readContents(ctx, db, part)
		if err != nil {
			return nil, err
		}
		if err := analyzeBatch(ctx, p, rs, fs, part, contents, out[i:], depsByDir); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func analyzeBatch(ctx context.Context, p *parse.Pool, rs *rulepack.Set, fs *fileSet, part []fileRef, contents map[string]string, out []*facts, depsByDir map[string]deps) error {
	ds := make([]deps, len(part))
	pkgDirs := make([]string, len(part))
	for j, f := range part {
		ds[j] = fileDeps(fs, f.path, depsByDir)
		if pkg := fs.nearestPkg(f.path); pkg != nil {
			pkgDirs[j] = pkg.dir
		}
	}
	var wg sync.WaitGroup
	errs := make([]error, len(part))
	sem := make(chan struct{}, workers())
	for j, f := range part {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			fa, err := analyzeFileWith(ctx, p, rs, f.path, []byte(contents[f.hash]), ds[j])
			if err != nil && ctx.Err() == nil {
				// A parser failure on one file is shown as unseen, not a failed job.
				fa = &facts{path: f.path, exports: map[string]string{}, refs: map[string][]int32{},
					unseen: []unseenFact{{line: 1, kind: UnseenParseError, note: "parser failed: " + clip(err.Error(), 120)}}}
				err = nil
			}
			if fa != nil {
				addFileRoutes(rs, fa, pkgDirs[j], ds[j])
			}
			out[j], errs[j] = fa, err
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func fileDeps(fs *fileSet, p string, cache map[string]deps) deps {
	pkg := fs.nearestPkg(p)
	key := ""
	if pkg != nil {
		key = pkg.dir
	}
	if d, ok := cache[key]; ok {
		return d
	}
	d := deps{}
	if root := fs.pkgByDir[""]; root != nil {
		for k := range root.deps {
			d[k] = true
		}
	}
	if pkg != nil {
		for k := range pkg.deps {
			d[k] = true
		}
	}
	cache[key] = d
	return d
}

// JobInput is the input of an extract job.
type JobInput struct {
	SnapshotID string `json:"snapshotId"`
}

// doneHooks run after a successful extract job (the policy job chains itself here).
var doneHooks []func(ctx context.Context, db *sql.DB, workspaceID string) error

// OnDone registers h for every later successful extract job of a workspace.
// Register at program start (package init).
func OnDone(h func(ctx context.Context, db *sql.DB, workspaceID string) error) {
	doneHooks = append(doneHooks, h)
}

// JobHandler runs extract jobs with the built-in rule packs only.
func JobHandler(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
	return NewJobHandler("")(ctx, db, job)
}

// NewJobHandler runs extract jobs with the built-in rule packs plus the user
// packs of the data folder (rulepack.Dirs), then queues the workspace's graph
// job and runs the done hooks (AfterDone). The jobs.Follow rules hold the
// graph job until no extract job of the workspace is left, and a policy job
// queued by a hook until the graph job is done, so it can link its cards to
// components. A broken user pack fails the job with the pack's problems.
func NewJobHandler(dataDir string) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
		rs, err := rulepack.Load(rulepack.Dirs(dataDir, job.WorkspaceID)...)
		if err != nil {
			return nil, err
		}
		return runJob(ctx, db, rs, job)
	}
}

func runJob(ctx context.Context, db *sql.DB, rs *rulepack.Set, job jobs.Job) (any, error) {
	var in JobInput
	if err := json.Unmarshal(job.Input, &in); err != nil {
		return nil, fmt.Errorf("extract job input: %w", err)
	}
	res, err := RunWith(ctx, db, rs, in.SnapshotID)
	if err != nil {
		return nil, err
	}
	if err := AfterDone(ctx, db, job.WorkspaceID); err != nil {
		return nil, err
	}
	return res, nil
}

// The graph job runs after the workspace's extract jobs (one at a time, one
// queued at a time: jobs.Follow).
func init() { jobs.Follow(graphjob.Kind, JobKind) }

// AfterDone queues what follows a successful extract job of the workspace:
// its graph job, then the done hooks' jobs.
func AfterDone(ctx context.Context, db *sql.DB, workspaceID string) error {
	if workspaceID == "" {
		return nil
	}
	if err := graphjob.Queue(ctx, db, workspaceID); err != nil {
		return err
	}
	for _, h := range doneHooks {
		if err := h(ctx, db, workspaceID); err != nil {
			return fmt.Errorf("after extract: %w", err)
		}
	}
	return nil
}

// InputHash is the job input hash of a snapshot at this extractor version.
func InputHash(snapshotID string) string {
	sum := sha256.Sum256([]byte(snapshotID + "\x00" + Version))
	return hex.EncodeToString(sum[:])
}

// Queue adds an extract job for a snapshot unless one with the same input
// hash is queued, running or done. It writes the jobs row directly so the
// snapshot job can chain it without a jobs.Runner; any runner with an
// extract handler on this database picks it up.
func Queue(ctx context.Context, db *sql.DB, workspaceID, snapshotID string) error {
	hash := InputHash(snapshotID)
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE kind = ? AND input_hash = ? AND state != ?`,
		JobKind, hash, jobs.Failed).Scan(&n); err != nil {
		return fmt.Errorf("find extract job: %w", err)
	}
	if n > 0 {
		return nil
	}
	raw, err := json.Marshal(JobInput{SnapshotID: snapshotID})
	if err != nil {
		return err
	}
	var ws any
	if workspaceID != "" {
		ws = workspaceID
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO jobs (id, kind, workspace_id, input_hash, state, created_at, input_json) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id.New(), JobKind, ws, hash, jobs.Queued, id.Now(), string(raw)); err != nil {
		return fmt.Errorf("queue extract job: %w", err)
	}
	return nil
}
