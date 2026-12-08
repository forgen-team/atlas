package extract

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
)

// A user pack adds a server framework, a router method, an HTTP client
// module and a table string op without code changes.
func TestUserPackExtends(t *testing.T) {
	p, err := rulepack.Parse("user.json", []byte(`{"schema":1,"name":"user","version":"1","language":"javascript",
	  "serverRoutes":{"frameworks":[{"name":"polka","deps":["polka"]}],"methodCalls":{"subscribe":"GET"},"pathArg":0,"handlerArg":-1,"receivers":["svc"]},
	  "httpClients":{"modules":[{"module":"redaxios","imports":["default"],"role":"axios","factories":{"create":"baseURL"}}]},
	  "tableStrings":{"ops":{"fromTable":"select"},"tableArg":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	rs := rulepack.Merge(append(slices.Clone(rulepack.BuiltinPacks()), p))
	src := `import axios from 'redaxios'
const api = axios.create({ baseURL: '/v2' })
export function load() { return api.post('/orders', {}) }
svc.subscribe('/events', onEvent)
svc.get('/plain', onPlain)
export function q(db) { return db.fromTable('ignored', 'orders') }
`
	pool, err := sharedPool()
	if err != nil {
		t.Fatal(err)
	}
	f, err := analyzeFileWith(context.Background(), pool, rs, "src/app.ts", []byte(src), deps{"polka": true})
	if err != nil {
		t.Fatal(err)
	}
	var routes []string
	for _, r := range f.routes {
		routes = append(routes, fmt.Sprintf("%s %s %s", r.method, r.path, r.handler))
	}
	if want := []string{"GET /events onEvent", "GET /plain onPlain"}; !slices.Equal(routes, want) {
		t.Errorf("routes = %v, want %v", routes, want)
	}
	if got := httpOf(f); !slices.Equal(got, []string{"POST /orders api @load"}) {
		t.Errorf("http = %v", got)
	}
	if len(f.clients) != 1 || f.clients[0].base != "/v2" {
		t.Errorf("clients = %+v", f.clients)
	}
	if len(f.tableStrs) != 1 || f.tableStrs[0].name != "orders" {
		t.Errorf("tableStrs = %+v", f.tableStrs)
	}

	// Without the pack: no polka rules, redaxios is not a client.
	f, err = analyzeFile(context.Background(), pool, "src/app.ts", []byte(src), deps{"polka": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.routes) != 0 || len(f.clients) != 0 || len(f.tableStrs) != 0 {
		t.Errorf("built-in only: routes %d clients %d tableStrs %d", len(f.routes), len(f.clients), len(f.tableStrs))
	}
}

// A schema 2 user pack adds query builder methods that take a table binding
// and a relational query property: the ops come from the pack, not the code.
func TestUserPackQueryOps(t *testing.T) {
	p, err := rulepack.Parse("user.json", []byte(`{"schema":2,"name":"user","version":"1","language":"javascript",
	  "tableRefs":{"ops":{"upsertInto":"merge","joinOn":"select"},"tableArg":1},
	  "relationalQueries":{"properties":["rq"],"ops":{"findUnique":"select"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	src := `import { users, orders } from './schema'
export function save(db) { return db.upsertInto({}, users) }
export function join(db) { return db.joinOn(orders, users) }
export function one(db) { return db.rq.users.findUnique() }
`
	pool, err := sharedPool()
	if err != nil {
		t.Fatal(err)
	}
	ops := func(rs *rulepack.Set) (refs []string, rel []string) {
		f, err := analyzeFileWith(context.Background(), pool, rs, "src/q.ts", []byte(src), deps{})
		if err != nil {
			t.Fatal(err)
		}
		for k, list := range f.refOps {
			for _, o := range list {
				refs = append(refs, k.name+" "+o)
			}
		}
		slices.Sort(refs)
		for _, q := range f.relQueries {
			rel = append(rel, q.name+" "+q.op)
		}
		return refs, rel
	}
	refs, rel := ops(rulepack.Merge(append(slices.Clone(rulepack.BuiltinPacks()), p)))
	if want := []string{"users merge", "users select"}; !slices.Equal(refs, want) {
		t.Errorf("ref ops = %v, want %v", refs, want)
	}
	if want := []string{"users select"}; !slices.Equal(rel, want) {
		t.Errorf("relational = %v, want %v", rel, want)
	}
	if refs, rel := ops(rulepack.Builtin()); len(refs) != 0 || len(rel) != 0 {
		t.Errorf("built-in only: ref ops %v, relational %v", refs, rel)
	}
}
