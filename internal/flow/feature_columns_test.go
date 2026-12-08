package flow

import (
	"slices"
	"testing"
)

func TestQueryColumns(t *testing.T) {
	cols := []string{"pk", "id", "주문번호", "상태", "메모", "deleted_at", "updated_at"}
	cases := []struct {
		name, body, op    string
		reads, writes     []string
		readAll, writeAll bool
	}{
		{name: "select where", op: "select", body: `const o = await this.db
      .selectFrom('주문')
      .select('pk')
      .where("주문번호", '=', no)
      .where('deleted_at', 'is', null)
      .executeTakeFirst();`, reads: []string{"pk", "주문번호", "deleted_at"}},
		{name: "update set", op: "update", body: `await db.updateTable('주문').set({ 상태: 'done', updated_at: new Date() }).where('pk', '=', pk).execute();`,
			reads: []string{"pk"}, writes: []string{"상태", "updated_at"}},
		{name: "set variable", op: "update", body: `await db.updateTable('주문').set(data).where('id', '=', id).execute();`,
			reads: []string{"id"}, writeAll: true},
		{name: "insert shorthand", op: "insert", body: "await db.insertInto('주문').values({ 주문번호, 메모: memo }).execute();",
			writes: []string{"주문번호", "메모"}},
		{name: "join qualified only", op: "select", body: `db.selectFrom('출고 as s').innerJoin('주문 as o', 'o.pk', 's.주문_pk').select(['o.상태', 's.메모'])`,
			reads: []string{"pk", "상태"}},
		{name: "select all", op: "select", body: `db.selectFrom('주문').selectAll().execute()`, readAll: true},
		{name: "not found", op: "select", body: `orders.find()`, readAll: true},
	}
	for _, c := range cases {
		u := queryColumns(c.body, "주문", c.op, cols)
		if !slices.Equal(u.reads, c.reads) && !(len(u.reads) == 0 && len(c.reads) == 0) {
			t.Errorf("%s: reads %v, want %v", c.name, u.reads, c.reads)
		}
		if !slices.Equal(u.writes, c.writes) && !(len(u.writes) == 0 && len(c.writes) == 0) {
			t.Errorf("%s: writes %v, want %v", c.name, u.writes, c.writes)
		}
		if u.readAll != c.readAll || u.writeAll != c.writeAll {
			t.Errorf("%s: all %v/%v, want %v/%v", c.name, u.readAll, u.writeAll, c.readAll, c.writeAll)
		}
	}
}

func TestBlocked(t *testing.T) {
	for _, c := range []struct{ in, feature, want string }{
		{"차단된 주문입니다.", "출고", "차단된 주문이면 출고가 막혀요"},
		{"주문 출고: 이미 출고된 주문입니다", "출고 취소", "이미 출고된 주문이면 출고 취소가 막혀요"},
		{"권한이 없습니다.", "주문", "권한이 없으면 주문이 막혀요"},
		{"출고 대상이 아닙니다", "출고", "출고 대상이 아니면 출고가 막혀요"},
		{"주문과 고객이 일치하지 않습니다.", "출고", "주문과 고객이 일치하지 않으면 출고가 막혀요"},
		{"출고 전에 주소를 확인해 주세요", "출고", "출고 전에 주소를 확인해 주세요"},
	} {
		if got, _ := Blocked(c.in, c.feature); got != c.want {
			t.Errorf("Blocked(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestLinkOf(t *testing.T) {
	use := func(k string, u colUse) *usage {
		return &usage{tables: map[string]*colUse{k: &u}, names: map[string]string{k: "주문"}, order: []string{k},
			byRt: map[string]map[string]bool{k: {"be:POST /x": true}}}
	}
	other := Feature{ID: "ship", Name: "출고", Main: "be:POST /x", Routes: []FeatureRoute{{Key: "be:POST /x", Label: "POST /x"}},
		Journeys: []FeatureJourney{{Name: "출고 등록", Routes: []string{"be:POST /x"}}}}
	readsNo := use("k", colUse{read: true, reads: []string{"주문번호", "deleted_at"}})
	// 내가 읽는 칸을 쓰는 기능 → 바로 영향(그 칸)
	l, direct, ok := linkOf(other, readsNo, use("k", colUse{write: true, writes: []string{"주문번호"}}))
	if !ok || !direct || l.Op != "write" || !slices.Equal(l.Columns, []string{"주문번호"}) || l.Screen != "출고 등록" || l.API != "POST /x" {
		t.Errorf("writer of read column: %+v direct=%v ok=%v", l, direct, ok)
	}
	// 다른 칸만 쓰면 바로 영향이 아니다 → 같은 표를 읽는 쪽으로
	if _, direct, ok := linkOf(other, readsNo, use("k", colUse{read: true, write: true, writes: []string{"메모"}})); !ok || direct {
		t.Errorf("writer of another column: direct=%v ok=%v", direct, ok)
	}
	// 둘 다 읽기만 → 접는 쪽
	if l, direct, ok := linkOf(other, readsNo, use("k", colUse{read: true, reads: []string{"주문번호"}})); !ok || direct || l.Op != "read" {
		t.Errorf("reader: %+v direct=%v", l, direct)
	}
	// 무엇을 쓰는지 모르면(set(변수)) 표 단위로 바로 영향
	if l, direct, _ := linkOf(other, readsNo, use("k", colUse{write: true, writeAll: true})); !direct || len(l.Columns) != 0 {
		t.Errorf("unknown writer: %+v direct=%v", l, direct)
	}
	// 같은 표가 없으면 이어지지 않는다
	if _, _, ok := linkOf(other, readsNo, use("other", colUse{read: true})); ok {
		t.Error("no shared table should not link")
	}
}

func TestBusinessName(t *testing.T) {
	named := FeatureJourney{Name: "출고 등록", Named: true, Routes: []string{"be:POST /ship"}}
	titled := FeatureJourney{Name: "onSubmit", Screen: "주문 확인", Routes: []string{"be:POST /check"}}
	bare := FeatureJourney{Name: "handleBlur", File: "fe:src/OrderForm.vue", Routes: []string{"be:POST /blur"}}
	for _, c := range []struct {
		j          FeatureJourney
		name, code string
	}{{named, "출고 등록", ""}, {titled, "주문 확인", "onSubmit"}, {bare, "", "handleBlur"}} {
		if n, code := businessName(c.j); n != c.name || code != c.code {
			t.Errorf("businessName(%q) = %q, %q; want %q, %q", c.j.Name, n, code, c.name, c.code)
		}
	}
	got := screenNames(Feature{Journeys: []FeatureJourney{named, titled, bare}})
	if got["be:POST /ship"] != "출고 등록" || got["be:POST /check"] != "주문 확인" || got["be:POST /blur"] != "" {
		t.Errorf("screenNames = %v", got)
	}
}
