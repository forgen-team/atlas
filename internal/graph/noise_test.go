package graph_test

import (
	"testing"

	"github.com/forgen-team/atlas/internal/filerole"
	. "github.com/forgen-team/atlas/internal/graph"
)

// Stories of the payment screen form their own component: it is marked
// noise, takes no area, leaves the map by default and comes back with the
// noise included (DESIGN §12.1 "노이즈 빼기").
func TestGraphNoise(t *testing.T) {
	f := newFixture(t)
	stories := map[string]string{}
	for _, n := range []string{"A", "B", "C", "D", "E"} {
		stories["src/views/paymentStories/"+n+".stories.ts"] = "import { pay } from '../payment/api'\nexport const " + n + " = () => pay\n"
	}
	writeFiles(t, f.fe, stories)
	gitRun(t, f.fe, "add", "-A")
	gitRun(t, f.fe, "commit", "-q", "-m", "stories")
	f.refresh(f.feID)
	f.run()
	equal(t, "stories component", f.rows(`SELECT name, COALESCE(area_id, '-'), json_extract(detail_json, '$.noise'), json_extract(detail_json, '$.roles.test')
		FROM components WHERE name LIKE '%Stories%'`), "views/paymentStories | - | test | 5")
	m, err := Map(f.ctx, f.db, "repo")
	if err != nil {
		t.Fatal(err)
	}
	if m.Totals.Components != 8 || m.Hidden.Components != 1 || m.Hidden.ByReason["test"] != 1 || m.NoiseIncluded {
		t.Errorf("default map: totals %+v hidden %+v", m.Totals, m.Hidden)
	}
	all, err := Map(filerole.WithNoise(f.ctx, true), f.db, "repo")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, g := range all.Groups {
		for _, n := range g.Components {
			if n.Name == "views/paymentStories" {
				found = n.Noise == "test"
			}
		}
	}
	if all.Totals.Components != 9 || all.Hidden.Components != 0 || !found {
		t.Errorf("map with noise: totals %+v, stories found %v", all.Totals, found)
	}
	// an excluded path or a repository role set in the settings applies at once
	if _, err := filerole.SaveSettings(f.ctx, f.db, filerole.Settings{ExcludePaths: []string{"src/views/settings"}, RepoRoles: map[string]string{f.utilID: filerole.RepoDoc}}); err != nil {
		t.Fatal(err)
	}
	m, err = Map(f.ctx, f.db, "repo")
	if err != nil {
		t.Fatal(err)
	}
	if m.Totals.Components != 5 || m.Hidden.ByReason["excluded"] != 1 || m.Hidden.ByReason["doc_repo"] != 2 {
		t.Errorf("map after settings: totals %+v hidden %+v", m.Totals, m.Hidden)
	}
}

// An API folder is code even when the generated contracts and tests beside
// its route files outnumber them (umami: route.ts · contract.generated.ts ·
// route.test.ts) — only a folder without a route of its own is noise.
func TestGraphRouteFolderIsNotNoise(t *testing.T) {
	f := newFixture(t)
	files := map[string]string{
		"src/modules/coupon/routes.ts": "export default async function routes(fastify: any) {\n  fastify.get('/coupons', async () => [])\n}\n",
	}
	for _, n := range []string{"a", "b", "c", "d"} {
		files["src/modules/coupon/"+n+".generated.ts"] = "export const " + n + " = 1\n"
		files["src/modules/contracts/"+n+".generated.ts"] = "export const " + n + " = 1\n"
	}
	files["src/modules/contracts/index.ts"] = "export const all = 1\n"
	writeFiles(t, f.be, files)
	gitRun(t, f.be, "add", "-A")
	gitRun(t, f.be, "commit", "-q", "-m", "coupon")
	f.refresh(f.beID)
	f.run()
	equal(t, "noise", f.rows(`SELECT name, COALESCE(json_extract(detail_json, '$.noise'), '') FROM components
		WHERE name IN ('modules/coupon', 'modules/contracts') ORDER BY name`), "modules/coupon | ", "modules/contracts | generated")
}
