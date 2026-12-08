package extract

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
)

// A Next.js app's client: verbs taken from a client hook (umami's
// const { get } = useApi()), SWR keys, and generated OpenAPI clients'
// request(url, { method }) / request({ url, method }). A store hook's get
// and lodash get are not HTTP calls.
const hookClientTS = `import { useApi } from '@/components/hooks';
import useSWR from 'swr';
import { request } from '@/utils/request';
import req from '../utils/request';
import { get as pick } from 'lodash-es';
import { useStore } from '@/store';

export function useWebsites(websiteId: string) {
  const { get, post, del: remove } = useApi();
  get('/websites', { page: 1 });
  get(` + "`/websites/${websiteId}/stats`" + `);
  post(` + "`/websites/${websiteId}`" + `, { name });
  return remove(` + "`/websites/${websiteId}`" + `);
}
export function useTeams() {
  const api = useApi();
  return api.put('/teams/join', {});
}
export function Profile() {
  const { data } = useSWR('/api/user', fetcher);
  return data;
}
export async function login(body) {
  return request<any>('/api/auth/login', { method: 'POST', data: body });
}
export async function users() {
  return req({ url: '/system/users', method: 'get' });
}
export function noise(obj) {
  const { get: read } = useStore();
  read('/not/http');
  return pick(obj, 'a.b');
}
`

func TestClientHooksAndDeclaredWrappers(t *testing.T) {
	got := httpOf(analyzeSnippet(t, "src/components/hooks/useWebsites.ts", hookClientTS))
	want := []string{
		"GET /websites useApi @useWebsites",
		"GET /websites/:param/stats useApi @useWebsites",
		"POST /websites/:param useApi @useWebsites",
		"DELETE /websites/:param useApi @useWebsites",
		"PUT /teams/join api @useTeams",
		"GET /api/user  @Profile",
		"POST /api/auth/login  @login",
		"GET /system/users  @users",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("http calls:\n got %q\nwant %q", got, want)
	}
}

