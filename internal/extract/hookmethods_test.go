package extract_test

import "testing"

// TestHookReturnedMethods: the functions a store or composable returns
// (`defineStore(id, () => { …; return { save } })`, `function useX() { …
// return { load } }`) are symbols of their own, Hook.method; a caller's
// `s.save()` on `const s = useX()`, or a destructured `load()`, reaches that
// method, not only the hook, and a method calling its sibling by name too.
func TestHookReturnedMethods(t *testing.T) {
	db := extractFiles(t, map[string]string{
		"package.json": `{"name":"web"}`,
		"src/api.ts":   "export const post = (u: string) => fetch(u);\nexport const get = (u: string) => fetch(u);\n",
		"src/stores/tags.ts": `import { defineStore } from 'pinia';
import { post, get } from '../api';
export const useTagsStore = defineStore('tags', () => {
  const all = [];
  const refresh = async () => { await get('/tags'); };
  const createTag = async (name: string) => {
    await post('/tags');
    await refresh();
  };
  return { all, createTag, refresh };
});
`,
		"src/composables/useItems.ts": `import { get } from '../api';
export function useItems() {
  function load() { return get('/items'); }
  return { load };
}
`,
		"src/views/TagEdit.ts": `import { useTagsStore } from '../stores/tags';
import { useItems } from '../composables/useItems';
export function save() {
  const store = useTagsStore();
  store.createTag('x');
}
export function open() {
  const { load } = useItems();
  load();
}
`,
	})
	contains(t, "symbols", query(t, db, `SELECT symbol_path || ' ' || kind FROM symbols`),
		"src/stores/tags.ts#useTagsStore.createTag method",
		"src/stores/tags.ts#useTagsStore.refresh method",
		"src/composables/useItems.ts#useItems.load method",
	)
	edges := `SELECT COALESCE(fs.symbol_path,'-') || ' -> ' || COALESCE(ts.symbol_path,'-')
		FROM edges e LEFT JOIN symbols fs ON fs.id = e.from_symbol LEFT JOIN symbols ts ON ts.id = e.to_symbol
		WHERE e.kind = 'call_resolved'`
	contains(t, "edges", query(t, db, edges),
		"src/views/TagEdit.ts#save -> src/stores/tags.ts#useTagsStore.createTag",
		"src/views/TagEdit.ts#open -> src/composables/useItems.ts#useItems.load",
		"src/stores/tags.ts#useTagsStore.createTag -> src/api.ts#post",
		"src/stores/tags.ts#useTagsStore.createTag -> src/stores/tags.ts#useTagsStore.refresh",
		"src/composables/useItems.ts#useItems.load -> src/api.ts#get",
		"src/stores/tags.ts#useTagsStore -> src/stores/tags.ts#useTagsStore.createTag",
	)
}
