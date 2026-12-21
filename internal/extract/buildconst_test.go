package extract_test

import (
	"slices"
	"testing"
)

// TestBuildConstantURL: a bundler's build-time constant (rollup replace,
// vite define: `__COLLECT_API_ENDPOINT__: process.env.X || '/api/send'`)
// stands for its path in a request built from it: the tracker's fetch to
// `${host}__COLLECT_API_ENDPOINT__` is POST /api/send.
func TestBuildConstantURL(t *testing.T) {
	db := extractFiles(t, map[string]string{
		"rollup.tracker.config.js": "import replace from '@rollup/plugin-replace'\n" +
			"export default { input: 'src/tracker/index.ts', plugins: [replace({\n" +
			"  __COLLECT_API_HOST__: process.env.COLLECT_API_HOST || '',\n" +
			"  __COLLECT_API_ENDPOINT__: process.env.COLLECT_API_ENDPOINT || '/api/send',\n" +
			"})] }\n",
		"src/tracker/index.ts": "const host = '__COLLECT_API_HOST__' || location.origin\n" +
			"const endpoint = `${host.replace(/\\/$/, '')}__COLLECT_API_ENDPOINT__`\n" +
			"export function send(payload) {\n" +
			"  return fetch(endpoint, { method: 'POST', body: JSON.stringify(payload) })\n}\n",
	})
	got := query(t, db, `SELECT f.path, h.method, h.url_pattern FROM http_calls h JOIN files f ON f.id = h.file_id WHERE f.path LIKE 'src/tracker/%'`)
	want := []string{"src/tracker/index.ts | POST | /api/send"}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("http calls = %q, want %q", got, want)
	}
}
