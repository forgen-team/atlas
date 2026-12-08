package httpapi

import (
	"context"
	"database/sql"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/flow/flowtest"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// 제품 지도 성능(QA-21): 운영 작업 공간 크기(영역 22개 · 영역 없는 컴포넌트 149개 이상 ·
// 파일 1945개짜리 crm · 저장소 4개)를 실제 수집·추출·묶기로 만든 뒤 읽는다.
// 고치기 전에는 화면 파일과 그 부모 화면마다 route 전체를 정렬해 2초가 넘었다(같은 기계 30ms 안팎).

// productMapBound is loose on purpose: the slow path took seconds.
const productMapBound = time.Second

// synthWorkspace collects the synthetic repositories into a migrated
// workspace database, groups them and gives each views/<domain> folder an area.
func synthWorkspace(tb testing.TB) *sql.DB {
	tb.Helper()
	ctx := context.Background()
	root := tb.TempDir()
	repos, err := flowtest.WriteSynth(filepath.Join(root, "repos"), flowtest.SynthProd)
	if err != nil {
		tb.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "ws.db"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		tb.Fatal(err)
	}
	db := st.DB()
	names := make([]string, 0, len(repos))
	for name := range repos {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		dir := repos[name]
		for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "x"}} {
			if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
				tb.Fatalf("git %v: %v %s", args, err, out)
			}
		}
		src, _, err := git.Register(ctx, db, "ws", dir)
		if err != nil {
			tb.Fatal(err)
		}
		res, err := snapshot.Take(ctx, db, src.ID)
		if err != nil {
			tb.Fatal(err)
		}
		if _, err := extract.Run(ctx, db, res.SnapshotID); err != nil {
			tb.Fatal(err)
		}
	}
	if _, err := graph.Run(ctx, db, "ws", time.Now()); err != nil {
		tb.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO areas (id, workspace_id, name, confirmed, band) SELECT 'A_' || substr(name, 7), 'ws', substr(name, 7), 1, 'core'
			FROM components WHERE name LIKE 'views/%'`,
		`UPDATE components SET area_id = 'A_' || substr(name, 7), area_basis = 'pin' WHERE name LIKE 'views/%'`,
	} {
		if _, err := db.Exec(q); err != nil {
			tb.Fatal(err)
		}
	}
	return db
}

func TestProductMapLargeWorkspace(t *testing.T) {
	if testing.Short() {
		t.Skip("collects 2000 files")
	}
	db := synthWorkspace(t)
	ctx := context.Background()
	var crmFiles int
	if err := db.QueryRow(`SELECT COUNT(*) FROM files f JOIN snapshots s ON s.id = f.snapshot_id JOIN sources src ON src.id = s.source_id
		WHERE src.name = 'crm'`).Scan(&crmFiles); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	v, err := productMap(ctx, db) // builds the flow index
	if err != nil {
		t.Fatal(err)
	}
	first := time.Since(start)
	if crmFiles != 1945 || len(v.Areas) != len(flowtest.SynthDomains) || len(v.Unassigned) < flowtest.SynthShared || len(v.Journeys) != len(flowtest.SynthDomains) {
		t.Fatalf("size: crm files %d, areas %d, unassigned %d, areas with journeys %d", crmFiles, len(v.Areas), len(v.Unassigned), len(v.Journeys))
	}
	for id, j := range v.Journeys {
		if j.Total == 0 || len(j.Top) == 0 || len(j.Top) > productJourneyMax {
			t.Fatalf("journeys of %s: %+v", id, j)
		}
	}
	runs := make([]time.Duration, 5)
	for i := range runs {
		start := time.Now()
		if _, err := productMap(ctx, db); err != nil {
			t.Fatal(err)
		}
		runs[i] = time.Since(start)
	}
	slices.Sort(runs)
	median := runs[len(runs)/2]
	t.Logf("product map: first %v, median of %d %v (crm files %d, areas %d, unassigned %d)", first, len(runs), median, crmFiles, len(v.Areas), len(v.Unassigned))
	if median > productMapBound {
		t.Fatalf("product map median %v > %v", median, productMapBound)
	}
}

func BenchmarkProductMap(b *testing.B) {
	db := synthWorkspace(b)
	ctx := context.Background()
	if _, err := productMap(ctx, db); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		if _, err := productMap(ctx, db); err != nil {
			b.Fatal(err)
		}
	}
}
