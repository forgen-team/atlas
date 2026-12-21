package extract_test

import (
	"slices"
	"testing"
)

// TestImportedWrapperCalls: a function exported from one file that sends its
// parameter as the URL (useUpdateQuery(path) → post(path), inside the
// callback it hands on) is a request wrapper for every file importing it:
// useUpdateQuery('/websites') there is POST /websites, with the method of
// the wrapped verb. A call of the wrapper with a non-URL argument, a call of
// an imported function that wraps nothing, and the wrapper's own call are
// not requests.
func TestImportedWrapperCalls(t *testing.T) {
	db := extractFiles(t, map[string]string{
		"src/hooks/useApi.ts": "export function useApi() {\n  return { get: (u) => fetch(u), post: (u, b) => fetch(u, { method: 'POST', body: b }), del: (u) => fetch(u, { method: 'DELETE' }) }\n}\n",
		"src/hooks/useUpdateQuery.ts": "import { useApi } from './useApi'\n" +
			"export function useUpdateQuery(path: string, params?: any) {\n" +
			"  const { post, useMutation } = useApi()\n" +
			"  return useMutation({ mutationFn: (data) => post(path, { ...data, ...params }) })\n}\n",
		"src/hooks/useDeleteQuery.ts": "import { useApi } from './useApi'\n" +
			"export const useDeleteQuery = (path: string) => {\n" +
			"  const { del } = useApi()\n  return () => del(path)\n}\n",
		"src/hooks/format.ts": "export function formatPath(p: string) { return p.trim() }\n",
		"src/app/WebsiteAddForm.tsx": "import { useUpdateQuery } from '../hooks/useUpdateQuery'\n" +
			"import { useDeleteQuery } from '../hooks/useDeleteQuery'\n" +
			"import { formatPath } from '../hooks/format'\n" +
			"export function WebsiteAddForm({ id }) {\n" +
			"  const { mutateAsync } = useUpdateQuery('/websites', { teamId: 1 })\n" +
			"  const remove = useDeleteQuery(`/websites/${id}`)\n" +
			"  const label = formatPath('/not/a/request')\n" +
			"  const other = useUpdateQuery(label)\n" +
			"  return null\n}\n",
	})
	got := query(t, db, `SELECT f.path, h.method, h.url_pattern FROM http_calls h JOIN files f ON f.id = h.file_id WHERE f.path LIKE 'src/app/%' ORDER BY h.line`)
	want := []string{
		"src/app/WebsiteAddForm.tsx | DELETE | /websites/:param",
		"src/app/WebsiteAddForm.tsx | POST | /websites",
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("http calls = %q, want %q", got, want)
	}
}
