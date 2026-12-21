package extract

import (
	"fmt"
	"slices"
	"testing"
)

func targetsOf(f *facts) []string {
	var out []string
	for _, t := range f.targets {
		owner := ""
		if t.sym >= 0 {
			owner = f.symbols[t.sym].qual
		}
		out = append(out, fmt.Sprintf("%s @%s", t.key, owner))
	}
	return out
}

// A function invoke whose payload is a request object: the object with a
// literal path is a call; a helper whose path is a parameter is a wrapper
// and its calls with literal paths are the calls (method from the options
// object's key, its default otherwise). The nested requestContext repeats
// the request and is not another call; a route definition (with a
// handler, also when registered on a server built from an import), a
// request object that goes nowhere but a log line, a path that is no
// absolute path, and one in a test are not calls.
const invokeClientTS = `import { LambdaClient, InvokeCommand } from '@aws-sdk/client-lambda';
import Fastify from 'fastify';
import env from './env.js';
const client = new LambdaClient({ region: 'r' });
const app = Fastify();
const TARGET = env.vars.ACME_PRIVATE_LAMBDA_NAME ?? ` + "`acme-orders-private-${env.vars.STAGE}-api`" + `;

export async function sendOne(request: object) {
  const path = '/private/orders';
  const event = { httpMethod: 'POST', path, body: JSON.stringify(request), requestContext: { httpMethod: 'POST', path: '/prod/private/orders' } };
  return client.send(new InvokeCommand({ FunctionName: TARGET, InvocationType: 'RequestResponse', Payload: JSON.stringify(event) }));
}

async function invokePost<T>(path: string, request: object, options: { method?: 'POST' | 'PUT' } = {}): Promise<T> {
  const method = options.method ?? 'POST';
  const event = { httpMethod: method, path, body: JSON.stringify(request) };
  const res = await client.send(new InvokeCommand({ FunctionName: TARGET, Payload: JSON.stringify(event) }));
  return res as T;
}

export const judge = (body: object) => invokePost('/private/refusals/judge', body);
export const pause = (body: object) => invokePost('/private/journeys/pause', body, { method: 'PUT' });

export function logOnly(path: string) {
  console.log(JSON.stringify({ httpMethod: 'GET', path }));
}
export const route = { method: 'GET', url: '/health', handler: async () => 'ok' };
app.route({ method: 'GET', url: '/private/health', handler: async () => 'ok' });
app.route({ method: 'GET', url: '/private/ready', handler() { return 'ok'; } });
export async function sendInline(request: object) {
  return client.send(new InvokeCommand({ FunctionName: TARGET, Payload: JSON.stringify({ httpMethod: 'DELETE', path: '/private/orders/one',
    body: JSON.stringify(request), requestContext: { httpMethod: 'DELETE', path: '/prod/private/orders/one' } }) }));
}
export async function statusOnly() {
  return client.send(new InvokeCommand({ FunctionName: TARGET, Payload: JSON.stringify({ httpMethod: 'GET', path: 'status' }) }));
}
`

func TestRequestObjects(t *testing.T) {
	got := httpOf(analyzeSnippet(t, "src/lib/orders-client.ts", invokeClientTS))
	want := []string{
		"POST /private/orders base:ACME_PRIVATE_LAMBDA_NAME @sendOne",
		"POST /private/refusals/judge base:ACME_PRIVATE_LAMBDA_NAME @judge",
		"PUT /private/journeys/pause base:ACME_PRIVATE_LAMBDA_NAME @pause",
		"DELETE /private/orders/one base:ACME_PRIVATE_LAMBDA_NAME @sendInline",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("http calls:\n got %q\nwant %q", got, want)
	}
	if got := httpOf(analyzeSnippet(t, "src/lib/__tests__/orders-client.test.ts", invokeClientTS)); len(got) != 0 {
		t.Errorf("a test's request objects are not the app's calls: %q", got)
	}
}

