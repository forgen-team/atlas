package flow

import (
	"testing"

	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/filerole"
)

// Tests and doc repositories stay out of the flows unless the noise is
// asked for (DESIGN §12.1 "노이즈 빼기"); the policy counts say how many are confirmed.
func TestFlowNoise(t *testing.T) {
	db := fixture(t)
	run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (4, 'SNAP_SRC_FE', 'src/api/pay.spec.ts', 'ts', 10, 'h4')`)
	run(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('SRC_SPECS', 'WS', 'git', 'specs', '{}')`)
	run(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('SNAP_SPECS', 'SRC_SPECS', 'abc', '2026-01-02T00:00:00Z', '1', 'done')`)
	run(t, db, `INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES ('SNAP_SPECS', ?, '2026-01-02T00:00:00Z', '{}')`, extract.Version)
	for i, p := range []string{"billing.md", "auth.md", "tools/check.ts"} {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAP_SPECS', ?, 'md', 10, 'hs')`, 900+i, p)
	}

	v, err := SystemFlow(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if v.Totals.Sources != 3 || v.Totals.HiddenSources != 1 || v.Totals.HiddenFiles != 4 {
		t.Errorf("default totals %+v (want the 3 code repositories, the spec file and the doc repository's 3 files hidden)", v.Totals)
	}
	be := sysNode(v, "src:SRC_BE")
	if be.Policies != 2 || be.PoliciesConfirmed != 1 {
		t.Errorf("policies %d confirmed %d", be.Policies, be.PoliciesConfirmed)
	}
	all, err := SystemFlow(filerole.WithNoise(ctx, true), db)
	if err != nil {
		t.Fatal(err)
	}
	if all.Totals.Sources != 4 || all.Totals.HiddenFiles != 0 || all.Totals.Files != v.Totals.Files+4 {
		t.Errorf("with noise %+v (default %+v)", all.Totals, v.Totals)
	}
	if _, err := TraceFeature(ctx, db, "shop-frontend:src/api/pay.spec.ts", "", 2); err == nil {
		t.Error("a test file is not a trace start by default")
	}
	if _, err := TraceFeature(filerole.WithNoise(ctx, true), db, "shop-frontend:src/api/pay.spec.ts", "", 2); err != nil {
		t.Errorf("trace of a test file with the noise: %v", err)
	}
}

func sysNode(v System, id string) SysNode {
	for _, n := range v.Nodes {
		if n.ID == id {
			return n
		}
	}
	return SysNode{}
}
