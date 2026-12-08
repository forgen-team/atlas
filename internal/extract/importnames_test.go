package extract_test

import (
	"context"
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/impact"
)

// importNameFiles: lib/limits.ts exports calcCap, otherCap, FREE_LIMIT and a
// default; each other file takes them a different way (named, alias,
// namespace member, namespace passed whole, default, barrels, a side-effect
// and a dynamic import).
var importNameFiles = map[string]string{
	"package.json": `{"name": "app"}`,
	"src/lib/limits.ts": "export const FREE_LIMIT = 1\n" +
		"export function calcCap(n: number) {\n  return n * FREE_LIMIT\n}\n" +
		"export function otherCap() {\n  return 2\n}\n" +
		"export default function defCap() {\n  return 3\n}\n",
	"src/lib/index.ts":      "export { calcCap, otherCap } from './limits'\n",
	"src/lib/all.ts":        "export * from './limits'\n",
	"src/lib/again.ts":      "import { calcCap } from './limits'\nexport { calcCap }\n",
	"src/a-named.ts":        "import { calcCap } from './lib/limits'\nexport const a = () => calcCap(1)\n",
	"src/b-other.ts":        "import { otherCap } from './lib/limits'\nexport const b = () => otherCap()\n",
	"src/c-alias.ts":        "import { calcCap as cc } from './lib/limits'\nexport const c = [cc]\n",
	"src/d-ns.ts":           "import * as L from './lib/limits'\nexport const d = () => L.calcCap(2)\nexport const d2 = L.FREE_LIMIT\n",
	"src/e-ns-other.ts":     "import * as L from './lib/limits'\nexport const e = () => L.otherCap()\n",
	"src/f-ns-whole.ts":     "import * as L from './lib/limits'\nexport const f = () => Object.keys(L)\n",
	"src/g-default.ts":      "import defCap from './lib/limits'\nexport const g = () => defCap()\n",
	"src/h-barrel.ts":       "import { calcCap } from './lib'\nexport const h = () => calcCap(3)\n",
	"src/i-barrel-other.ts": "import { otherCap } from './lib'\nexport const i = () => otherCap()\n",
	"src/j-star.ts":         "import { calcCap } from './lib/all'\nexport const j = [calcCap]\n",
	"src/k-star-other.ts":   "import { otherCap } from './lib/all'\nexport const k = [otherCap]\n",
	"src/l-again.ts":        "import { calcCap } from './lib/again'\nexport const l = [calcCap]\n",
	"src/m-side.ts":         "import './lib/limits'\n",
	"src/n-dyn.ts":          "export const n = () => import('./lib/limits')\n",
	"src/p-const.ts":        "import { FREE_LIMIT } from './lib/limits'\nexport const p = FREE_LIMIT\n",
}

// walkedFiles: path → certainty of the strongest walked node in that file.
func walkedFiles(g impact.Graph) map[string]string {
	rank := map[string]int{"static": 3, impact.CertaintyFileImport: 2, "name_only": 1}
	out := map[string]string{}
	for _, n := range append(append([]impact.Node{}, g.Nodes...), g.More...) {
		if c, ok := out[n.Path]; !ok || rank[n.Via.Certainty] > rank[c] {
			out[n.Path] = n.Via.Certainty
		}
	}
	return out
}

