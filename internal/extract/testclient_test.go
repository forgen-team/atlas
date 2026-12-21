package extract

import (
	"fmt"
	"slices"
	"testing"
)

func testHTTPOf(f *facts) (test, app []string) {
	for _, h := range f.http {
		s := h.method + " " + h.url
		if h.test {
			test = append(test, s)
		} else {
			app = append(app, s)
		}
	}
	return test, app
}

// A server test's requests to the app it tests (testClients: Fastify
// app.inject in its config, URL and chain forms, supertest request(app))
// are test HTTP calls; the same shapes outside a test, a dependency
// injector's inject(Service) and a request built at run time are not, and
// none of them leaves an unseen dynamic-URL row.
func TestTestClientCalls(t *testing.T) {
	const spec = `import { buildTestApp } from '@test/integration/helpers/build-test-app.js';
import request from 'supertest';
import axios from 'axios';
const PATH = '/desk/v2/receipts';
describe('receipts', () => {
  it('creates', async () => {
    const res = await app.inject({
      method: 'POST',
      url: '/desk/v2/receipts',
      payload: {},
    });
    await app.inject({ method: 'GET', url: ` + "`/patients/${patient.id}/receipts-details`" + ` });
    await app.inject('/health');
    await app.inject().post('/desk/v2/receipts').payload({});
    await request(app.server).delete(PATH + '/1');
    await app.inject(조회경로());
    await app.inject({ method: 'GET', url: someUrl });
    TestBed.inject(ReceiptService);
    await axios.get('/api/mocked');
  });
});
async function post(url, payload) {
  return app.inject({ method: 'POST', url, payload });
}
it('helper', async () => { await post('/desk/v2/refunds', {}); });
`
	f := analyzeSnippet(t, "test/integration/receipts/create-receipts.spec.ts", spec)
	test, app := testHTTPOf(f)
	want := []string{"POST /desk/v2/receipts", "GET /patients/:param/receipts-details", "GET /health",
		"POST /desk/v2/receipts", "DELETE /desk/v2/receipts/1", "POST /desk/v2/refunds"}
	slices.Sort(test)
	slices.Sort(want)
	if fmt.Sprint(test) != fmt.Sprint(want) {
		t.Errorf("test calls = %q\nwant %q", test, want)
	}
	if len(app) != 0 {
		t.Errorf("a test's calls are never the app's: %q", app)
	}
	for _, u := range f.unseen {
		if u.kind == UnseenHTTPDynamic {
			t.Errorf("unseen in a test: %+v", u)
		}
	}

	// the same code outside a test is not read with the test client rules
	f = analyzeSnippet(t, "src/server/selfcheck.ts", `export async function check() { await app.inject({ method: 'GET', url: '/health' }); }`)
	if test, app := testHTTPOf(f); len(test) != 0 || len(app) != 0 {
		t.Errorf("outside a test: test %q app %q", test, app)
	}
	// nor in a mock or a fixture (they serve requests, they do not test a route)
	f = analyzeSnippet(t, "test/integration/fixtures/index.ts", `export async function createPatient() { return app.inject({ method: 'POST', url: '/patients' }); }`)
	if test, _ := testHTTPOf(f); len(test) != 0 {
		t.Errorf("fixture: %q", test)
	}
}

// matchTestCall: a test's request reaches the routes of its own repository
// only — exactly, or behind a mount prefix the extractor did not read (the
// dropped segments naming the route file's directory break a tie).
func TestMatchTestCall(t *testing.T) {
	routes := []wsRoute{
		{id: 1, source: "B", method: "POST", path: "/v2/receipts", filePath: "src/desk/routes/v2/receipts.ts"},
		{id: 2, source: "B", method: "POST", path: "/v2/receipts", filePath: "src/crm/routes/v2/receipts.ts"},
		{id: 3, source: "B", method: "GET", path: "/health", filePath: "src/app.ts"},
		{id: 4, source: "C", method: "POST", path: "/desk/v2/receipts", filePath: "src/desk/receipts.ts"},
		{id: 5, source: "B", method: "GET", path: "/patients/:id", filePath: "src/patients/routes.ts"},
	}
	bySegs := map[int][]int{}
	for i := range routes {
		routes[i].segs = urlSegments(routes[i].path)
		bySegs[len(routes[i].segs)] = append(bySegs[len(routes[i].segs)], i)
	}
	for _, tc := range []struct {
		method, url, want string
	}{
		{"POST", "/desk/v2/receipts", "[1] /desk"}, // not C's same path: a test calls its own app
		{"GET", "/health", "[3] "},
		{"GET", "/patients/:param", "[5] "},
		{"DELETE", "/desk/v2/receipts", "[] "},
		{"GET", "/x/:param", "[] "}, // nothing literal is left after the prefix
		{"GET", "https://example.com/health", "[] "},
	} {
		m, prefix := matchTestCall(wsCall{source: "B", method: tc.method, url: tc.url, test: true}, routes, bySegs)
		var ids []int64
		for _, ri := range m {
			ids = append(ids, routes[ri].id)
		}
		if got := fmt.Sprint(ids, " ", prefix); got != tc.want {
			t.Errorf("%s %s: %s, want %s", tc.method, tc.url, got, tc.want)
		}
	}
}

// A function const declared inside another function that passes its
// parameter as the URL (const 요청 = (method, url, payload) => app.inject(…))
// is a wrapper: its calls in the declaring block are requests, with the
// method from its method parameter; the same name outside that block is not.
func TestLocalArrowWrapper(t *testing.T) {
	const helpers = `export function 선수금변경클라이언트(app, doctor) {
  const 요청 = (method: 'POST' | 'PATCH' | 'DELETE', url: string, payload: Record<string, unknown>) =>
    app.inject({ method, url, headers: jsonHeaders(), payload });
  const 조회 = async (url: string) => {
    const res = await app.inject({ method: 'GET', url, headers: authHeaders() });
    return res.json().results;
  };
  return {
    선수금사용수금: (patient) => 요청('POST', '/desk/v2/receipts', { 차트Id: patient.차트_id }),
    충전변경이력: async (id: string) => (await 조회(` + "`/desk/prepaid/charges/${id}/revisions`" + `)).수정이력,
  };
}
export function other() { return 요청('DELETE', '/not/the/local/one', {}); }
`
	f := analyzeSnippet(t, "test/integration/prepaid/prepaid-modify-helpers.ts", helpers)
	test, _ := testHTTPOf(f)
	slices.Sort(test)
	if want := []string{"GET /desk/prepaid/charges/:param/revisions", "POST /desk/v2/receipts"}; fmt.Sprint(test) != fmt.Sprint(want) {
		t.Errorf("test calls = %q, want %q", test, want)
	}

	// the same rule in application code
	f = analyzeSnippet(t, "src/api/receipts.ts", `import axios from 'axios'
export function receiptsApi() {
  const send = (method, url) => axios.request({ method, url })
  return { create: () => send('POST', '/v2/receipts') }
}
`)
	if _, app := testHTTPOf(f); fmt.Sprint(app) != "[POST /v2/receipts]" {
		t.Errorf("app calls = %q", app)
	}
}
