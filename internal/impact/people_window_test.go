package impact

import (
	"fmt"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
)

// 기능 페이지의 "알릴 사람"과 영향 결과의 "신경 쓸 사람"은 같은 기준 기간으로 "최근"을 센다.
func TestRecentWindowMatchesFeaturePage(t *testing.T) {
	if want := fmt.Sprintf("%dd", flow.RecentDays); RecentWindow != want || peopleWindows[0] != want {
		t.Fatalf("impact recent window %q (first tried %q), feature page %q", RecentWindow, peopleWindows[0], want)
	}
}

// 바꾸는 파일에 자기 이력이 없으면 "이력에 없음" 대신 그 묶음(컴포넌트)의 기록상 담당을 —
// 기능 페이지가 같은 경우에 보이는 사람과 같은 정의로 — OnRecord 로 표시해 보인다.
func TestChangePeopleFallBackToOwnersOnRecord(t *testing.T) {
	db := fixture(t, "")
	run(t, db, `UPDATE components SET source_id = ?, detail_json = ? WHERE id = 'C_PAY'`, srcBE,
		`{"people":[{"identityId":"ID_dave","displayName":"Dave","share":0.2},{"identityId":"ID_bob","displayName":"Bob","share":0.8}]}`)
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/repo.ts"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.ChangePeople) != 2 {
		t.Fatalf("changePeople = %+v, want the component's two owners on record", g.ChangePeople)
	}
	for i, name := range []string{"Bob", "Dave"} {
		p := g.ChangePeople[i]
		if p.DisplayName != name || !p.OnRecord || p.Commits != 0 {
			t.Errorf("changePeople[%d] = %+v, want %s on record without commits", i, p, name)
		}
	}
	// 바꾸는 파일에 이력이 있으면 그 사람들이고 OnRecord 가 아니다
	g, err = Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.ChangePeople) == 0 || g.ChangePeople[0].OnRecord {
		t.Errorf("changePeople with history = %+v", g.ChangePeople)
	}
}

// "너무 많아 일부만" 은 실제로 잘렸을 때만: 함께 볼 곳(related)이 제 상한 relMax 에 닿은 것은
// 영향 결과를 자른 것이 아니다.
func TestRelatedCapDoesNotTruncate(t *testing.T) {
	db := fixture(t, "")
	for i := int64(0); i < relMax+5; i++ {
		id := 2000 + i
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAP_SRC_BE', ?, 'ts', 5, 'hx')`, id, fmt.Sprintf("src/orders/o%d.ts", i))
		run(t, db, `INSERT INTO edges (snapshot_group, from_file, to_file, kind, certainty) VALUES ('g', ?, ?, 'import', 'static')`, fileRoutes, id)
	}
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Related) != relMax {
		t.Fatalf("related = %d, want the cap %d", len(g.Related), relMax)
	}
	if g.Truncated {
		t.Errorf("truncated with %d nodes (cap %d): only the related side list was capped", len(g.Nodes), MaxNodes)
	}
}
