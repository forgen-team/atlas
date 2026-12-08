package graph_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/graph"
)

// 영역 정하기의 쓰기(재설계 §8-5·§8-7): 역할·띠·순서는 고치는 즉시 영역을 확정하고
// graph 재실행에도 남는다. 핵심 흐름 줄(결정 18)은 한 번에 저장된다.
func TestAreaRoleBandOrder(t *testing.T) {
	f := newFixture(t)
	f.run()
	ctx := context.Background()
	var pay string
	if err := f.db.QueryRow(`SELECT id FROM areas WHERE name = 'payment'`).Scan(&pay); err != nil {
		t.Fatal(err)
	}
	a, err := graph.UpdateArea(ctx, f.db, pay, graph.AreaEdit{Role: ptr("  배송비를 받고 영수증을 줘요 "), Band: ptr(graph.BandCore), Order: ptr(2)})
	if err != nil || a.Role != "배송비를 받고 영수증을 줘요" || a.Band != graph.BandCore || a.Order != 2 || !a.Confirmed || a.Name != "payment" {
		t.Fatalf("edit: %+v %v", a, err)
	}
	for _, bad := range []graph.AreaEdit{{Band: ptr("spine")}, {Order: ptr(-1)}, {Order: ptr(100)},
		{Role: ptr("가나다라마바사아자차카타파하가나다라마바사아자차카타파하가나다라마바사아자차카타파하가나다라마바사아자차카타파하가나다라마바사아자차카타파하가나다라마바사아자차카타파하")}} {
		if _, err := graph.UpdateArea(ctx, f.db, pay, bad); !errors.Is(err, graph.ErrBadAreaField) {
			t.Errorf("%+v: want ErrBadAreaField, got %v", bad, err)
		}
	}
	f.run()
	equal(t, "kept after rerun", f.rows(`SELECT name, role, band, ord, confirmed FROM areas WHERE id = ?`, pay),
		"payment | 배송비를 받고 영수증을 줘요 | core | 2 | 1")

	desk, err := graph.CreateArea(ctx, f.db, "ws", "접수")
	must(t, err)
	base, err := graph.CreateArea(ctx, f.db, "ws", "공통")
	must(t, err)
	must(t, setBand(ctx, f, base.ID, graph.BandFoundation))
	areas, err := graph.SetFlow(ctx, f.db, graph.Flow{Core: []string{desk.ID, pay}})
	must(t, err)
	got := map[string]graph.Area{}
	for _, a := range areas {
		got[a.ID] = a
	}
	if got[desk.ID].Band != graph.BandCore || got[desk.ID].Order != 1 || got[pay].Order != 2 || got[base.ID].Band != graph.BandFoundation {
		t.Fatalf("flow: %+v", got)
	}
	// 코드 이름 지도(group=area)의 묶음도 띠를 싣는다 — 대상 화면 배지가 공통 기반을 업무 영역이라 부르지 않게(QA-08).
	m, err := graph.Map(ctx, f.db, "area")
	must(t, err)
	bands := map[string]string{}
	for _, g := range m.Groups {
		bands[g.Key] = g.Band
	}
	if bands[base.ID] != graph.BandFoundation || bands[desk.ID] != graph.BandCore {
		t.Fatalf("map group band: %v", bands)
	}
	// 다시 정하면 빠진 영역은 띠가 비고(공통 기반은 그대로), 돕는 일은 순서가 없다.
	_, err = graph.SetFlow(ctx, f.db, graph.Flow{Core: []string{pay}, Support: []string{desk.ID}})
	must(t, err)
	equal(t, "re-flow", f.rows(`SELECT name, band, ord FROM areas WHERE band != '' ORDER BY name`),
		"payment | core | 1", "공통 | foundation | 0", "접수 | support | 0")
	for _, bad := range []graph.Flow{{Core: []string{pay, pay}}, {Core: []string{pay}, Support: []string{pay}}} {
		if _, err := graph.SetFlow(ctx, f.db, bad); !errors.Is(err, graph.ErrBadFlow) {
			t.Errorf("%+v: want ErrBadFlow, got %v", bad, err)
		}
	}
	if _, err := graph.SetFlow(ctx, f.db, graph.Flow{Core: []string{"nope"}}); !errors.Is(err, graph.ErrAreaNotFound) {
		t.Errorf("unknown area: %v", err)
	}
}