// A user pack's httpWrappers entry with a prefix: umami's useUpdateQuery(path)
// posts through useApi(), which puts /api before the path; a URL that already
// has the prefix keeps it.
func TestDeclaredWrapperPrefix(t *testing.T) {
	p, err := rulepack.Parse("umami-hooks.json", []byte(`{"schema":3,"name":"umami-hooks","version":"1","language":"javascript",
		"httpWrappers":[{"function":"useUpdateQuery","modules":["@/components/hooks"],"urlArg":0,"method":"POST","prefix":"/api"},
		{"function":"useDeleteQuery","modules":["*/useDeleteQuery"],"urlArg":0,"method":"DELETE","prefix":"/api/"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	rs := rulepack.Merge(append(slices.Clone(rulepack.Builtin().Packs), p))
	pool, err := sharedPool()
	if err != nil {
		t.Fatal(err)
	}
	src := `import { useUpdateQuery } from '@/components/hooks';
import { useDeleteQuery } from './queries/useDeleteQuery';
import { useUpdateQuery as other } from 'somewhere-else';
export function WebsiteEditForm({ websiteId }) {
  const { mutateAsync } = useUpdateQuery(` + "`/websites/${websiteId}`" + `);
  const del = useDeleteQuery('/api/teams/1');
  other('/no');
  return mutateAsync;
}
`
	f, err := analyzeFileWith(context.Background(), pool, rs, "src/app/WebsiteEditForm.tsx", []byte(src), deps{})
	if err != nil {
		t.Fatal(err)
	}
	got := httpOf(f)
	want := []string{"POST /api/websites/:param  @WebsiteEditForm", "DELETE /api/teams/1  @WebsiteEditForm"}
	if !slices.Equal(got, want) {
		t.Errorf("http calls:\n got %q\nwant %q", got, want)
	}
}

// Prisma calls through umami's prisma.client.<model> and a client / tx
// parameter are model uses.
func TestPrismaClientReceivers(t *testing.T) {
	f := analyzeSnippet(t, "src/queries/prisma/website.ts", `import prisma from '@/lib/prisma';
export async function getWebsite(id: string) {
  return prisma.client.website.findUnique({ where: { id } });
}
export async function resetWebsite(id: string) {
  return prisma.transaction(async tx => {
    await tx.websiteEvent.deleteMany({ where: { websiteId: id } });
    return tx.website.update({ where: { id }, data: { resetAt: new Date() } });
  });
}
export async function deleteTeam(client, teamId: string) {
  await client.teamUser.deleteMany({ where: { teamId } });
}
`)
	var got []string
	for _, u := range f.modelUses {
		got = append(got, fmt.Sprintf("%s %s @%s", u.name, u.op, f.symbols[u.sym].qual))
	}
	want := []string{"website select @getWebsite", "websiteEvent delete @resetWebsite", "website update @resetWebsite", "teamUser delete @deleteTeam"}
	if !slices.Equal(got, want) {
		t.Errorf("model uses:\n got %q\nwant %q", got, want)
	}
}

// matchAPIPrefix and matchUnknownPrefix: a call with no route of its own
// path reaches /api + path in its own repository (a Next.js app's useApi()),
// and a back end whose global prefix is a config value is reached by calls
// that carry it (/api/account/menus → /account/menus), from another repository.
func TestPrefixFallbacks(t *testing.T) {
	routes := []wsRoute{
		{id: 1, source: "web", sourceName: "acme-web", method: "GET", path: "/api/websites/:websiteId"},
		{id: 2, source: "nest", sourceName: "acme-nest", method: "GET", path: "/account/menus", prefixUnknown: true},
		{id: 3, source: "other", sourceName: "acme-other", method: "GET", path: "/websites/:id"},
		{id: 4, source: "nest", sourceName: "acme-nest", method: "GET", path: "/users", prefixUnknown: true},
	}
	tokens := serviceTokens(routes)
	by := map[int][]int{}
	for i := range routes {
		routes[i].segs = urlSegments(routes[i].path)
		by[len(routes[i].segs)] = append(by[len(routes[i].segs)], i)
	}
	ids := func(m []int) []int64 {
		var out []int64
		for _, i := range m {
			out = append(out, routes[i].id)
		}
		return out
	}
	for _, tc := range []struct {
		name string
		c    wsCall
		api  []int64
		pre  []int64
	}{
		{"own /api", wsCall{source: "web", method: "GET", url: "/websites/:param"}, []int64{1}, nil},
		{"other repo's /api is not tried", wsCall{source: "x", method: "GET", url: "/websites/:param/x"}, nil, nil},
		{"already /api", wsCall{source: "web", method: "GET", url: "/api/nothing/:param"}, nil, nil},
		{"env address", wsCall{source: "web", method: "GET", url: "/websites/:param", client: "base:API_URL"}, nil, nil},
		{"unknown global prefix", wsCall{source: "vue", method: "GET", url: "/api/account/menus"}, nil, []int64{2}},
		{"two prefix segments", wsCall{source: "vue", method: "GET", url: "/api/system/users"}, nil, []int64{4}},
		{"not from itself", wsCall{source: "nest", method: "GET", url: "/api/account/menus"}, nil, nil},
		{"a repository with routes calls its own origin", wsCall{source: "web", method: "GET", url: "/admin/users"}, nil, nil},
		{"a repository with routes over an env address naming none", wsCall{source: "web", method: "GET", url: "/api/users", client: "base:hostBase"}, nil, nil},
		{"a repository with routes over an env address naming the service", wsCall{source: "web", method: "GET", url: "/api/users", client: "base:NEST_URL"}, nil, []int64{4}},
		{"method must agree", wsCall{source: "vue", method: "POST", url: "/api/account/menus"}, nil, nil},
	} {
		if got := ids(matchAPIPrefix(tc.c, routes, by)); !slices.Equal(got, tc.api) {
			t.Errorf("%s: matchAPIPrefix = %v, want %v", tc.name, got, tc.api)
		}
		if got := ids(matchUnknownPrefix(tc.c, routes, by, tokens)); !slices.Equal(got, tc.pre) {
			t.Errorf("%s: matchUnknownPrefix = %v, want %v", tc.name, got, tc.pre)
		}
	}
}
