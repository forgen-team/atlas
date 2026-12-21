package extract_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/connector/git"
	. "github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// A front end that keeps the API function of each document kind in a schema
// object and calls whichever schema the screen holds: schema.printApiFunction(…)
// and an alias `const f = schema.printApiFunction; f(…)`.
var propCallFiles = map[string]string{
	"package.json": `{"name": "front", "dependencies": {"vue": "^3"}}`,
	"src/apis/documents.ts": "export const postCertificate = (b: unknown) => b\n" +
		"export const postOpinion = (b: unknown) => b\n",
	"src/schemas/certificate.ts": "import { postCertificate } from '../apis/documents'\n" +
		"export const certificateSchema = { title: 'c', printApiFunction: postCertificate }\n",
	"src/schemas/opinion.ts": "import { postOpinion } from '../apis/documents'\n" +
		"export const opinionSchema = { title: 'o', printApiFunction: postOpinion }\n",
	"src/issue.ts": "export async function issue(schema: Schema, p: unknown) {\n" +
		"  return schema.printApiFunction(p)\n}\n" +
		"export async function log(schema: Schema, p: unknown) {\n" +
		"  const send = schema.printApiFunction\n  return send(p)\n}\n" +
		"export function rows(xs: number[]) {\n  return xs.map(x => x)\n}\n",
	"src/maps.ts": "import { postOpinion } from './apis/documents'\n" +
		"export const m = { map: postOpinion, onSubmit: postOpinion, scrollTo: postOpinion }\n" +
		"export function use(el: El, p: P) {\n  el.scrollTo(0)\n  p.onSubmit()\n}\n",
}

// TestPropertyFunctionCall: calling a function kept in an object property
// reaches every function some object literal of the repository binds to that
// property name — a name-only edge, like a bare name defined in a few files.
// A property name that is a built-in method (map, scrollTo) or an event
// callback (onSubmit) links nothing.
func TestPropertyFunctionCall(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "front")
	newRepo(t, dir, propCallFiles)
	gitRun(t, dir, "commit", "-q", "-m", "init")
	st, err := store.Open(filepath.Join(root, "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	src, _, err := git.Register(ctx, db, "ws", dir)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := snapshot.Take(ctx, db, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Run(ctx, db, snap.SnapshotID); err != nil {
		t.Fatal(err)
	}
	got := query(t, db, `SELECT fs.name || ' -> ' || ts.name FROM edges e
		JOIN symbols fs ON fs.id = e.from_symbol JOIN symbols ts ON ts.id = e.to_symbol
		WHERE e.kind = 'call_name_only' ORDER BY 1`)
	want := []string{"issue -> postCertificate", "issue -> postOpinion", "log -> postCertificate", "log -> postOpinion"}
	if len(got) != len(want) {
		t.Fatalf("property calls = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("property calls = %q, want %q", got, want)
			break
		}
	}
}
