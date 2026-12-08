package audit

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestNoiseShare measures how much noise (tests, generated files, doc
// repositories — internal/filerole) the map, areas, flows and question packs
// show with the noise included (the behaviour before DESIGN §12.1 "노이즈
// 빼기") and by default. It rebuilds the graph, so give it a copy.
//
//	ATLAS_TUNE_DB=<workspace .db copy> go test -run TestNoiseShare -v -timeout 30m ./internal/audit
func TestNoiseShare(t *testing.T) {
	path := os.Getenv("ATLAS_TUNE_DB")
	if path == "" {
		t.Skip("set ATLAS_TUNE_DB to a workspace database copy")
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	var ws string
	if err := db.QueryRow(`SELECT workspace_id FROM components LIMIT 1`).Scan(&ws); err != nil {
		t.Fatal(err)
	}
	nf, err := filerole.LoadFilter(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range nf.Repos() {
		t.Logf("repo %s: role %s · files %v", r.Source, r.Role, r.Files)
	}
	all := filerole.WithNoise(ctx, true)
	for _, mode := range []struct {
		name string
		ctx  context.Context
	}{{"before (noise included)", all}, {"after (default)", ctx}} {
		if _, err := graph.Run(mode.ctx, db, ws, time.Now()); err != nil {
			t.Fatal(err)
		}
		mapShare(t, mode.name, mode.ctx, db)
		flowShare(t, mode.name, mode.ctx, db, nf)
		packShare(t, mode.name, mode.ctx, db, ws, nf)
	}
}

func mapShare(t *testing.T, name string, c context.Context, db *sql.DB) {
	t.Helper()
	// the map with everything, to judge each component; then the map as read in mode c
	full, err := graph.Map(filerole.WithNoise(ctx, true), db, "area")
	if err != nil {
		t.Fatal(err)
	}
	var comps, noisy, files, noisyFiles, members, noisyMembers int
	for _, g := range full.Groups {
		for _, n := range g.Components {
			comps++
			files += n.Files
			if n.Noise != "" {
				noisy++
				noisyFiles += n.Files
			}
			if g.Key != "" {
				members++
				if n.Noise != "" {
					noisyMembers++
				}
			}
		}
	}
	shown, err := graph.Map(c, db, "area")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s · map: components %d (noise %d = %.1f%%, files %d/%d) · shown %d · hidden %d · area members %d (noise %d = %.1f%%) · areas %d",
		name, comps, noisy, share(noisy, comps), noisyFiles, files, shown.Totals.Components, shown.Hidden.Components,
		members, noisyMembers, share(noisyMembers, members), len(full.Groups)-1)
}

func flowShare(t *testing.T, name string, c context.Context, db *sql.DB, nf *filerole.Filter) {
	t.Helper()
	sys, err := flow.SystemFlow(c, db)
	if err != nil {
		t.Fatal(err)
	}
	areas, err := graph.Areas(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	var items, noisy int
	for _, a := range areas {
		af, err := flow.Area(c, db, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range af.Stages {
			for _, it := range s.Items {
				src, p, ok := strings.Cut(it.Impact, ":")
				if !ok {
					continue
				}
				items++
				if nf.Code(nf.SourceID(src), p) != "" {
					noisy++
				}
			}
		}
	}
	t.Logf("%s · flow: system sources %d · files %d · hidden files %d · hidden sources %d · area-flow file items %d (noise %d = %.1f%%) over %d areas",
		name, sys.Totals.Sources, sys.Totals.Files, sys.Totals.HiddenFiles, sys.Totals.HiddenSources, items, noisy, share(noisy, items), len(areas))
}

func packShare(t *testing.T, name string, c context.Context, db *sql.DB, ws string, nf *filerole.Filter) {
	t.Helper()
	rows, err := db.Query(`SELECT question FROM eval_items WHERE workspace_id = ? ORDER BY id`, ws)
	if err != nil {
		t.Fatal(err)
	}
	var qs []string
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			t.Fatal(err)
		}
		qs = append(qs, q)
	}
	rows.Close()
	var items, code, noisy, test, gen, docRepo, packsWithNoise int
	for _, q := range qs {
		p, err := ask.BuildPack(c, db, ws, q)
		if err != nil {
			t.Fatal(err)
		}
		had := false
		for _, it := range p.Items {
			items++
			l := it.Evidence.Locator
			if it.Evidence.Kind != evidence.KindCodeSpan {
				continue
			}
			code++
			switch nf.Evidence(nf.SnapshotSource(l.SnapshotID), l.Path) {
			case "":
				continue
			case filerole.ReasonTest:
				test++
			case filerole.ReasonGenerated:
				gen++
			default:
				docRepo++
			}
			noisy++
			had = true
		}
		if had {
			packsWithNoise++
		}
	}
	t.Logf("%s · ask packs: questions %d · items %d · code items %d · noise %d = %.1f%% of items (test %d · generated %d · doc repo code %d) · packs with noise %d",
		name, len(qs), items, code, noisy, share(noisy, items), test, gen, docRepo, packsWithNoise)
}

func share(a, b int) float64 { return 100 * float64(a) / float64(max(b, 1)) }