// The outside target of a transport is the shape of the deployment name it
// is given, the same however the name is held (a const with an env
// fallback, a function's return, a const in the calling function), and a
// call of a helper that passes its parameter on names the target with its
// argument. Fixed strings, bare env reads and templates written in place
// (a log line) are not targets; nor are calls of non-transports, a name of
// too few fixed letters, or one ending in a substitution.
const targetsTS = `import { InvokeCommand } from '@aws-sdk/client-lambda';
import invokeLambda from './lambda.js';
import env from './env.js';

function gatewayName(): string {
  return env.vars.GATEWAY_LAMBDA_NAME ?? ` + "`acme-messages-${env.vars.STAGE}-Post`" + `;
}
const named = () => ` + "`acme-messages-${process.env.STAGE}-Post`" + `;

export async function viaReturn(payload: object) {
  const fn = gatewayName();
  return invokeLambda(fn, payload);
}
export async function viaArrow(payload: object) {
  const functionName = named();
  return invokeLambda(functionName, payload);
}
async function send(name: string, payload: object) {
  return new InvokeCommand({ FunctionName: name, InvocationType: 'RequestResponse', Payload: JSON.stringify(payload) });
}
export async function viaHelper(payload: object) {
  const n = ` + "`acme-billing-${env.vars.STAGE}-charge`" + `;
  return send(n, payload);
}
export async function notTargets(payload: object) {
  invokeLambda('fixed-name', payload);
  invokeLambda(env.vars.REGION_NAME, payload);
  invokeLambda(` + "`acme-inline-${env.vars.STAGE}-x`" + `, payload);
  const msg = ` + "`failed ${payload}`" + `;
  invokeLambda(msg, payload);
  const local = ` + "`acme-local-${env.vars.STAGE}-y`" + `;
  helperOutside(local);
  const short = ` + "`ab-${env.vars.STAGE}-c`" + `;
  invokeLambda(short, payload);
  const open = ` + "`acme-messages-${env.vars.STAGE}`" + `;
  invokeLambda(open, payload);
}
`

func TestTransportTargets(t *testing.T) {
	got := targetsOf(analyzeSnippet(t, "src/lib/messages.ts", targetsTS))
	want := []string{
		"name:acme-messages-*-post @viaReturn",
		"name:acme-messages-*-post @viaArrow",
		"name:acme-billing-*-charge @viaHelper",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("targets:\n got %q\nwant %q", got, want)
	}
}

func TestHTTPTargetKey(t *testing.T) {
	for _, c := range []struct{ client, url, want string }{
		{"base:SMSGW_URL", "/messages/:param", "addr:smsgw"},
		{"base:SMSGW_BASE_URL", "/x", "addr:smsgw"},
		{"", "https://rest.smsgw.com/api/v1/profile", "addr:smsgw"},
		{"", "/relative", ""},
		{"", "https://:param/x", ""},
		{"base:url", "/x", ""},
		{"inst:3", "/x", ""},
	} {
		if got := httpTargetKey(c.client, c.url); got != c.want {
			t.Errorf("httpTargetKey(%q, %q) = %q, want %q", c.client, c.url, got, c.want)
		}
	}
}

// A local bound to an imported function (directly, or as the fallback of an
// injected dependency) and then called calls that function; a local bound
// to a parameter or a literal calls nothing of the module.
func TestAliasCalls(t *testing.T) {
	f := analyzeWith(t, "src/jobs/notify.ts", `import { postNotice } from '../lib/notice-client';
import { logLine } from '../lib/log';
function localHelper() { return 1; }
export async function run(deps: { post?: typeof postNotice }, other: () => void) {
  const send = deps.post ?? postNotice;
  const log = logLine;
  const help = (localHelper);
  const param = other;
  const fixed = 'x';
  await send({});
  log('done');
  help();
  param();
}
`, deps{})
	var got []string
	for _, c := range f.calls {
		owner := "-"
		if c.owner >= 0 {
			owner = f.symbols[c.owner].qual
		}
		got = append(got, owner+" "+c.base+"."+c.name)
	}
	for _, want := range []string{"run .postNotice", "run .logLine", "run .localHelper"} {
		if !slices.Contains(got, want) {
			t.Errorf("calls %v lack %q", got, want)
		}
	}
	for _, not := range []string{"run .other", "run .deps"} {
		if slices.Contains(got, not) {
			t.Errorf("calls %v hold %q", got, not)
		}
	}
}

// The rows of a file's transports and the outside address of each HTTP call
// the app makes; a test's call names no target.
func TestLinkTargets(t *testing.T) {
	l := &linker{facts: []*facts{{targets: []targetFact{{sym: 0, line: 3, key: "name:acme-x-*-post", via: "invoke"}}}}}
	out := &linkOutput{http: []httpRow{
		{file: 0, sym: 1, line: 9, url: "/messages", client: "base:SMSGW_URL"},
		{file: 0, sym: 2, line: 12, url: "/messages", client: "base:SMSGW_URL", test: true},
		{file: 0, sym: 1, line: 14, url: "/local"},
	}}
	l.linkTargets(out)
	var got []string
	for _, r := range out.targets {
		got = append(got, fmt.Sprintf("%d:%d %s %s", r.sym, r.line, r.key, r.via))
	}
	want := []string{"0:3 name:acme-x-*-post invoke", "1:9 addr:smsgw http"}
	if !slices.Equal(got, want) {
		t.Errorf("rows %q, want %q", got, want)
	}
}
