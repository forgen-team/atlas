package extract

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

func analyzeSnippet(t *testing.T, p, src string) *facts {
	t.Helper()
	pool, err := sharedPool()
	if err != nil {
		t.Fatal(err)
	}
	f, err := analyzeFile(context.Background(), pool, p, []byte(src), deps{})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func httpOf(f *facts) []string {
	var out []string
	for _, h := range f.http {
		owner := ""
		if h.sym >= 0 {
			owner = f.symbols[h.sym].qual
		}
		out = append(out, fmt.Sprintf("%s %s %s @%s", h.method, h.url, h.client, owner))
	}
	return out
}

const authClientTS = `import { env } from './env'
export class AuthClient {
  private get baseUrl(): string {
    return env.vars.ACME_AUTH_PRIVATE_URL;
  }
  private async fetch<T>(url: string): Promise<T> {
    const base = this.baseUrl;
    const res = await fetch(` + "`${base}${url}`" + `, { signal: x });
    return (await res.json()) as T;
  }
  private async send(method: 'POST' | 'PATCH', url: string, body?: unknown) {
    return fetch(` + "`${this.baseUrl}${url}`" + `, { method, body: JSON.stringify(body) });
  }
  async getUser(sub: string) {
    return this.fetch<{ data?: User }>(` + "`/users/${encodeURIComponent(sub)}`" + `);
  }
  async rename(sub: string) {
    return this.send('PATCH', ` + "`/users/${sub}`" + `, {});
  }
}
async function getJson<T>(path: string): Promise<T> {
  const baseUrl = requireEnv('ACME_CRM_URL');
  const res = await fetch(` + "`${baseUrl}${path}`" + `, { method: 'GET' });
  return res.json();
}
export function channels(pk: number) {
  return getJson(` + "`/crm/private/channels/${pk}`" + `);
}
export async function perms(sub: string) {
  const endpoint = ` + "`${env.vars.ACME_AUTH_PRIVATE_URL}/permissions/users/${sub}`" + `;
  return fetch(endpoint, { method: 'GET' });
}
export const getCustomer = (id: string) => fetch(` + "`/customers/${id}`" + `);
`

func TestHTTPWrappersAndBaseNames(t *testing.T) {
	f := analyzeSnippet(t, "src/lib/auth-client.ts", authClientTS)
	got := httpOf(f)
	want := []string{
		"GET /permissions/users/:param base:ACME_AUTH_PRIVATE_URL @perms",
		"GET /customers/:param  @getCustomer",
		"GET /users/:param base:ACME_AUTH_PRIVATE_URL @AuthClient.getUser",
		"PATCH /users/:param base:ACME_AUTH_PRIVATE_URL @AuthClient.rename",
		"GET /crm/private/channels/:param base:ACME_CRM_URL @channels",
	}
	if !slices.Equal(got, want) {
		t.Errorf("http\n%q\nwant\n%q", got, want)
	}
	for _, u := range f.unseen {
		if u.kind == UnseenHTTPDynamic {
			t.Errorf("wrapper call left unseen: %+v", u)
		}
	}
}

const typedTS = `import Service from './service'
import { Repo } from './repo'
export default async function routes(app) {
  const service = new Service(app.db)
  app.get('/x', async () => service.getX())
}
export class Handler {
  private cache = new Cache()
  constructor(private readonly repo: Repo, other: Other) {}
  run(s: Service) {
    this.repo.find()
    this.cache.get()
    s.getX()
    other.nope()
  }
}
`

func TestReceiverTypes(t *testing.T) {
	f := analyzeSnippet(t, "src/routes.ts", typedTS)
	var got []string
	for _, c := range f.calls {
		if c.recv != "" {
			got = append(got, c.name+":"+c.recv)
		}
	}
	want := []string{"getX:Service", "find:Repo", "get:Cache", "getX:Service"}
	if !slices.Equal(got, want) {
		t.Errorf("typed calls %v, want %v", got, want)
	}
}

func TestMatchCallServices(t *testing.T) {
	routes := []wsRoute{
		{id: 1, source: "A", sourceName: "acme-auth-backend", method: "GET", path: "/users/:sub"},
		{id: 2, source: "C", sourceName: "acme-crm-backend", method: "GET", path: "/private/channels/:pk"},
		{id: 3, source: "C", sourceName: "acme-crm-backend", method: "POST", path: "/messages/send"},
		{id: 4, source: "I", sourceName: "acme-insurance-backend", method: "POST", path: "/customers"},
	}
	by := map[int][]int{}
	for i := range routes {
		routes[i].segs = urlSegments(routes[i].path)
		by[len(routes[i].segs)] = append(by[len(routes[i].segs)], i)
	}
	tokens := serviceTokens(routes)
	if !slices.Equal(tokens["A"], []string{"auth"}) || !slices.Equal(tokens["C"], []string{"crm"}) {
		t.Fatalf("tokens %v", tokens)
	}
	ids := func(m []int) []int64 {
		var out []int64
		for _, i := range m {
			out = append(out, routes[i].id)
		}
		return out
	}
	cases := []struct {
		name    string
		c       wsCall
		want    []int64
		gateway bool
	}{
		{"env name picks the service", wsCall{source: "I", client: "base:ACME_AUTH_PRIVATE_URL", method: "GET", url: "/users/:param", path: "src/lib/x.ts"}, []int64{1}, false},
		{"gateway prefix names the service", wsCall{source: "I", client: "base:PRIVATE_URL", method: "GET", url: "/crm/private/channels/:param", path: "src/lib/client.ts"}, []int64{2}, true},
		{"folder names the service", wsCall{source: "I", client: "base:", method: "POST", url: "/messages/send", path: "src/lib/crm/client.ts"}, []int64{3}, false},
		{"outside API from a back end stays unmatched", wsCall{source: "I", client: "base:SMS_URL", method: "POST", url: "/messages/send", path: "src/lib/message/sms.ts"}, nil, false},
		{"a back end does not call itself over its env address", wsCall{source: "I", client: "base:INSURANCE_URL", method: "POST", url: "/customers", path: "src/x.ts"}, nil, false},
		{"an address no name tells reaches the repository's own route", wsCall{source: "I", client: "base:", method: "POST", url: "/customers", path: "src/tracker/index.ts"}, []int64{4}, false},
		{"an address no name tells, no own route", wsCall{source: "I", client: "base:", method: "GET", url: "/users/:param", path: "src/tracker/index.ts"}, nil, false},
		{"masked or parameter-only URL matches nothing", wsCall{source: "F", method: "POST", url: ":param«SECRET:x»", path: "src/x.ts"}, nil, false},
		{"front end through a neutral env name", wsCall{source: "F", client: "base:VITE_API", method: "POST", url: "/customers", path: "src/api/p.ts"}, []int64{4}, false},
		{"a relative call from a repository with routes stays in it", wsCall{source: "I", method: "GET", url: "/users/:param", path: "src/x.ts"}, nil, false},
		{"relative to an unknown address", wsCall{source: "F", client: "base:BASE_URL", method: "GET", url: ":paramusers/:param", path: "src/x.ts"}, nil, false},
	}
	for _, tc := range cases {
		m, gw := matchCall(tc.c, routes, by, tokens)
		if !slices.Equal(ids(m), tc.want) || gw != tc.gateway {
			t.Errorf("%s: %v %v, want %v %v", tc.name, ids(m), gw, tc.want, tc.gateway)
		}
	}
}

const constURLTS = `import { api } from '@/apis'
const QUOTATIONS = '/dojang/quotations'
export const list = () => api.get(QUOTATIONS)
export const create = (body) => api.post(QUOTATIONS, body)
export const one = (id: string) => api.get(` + "`${QUOTATIONS}/${id}`" + `)
export const other = (key: string) => api.get(key)
export const local = () => api.get(` + "`/x/${QUOTATIONS}`" + `)
export const joined = (id: string) => api.get('/y/' + id)
`

// TestImportedClientConstURL: a call on an imported client whose URL is a
// same-file string const, alone or leading a template, is a request like a
// literal one; a parameter is not a URL, a concatenation that starts with a path is.
func TestImportedClientConstURL(t *testing.T) {
	f := analyzeSnippet(t, "src/apis/dojang.ts", constURLTS)
	got := httpOf(f)
	want := []string{
		"GET /dojang/quotations api @list",
		"POST /dojang/quotations api @create",
		"GET /dojang/quotations/:param api @one",
		"GET /x//dojang/quotations api @local", "GET /y/:param api @joined",
	}
	if !slices.Equal(got, want) {
		t.Errorf("http\n%q\nwant\n%q", got, want)
	}
}

const literalUnionTS = `import { makeRestApiRequest } from '@n8n/rest-api-client'
type TagsApiEndpoint = '/tags' | '/annotation-tags'
export function createTagsApi(endpoint: TagsApiEndpoint) {
	return {
		getTags: async (context) => await makeRestApiRequest(context, 'GET', endpoint),
		updateTag: async (context, id: string) => await makeRestApiRequest(context, 'PATCH', ` + "`${endpoint}/${id}`" + `),
	}
}
export function one(path: '/x' | 'y') { return makeRestApiRequest(ctx, 'GET', path) }
export function other(path: string) { return makeRestApiRequest(ctx, 'GET', path) }
`

// TestURLParamLiteralUnion: a URL parameter whose type is a union of URL
// string literals makes a request to each of them; any other parameter
// type says nothing.
func TestURLParamLiteralUnion(t *testing.T) {
	f := analyzeSnippet(t, "src/tags.api.ts", literalUnionTS)
	got := httpOf(f)
	want := []string{
		"GET /tags  @createTagsApi",
		"GET /annotation-tags  @createTagsApi",
		"PATCH /tags/:param  @createTagsApi",
		"PATCH /annotation-tags/:param  @createTagsApi",
	}
	if !slices.Equal(got, want) {
		t.Errorf("http\n%q\nwant\n%q", got, want)
	}
}
