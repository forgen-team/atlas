package narrate

import (
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/llm"
)

// seedAreas: three area candidates (desk · pay · util) with components in
// a front-end and a back-end repository, and calls desk → pay.
func seedAreas(t *testing.T, db *sql.DB) {
	t.Helper()
	exec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('fe', ?, 'git', 'web', '{}'), ('be', ?, 'git', 'api', '{}')`, ws, ws)
	exec(t, db, `INSERT INTO areas (id, workspace_id, name, confirmed) VALUES ('a_desk', ?, 'desk', 0), ('a_pay', ?, 'pay', 0), ('a_util', ?, 'util', 0)`, ws, ws, ws)
	for _, c := range []struct{ id, area, src, name, detail string }{
		{"c_desk", "a_desk", "fe", "views/desk", `{"role":"fe","routes":[{"path":"/reception","framework":"vue-router","file":"x"}],"httpCalls":[{"url":"/visits","file":"x","line":1}]}`},
		{"c_pay", "a_pay", "fe", "views/payment", `{"role":"fe","routes":[{"path":"/payment","framework":"vue-router","file":"x"}]}`},
		{"c_payapi", "a_pay", "be", "src/payments", `{"role":"be","routes":[{"method":"POST","path":"/payments","framework":"nest","file":"x"}],"tables":[{"name":"receipts","file":"x","line":1}]}`},
		{"c_util", "a_util", "fe", "utils/date", `{"role":"fe"}`},
	} {
		exec(t, db, `INSERT INTO components (id, workspace_id, area_id, name, rule, paths_json, source_id, files, detail_json, area_basis)
			VALUES (?, ?, ?, ?, 'dir', json_array(?), ?, 3, ?, 'token')`, c.id, ws, c.area, c.name, "src/"+c.name, c.src, c.detail)
	}
	exec(t, db, `INSERT INTO component_edges (workspace_id, from_id, to_id, kind, certainty, count) VALUES (?, 'c_desk', 'c_payapi', 'http', 'static', 4)`, ws)
}

// The L10 draft names, describes, places and orders the areas; sentences
// without known evidence are dropped, unknown areas and bands are ignored,
// core order is renumbered; the same input sends nothing; nothing is
// written to areas (people confirm in 영역 정하기).
func TestDraftAreas(t *testing.T) {
	db := openDB(t)
	seedAreas(t, db)
	f := newFake(t, func(_ int, system, user string) string {
		if !strings.Contains(system, "business-area candidates") || !strings.Contains(user, "/reception") || !strings.Contains(user, "API 호출 4") {
			t.Errorf("input: %s", user)
		}
		r := strings.NewReplacer("PAY", ref(t, user, `(A\d+) · pay`), "DESK", ref(t, user, `(A\d+) · desk`), "UTIL", ref(t, user, `(A\d+) · util`),
			"TABLE", ref(t, user, `(E\d+) 표: receipts`), "ROUTE", ref(t, user, `(E\d+) 화면·서버 주소: POST`))
		return r.Replace(`{"areas":[
			{"area":"PAY","name":"결제","role":{"text":"배송비를 받고 영수증을 줘요.","refs":["TABLE","ROUTE"]},"band":"core","order":9},
			{"area":"DESK","name":"접수","role":{"text":"온 고객을 확인해요.","refs":["E99"]},"band":"core","order":3},
			{"area":"UTIL","name":"공통 날짜 도구 모음 이름이 너무 길어요","role":{"text":"날짜를 다뤄요.","refs":[]},"band":"base","order":1},
			{"area":"A9","name":"없는 영역","band":"core","order":1}]}`)
	})
	c := client(t, db, f, nil)
	d, err := DraftAreas(ctx, db, c)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]AreaDraftEntry{}
	for _, e := range d.Areas {
		got[e.AreaID] = e
	}
	if len(d.Areas) != 3 || d.Kept != 1 || d.Dropped != 2 || d.Model == "" || d.GeneratedAt == "" {
		t.Fatalf("draft: %+v", d)
	}
	if p := got["a_pay"]; p.Name != "결제" || p.Role != "배송비를 받고 영수증을 줘요." || len(p.Evidence) != 2 || p.Band != graph.BandCore || p.Order != 2 {
		t.Errorf("pay: %+v", p)
	}
	if k := got["a_desk"]; k.Name != "접수" || k.Role != "" || k.Order != 1 {
		t.Errorf("desk (role cites an unknown fact): %+v", k)
	}
	if u := got["a_util"]; u.Name != "" || u.Role != "" || u.Band != graph.BandNone || u.Order != 0 {
		t.Errorf("util (long name, no refs, unknown band): %+v", u)
	}
	if _, err := DraftAreas(ctx, db, c); err != nil || f.count() != 1 {
		t.Fatalf("same input sends nothing: %v calls=%d", err, f.count())
	}
	if n := count(t, db, `SELECT COUNT(*) FROM areas WHERE role != '' OR band != '' OR confirmed = 1`); n != 0 {
		t.Errorf("the draft is not written to areas: %d", n)
	}
	stored, err := LoadAreaDraft(ctx, db)
	if err != nil || stored == nil || stored.Stale || len(stored.Areas) != 3 {
		t.Fatalf("stored: %+v %v", stored, err)
	}
	exec(t, db, `UPDATE components SET name = 'views/reception' WHERE id = 'c_desk'`)
	if stored, err = LoadAreaDraft(ctx, db); err != nil || !stored.Stale {
		t.Errorf("stale after the evidence changed: %+v %v", stored, err)
	}
}

// ref finds the id the input gave (the first group of pattern).
func ref(t *testing.T, user, pattern string) string {
	t.Helper()
	m := regexp.MustCompile(pattern).FindStringSubmatch(user)
	if m == nil {
		t.Fatalf("%s not in the input:\n%s", pattern, user)
	}
	return m[1]
}

func TestDraftAreasRefusals(t *testing.T) {
	db := openDB(t)
	bad := newFake(t, func(int, string, string) string { return `not json` })
	if _, err := DraftAreas(ctx, db, client(t, db, bad, nil)); !errors.Is(err, ErrNoAreas) || bad.count() != 0 {
		t.Fatalf("no areas: %v calls=%d", err, bad.count())
	}
	seedAreas(t, db)
	if _, err := DraftAreas(ctx, db, client(t, db, bad, nil)); !errors.Is(err, errSchema) || bad.count() != 2 {
		t.Fatalf("schema (one retry): %v calls=%d", err, bad.count())
	}
	if d, err := LoadAreaDraft(ctx, db); err != nil || d != nil {
		t.Fatalf("nothing stored: %+v %v", d, err)
	}
	off := client(t, db, bad, func(s *egress.Settings) { s.Points[AreaDraftPoint] = egress.PointSetting{Enabled: false} })
	if _, err := DraftAreas(ctx, db, off); !errors.Is(err, llm.ErrDisabled) {
		t.Fatalf("disabled: %v", err)
	}
}