func setBand(ctx context.Context, f *fixture, id, band string) error {
	_, err := graph.UpdateArea(ctx, f.db, id, graph.AreaEdit{Band: &band})
	return err
}

// 정책 카드는 근거 코드 경로 → 가장 구체적인 컴포넌트 → 그 영역을 얻는다(§10-5).
// 경로로 못 이으면 본문의 컴포넌트, 사람이 만든 카드는 그대로, 사라진 영역은 비운다.
func TestLinkRuleAreas(t *testing.T) {
	f := newFixture(t)
	f.run()
	var pay, payComp string
	if err := f.db.QueryRow(`SELECT id FROM areas WHERE name = 'payment'`).Scan(&pay); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow(`SELECT id FROM components WHERE name = 'views/payment'`).Scan(&payComp); err != nil {
		t.Fatal(err)
	}
	insertRule(t, f, "k_path", "extracted", `{}`, "src/views/payment/format.ts")
	insertRule(t, f, "k_body", "extracted", `{"component":{"id":"`+payComp+`"}}`, "src/nowhere.ts")
	insertRule(t, f, "k_human", "human", `{"component":{"id":"`+payComp+`"}}`, "src/views/payment/format.ts")
	insertRule(t, f, "k_none", "extracted", `{}`, "src/nowhere.ts")
	if _, err := f.db.Exec(`UPDATE cards SET area_id = 'area_gone' WHERE id = 'k_none'`); err != nil {
		t.Fatal(err)
	}
	res := f.run()
	if res.RuleAreas.Linked != 2 || res.RuleAreas.Changed != 2 || res.RuleAreas.Cleared != 1 {
		t.Errorf("result: %+v", res.RuleAreas)
	}
	equal(t, "card areas", f.rows(`SELECT id, COALESCE(area_id, '-') FROM cards WHERE kind = 'policy' ORDER BY id`),
		"k_body | "+pay, "k_human | -", "k_none | -", "k_path | "+pay)
	again, err := cards.LinkAreas(context.Background(), f.db)
	if err != nil || again.Changed != 0 || again.Linked != 2 {
		t.Errorf("idempotent: %+v %v", again, err)
	}
}

func insertRule(t *testing.T, f *fixture, id, origin, body, path string) {
	t.Helper()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO cards (id, workspace_id, kind, title, body_json, grade, status, origin, snapshot_group, created_at, updated_at)
			VALUES (?, 'ws', 'policy', ?, ?, 'code', 'unreviewed', ?, '', 'now', 'now')`, []any{id, id, body, origin}},
		{`INSERT INTO claims (id, card_id, ord, text, grade, status) VALUES (?, ?, 0, '규칙', 'code', 'unreviewed')`, []any{id + "_c", id}},
		{`INSERT INTO evidence (id, workspace_id, kind, source_id, locator_json, quote, content_version, derived_from, captured_at)
			VALUES (?, 'ws', 'code_span', ?, json_object('path', ?), 'x', 'v', 'static', 'now')`, []any{id + "_e", f.feID, path}},
		{`INSERT INTO claim_evidence (claim_id, evidence_id, verify_json) VALUES (?, ?, '{}')`, []any{id + "_c", id + "_e"}},
	} {
		if _, err := f.db.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
}

// 한 영역씩 핵심 흐름에 넣어도 SetFlow 와 같은 상한(10)을 지킨다 — 넘으면 ErrBadFlow, 이미 핵심인 영역을 다시 핵심으로 두는 것은 된다.
func TestAreaEditCoreCap(t *testing.T) {
	f := newFixture(t)
	f.run()
	ctx := context.Background()
	var ids []string
	for i := range 11 {
		a, err := graph.CreateArea(ctx, f.db, "ws", fmt.Sprintf("흐름 %02d", i))
		must(t, err)
		ids = append(ids, a.ID)
	}
	for _, id := range ids[:10] {
		must(t, setBand(ctx, f, id, graph.BandCore))
	}
	if err := setBand(ctx, f, ids[10], graph.BandCore); !errors.Is(err, graph.ErrBadFlow) {
		t.Fatalf("11th core: want ErrBadFlow, got %v", err)
	}
	must(t, setBand(ctx, f, ids[0], graph.BandCore))
	must(t, setBand(ctx, f, ids[10], graph.BandSupport))
	equal(t, "core count", f.rows(`SELECT COUNT(*) FROM areas WHERE band = 'core'`), "10")
}
