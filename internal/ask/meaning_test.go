package ask

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/forgen-team/atlas/internal/embed"
)

// A banner whose code says "holiday" where the question says 연휴: no word
// of the question is in the code.
var holidayFiles = fstest.MapFS{
	"src/holiday/prepBanner.ts": {Data: []byte(`export function holidayPrepBanner(today: Date, days: Date[]) {
  const first = days[0]
  if (!first) return null
  return { show: today < first, cardTitle: 'schedule' }
}
`)},
	"src/patient/list.ts": {Data: []byte(`export function listPatients(rows: string[]) {
  return rows.slice(0, 20)
}
`)},
}

func withNearest(t *testing.T, f func(ctx context.Context, db *sql.DB, question string, k int) ([]int64, error)) {
	t.Helper()
	old := nearestSymbols
	nearestSymbols = f
	t.Cleanup(func() { nearestSymbols = old })
}

func symbolID(t *testing.T, d *sql.DB, name string) int64 {
	t.Helper()
	var id int64
	if err := d.QueryRow(`SELECT id FROM symbols WHERE name = ?`, name).Scan(&id); err != nil {
		t.Fatalf("symbol %s: %v", name, err)
	}
	return id
}

func meaningPaths(t *testing.T, p Pack) []string {
	t.Helper()
	var out []string
	for _, it := range p.Items {
		if it.Source == SourceMeaning {
			out = append(out, it.Evidence.Locator.Path)
		}
	}
	return out
}

// The piece nearest by meaning joins the pack though the question shares no
// word with it.
func TestPackTakesNearestByMeaning(t *testing.T) {
	d, _ := repoWorkspace(t, holidayFiles)
	id := symbolID(t, d, "holidayPrepBanner")
	withNearest(t, func(context.Context, *sql.DB, string, int) ([]int64, error) { return []int64{id}, nil })
	p, err := BuildPack(ctx, d, ws, "연휴 앞두고 뜨는 안내 카드는 언제 보여?")
	if err != nil {
		t.Fatal(err)
	}
	if got := meaningPaths(t, p); len(got) != 1 || got[0] != "src/holiday/prepBanner.ts" {
		t.Fatalf("meaning items %v, want the banner", got)
	}
}

// No embeddings server: the question goes on without the source.
func TestPackWithoutEmbeddings(t *testing.T) {
	d, _ := repoWorkspace(t, holidayFiles)
	withNearest(t, func(context.Context, *sql.DB, string, int) ([]int64, error) { return nil, embed.ErrUnavailable })
	p, err := BuildPack(ctx, d, ws, "연휴 앞두고 뜨는 안내 카드는 언제 보여?")
	if err != nil {
		t.Fatal(err)
	}
	if got := meaningPaths(t, p); len(got) != 0 {
		t.Fatalf("meaning items without a server: %v", got)
	}
}

// An impact question takes its hints in the impact analysis, not the pack.
func TestImpactPackTakesNoMeaning(t *testing.T) {
	d, _ := repoWorkspace(t, holidayFiles)
	id := symbolID(t, d, "holidayPrepBanner")
	called := false
	withNearest(t, func(context.Context, *sql.DB, string, int) ([]int64, error) { called = true; return []int64{id}, nil })
	p, err := buildPack(ctx, d, ws, "연휴 안내 카드를 바꾸면 어디가 영향을 받아?", true, impactValueItems, nil)
	if err != nil {
		t.Fatal(err)
	}
	if called || len(meaningPaths(t, p)) != 0 {
		t.Fatalf("impact pack asked for meaning (called=%v): %v", called, meaningPaths(t, p))
	}
}

// Each file's nearest piece comes before a second piece of any file.
func TestMeaningFileFirst(t *testing.T) {
	item := func(path string) Item {
		var it Item
		it.Evidence.Locator.Path = path
		return it
	}
	got := fileFirst([]Item{item("a.vue"), item("a.vue"), item("a.vue"), item("b.ts"), item("c.ts")})
	var paths []string
	for _, it := range got {
		paths = append(paths, it.Evidence.Locator.Path)
	}
	want := []string{"a.vue", "b.ts", "c.ts", "a.vue", "a.vue"}
	if strings.Join(paths, " ") != strings.Join(want, " ") {
		t.Fatalf("order %v, want %v", paths, want)
	}
	for i := 1; i < len(got); i++ {
		if got[i].Score >= got[i-1].Score {
			t.Fatalf("scores not descending: %d then %d", got[i-1].Score, got[i].Score)
		}
	}
}