// TestSymbolImpactKeepsImportersOfTheName: a symbol's impact lists only the
// files that take that name — named, aliased, a namespace member, through a
// barrel (named, `export *`, imported then exported) — "정적 확정"; files
// that use the module whole (namespace passed on, import()) as file_import;
// files that take other names, the default, or nothing are left out.
func TestSymbolImpactKeepsImportersOfTheName(t *testing.T) {
	db := extractFiles(t, importNameFiles)
	g, err := impact.Analyze(context.Background(), db, impact.Input{Kind: impact.KindSymbols, Targets: []string{"src/lib/limits.ts#calcCap"}, NoLLM: true})
	if err != nil {
		t.Fatal(err)
	}
	got := walkedFiles(g)
	want := map[string]string{
		"src/a-named.ts": "static", "src/c-alias.ts": "static", "src/d-ns.ts": "static",
		"src/lib/index.ts": "static", "src/h-barrel.ts": "static",
		"src/lib/all.ts": "static", "src/j-star.ts": "static",
		"src/lib/again.ts": "static", "src/l-again.ts": "static",
		"src/f-ns-whole.ts": impact.CertaintyFileImport, "src/n-dyn.ts": impact.CertaintyFileImport,
	}
	for p, c := range want {
		if got[p] != c {
			t.Errorf("%s: certainty %q, want %q", p, got[p], c)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s listed (%s): it does not take calcCap", p, got[p])
		}
	}

	// the default export: only its default importer (and the module-whole
	// users; lib/all.ts too — `export *` is kept for every name, an
	// over-report for a default export, which it does not pass on)
	g, err = impact.Analyze(context.Background(), db, impact.Input{Kind: impact.KindSymbols, Targets: []string{"src/lib/limits.ts#defCap"}, NoLLM: true})
	if err != nil {
		t.Fatal(err)
	}
	got = walkedFiles(g)
	files := []string{}
	for p := range got {
		files = append(files, p)
	}
	slices.Sort(files)
	if !slices.Equal(files, []string{"src/f-ns-whole.ts", "src/g-default.ts", "src/lib/all.ts", "src/n-dyn.ts"}) || got["src/g-default.ts"] != "static" {
		t.Errorf("defCap walked = %v", got)
	}

	// a whole-file target still lists every importer of the file
	g, err = impact.Analyze(context.Background(), db, impact.Input{Kind: impact.KindSymbols, Targets: []string{"src/lib/limits.ts"}, NoLLM: true})
	if err != nil {
		t.Fatal(err)
	}
	got = walkedFiles(g)
	for _, p := range []string{"src/b-other.ts", "src/e-ns-other.ts", "src/g-default.ts", "src/m-side.ts", "src/p-const.ts"} {
		if got[p] != "static" {
			t.Errorf("file target: %s = %q, want static", p, got[p])
		}
	}
}

// TestImportEdgeNames: what each import edge records (extract.Version 9).
func TestImportEdgeNames(t *testing.T) {
	db := extractFiles(t, importNameFiles)
	rows := query(t, db, `SELECT f.path, json_remove(json_remove(e.detail_json, '$.via'), '$.spec') FROM edges e JOIN files f ON f.id = e.from_file
		WHERE e.kind = 'import' AND e.to_symbol IS NULL`)
	contains(t, "import edges", rows,
		`src/c-alias.ts | {"form":"static","names":["calcCap"],"symbols":["src/lib/limits.ts#calcCap"]}`,
		`src/d-ns.ts | {"form":"static","names":["calcCap","FREE_LIMIT"],"symbols":["src/lib/limits.ts#calcCap","src/lib/limits.ts#FREE_LIMIT"]}`,
		`src/f-ns-whole.ts | {"form":"static","names":[],"open":true}`,
		`src/g-default.ts | {"form":"static","names":["default"],"symbols":["src/lib/limits.ts#defCap"]}`,
		`src/h-barrel.ts | {"form":"static","names":["calcCap"],"symbols":["src/lib/limits.ts#calcCap"]}`,
		`src/lib/all.ts | {"form":"reexport","names":[],"reexports":true,"star":true}`,
		`src/lib/again.ts | {"form":"static","names":["calcCap"],"reexports":true,"symbols":["src/lib/limits.ts#calcCap"]}`,
		`src/lib/index.ts | {"form":"reexport","names":["calcCap","otherCap"],"reexports":true,"symbols":["src/lib/limits.ts#calcCap","src/lib/limits.ts#otherCap"]}`,
		`src/m-side.ts | {"form":"static","names":[]}`,
		`src/n-dyn.ts | {"form":"dynamic","names":[],"open":true}`,
	)
}
