package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/codeview"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/flow/flowtest"
	"github.com/forgen-team/atlas/internal/fullcopy"
	"github.com/forgen-team/atlas/internal/graph"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/impact"
)

func cardIDs(list []graph.CardRef) []string {
	out := []string{}
	for _, c := range list {
		out = append(out, c.ID)
	}
	return out
}

func TestCodeViewsAndResume(t *testing.T) {
	m := todayManager(t)
	ws := todayWorkspace(t, m, "Orbit 주문")
	dbExec(t, ws, `UPDATE sources SET last_ok_at = ? WHERE id = ?`, id.Now(), addGit(t, ws))
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	base := "/v1/workspaces/" + ws.ID
	for _, body := range []string{
		`{"kind":"component","id":"C1","name":"orbit-api/payment"}`,
		`{"kind":"file","id":"orbit-api:src/a.ts#calc","name":"a.ts#calc"}`,
		`{"kind":"area","id":"A1","name":"결제 영역"}`,
		`{"kind":"entry","id":"route:orbit-api:POST /v1/payments","name":"POST /v1/payments"}`,
		`{"kind":"component","id":"C1","name":"orbit-api/payment"}`, // the same target again: only its time moves
	} {
		if code := send(t, h, "POST", base+"/code/views", body, nil); code != http.StatusNoContent {
			t.Fatalf("record %s: %d", body, code)
		}
		time.Sleep(2 * time.Millisecond)
	}
	for _, bad := range []string{`{"kind":"change","id":"r1","name":"x"}`, `{"kind":"file","id":"","name":"x"}`, `nope`} {
		if code := send(t, h, "POST", base+"/code/views", bad, nil); code != http.StatusBadRequest {
			t.Fatalf("bad %s: %d", bad, code)
		}
	}
	list, _ := getCards(t, h, "/v1/today-cards?detail=1&ws="+ws.ID)
	resume := list[len(list)-2] // the last is 규칙 바뀜
	if resume.ID != "resume" || len(resume.Rows) != 3 {
		t.Fatalf("resume %+v", resume)
	}
	want := []struct{ title, href, repo string }{
		{"payment", "/map/component/C1", "orbit-api"}, // a code path reads as its name, the repository in the meta
		{"POST /v1/payments", "/map/entry/route:orbit-api:POST%20%2Fv1%2Fpayments", ""},
		{"결제 영역", "/map/area/A1", ""},
	}
	for i, w := range want {
		r := resume.Rows[i]
		if r.Title != w.title || r.Href != w.href || !strings.HasPrefix(r.Meta, "코드 · ") || !strings.HasSuffix(r.Meta, " 봄") || strings.Contains(r.Meta, "orbit-api") != (w.repo != "") {
			t.Fatalf("row %d = %+v, want %+v", i, r, w)
		}
	}
}

func TestResumeCodeRowsWitems(t *testing.T) {
	m := todayManager(t)
	ws := todayWorkspace(t, m, "Orbit 주문")
	dbExec(t, ws, `INSERT INTO settings (key, value) VALUES (?, 'sha')`, fullcopy.KeySHA256)
	if err := codeview.Record(context.Background(), ws.DB(), "file", "orbit-api:src/a.ts", "a.ts", time.Now()); err != nil {
		t.Fatal(err)
	}
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m, App: http.NotFoundHandler(), Setup: &fakeSetup{reported: true, planned: 1},
		Mode: map[string]any{"mode": "witems", "readOnly": true}})
	list, _ := getCards(t, h, "/v1/today-cards?detail=1&ws="+ws.ID)
	for _, c := range list {
		if c.ID == "resume" && len(c.Rows) == 1 && c.Rows[0].Href == "/apps/atlas/map/file/orbit-api:src%2Fa.ts" {
			return
		}
	}
	t.Fatalf("W resume code row missing: %+v", list)
}

func TestAreaCardsAPI(t *testing.T) {
	h, db, base, _ := journeyServer(t)
	// a term card naming an API-component, a system card and an archived card stay out or in by kind
	for _, q := range []string{
		`INSERT INTO cards (id, workspace_id, kind, title, body_json, grade, status, origin, snapshot_group, created_at, updated_at)
			VALUES ('K_TERM', 'WS', 'term', '환불', '{"component":{"id":"C_WEB"}}', 'code', 'confirmed', 'extracted', 'g', '2026-11-26T00:00:00Z', '2026-11-26T00:00:00Z')`,
		`INSERT INTO cards (id, workspace_id, kind, title, area_id, body_json, grade, status, origin, snapshot_group, created_at, updated_at)
			VALUES ('K_SYS', 'WS', 'system', 'orbit-api', 'A_PAY', '{}', 'code', 'unreviewed', 'extracted', 'g', '2026-11-26T00:00:00Z', '2026-11-26T00:00:00Z')`,
		`INSERT INTO cards (id, workspace_id, kind, title, area_id, body_json, grade, status, origin, snapshot_group, created_at, updated_at)
			VALUES ('K_RISK', 'WS', 'risk', '결제 중복', 'A_PAY', '{}', 'code', 'unreviewed', 'human', 'g', '2026-11-26T00:00:00Z', '2026-11-26T00:00:00Z')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	var out struct{ Cards []graph.CardRef }
	if code := send(t, h, "GET", base+"/areas/A_PAY/cards", "", &out); code != http.StatusOK {
		t.Fatalf("area cards: %d", code)
	}
	// confirmed first (K_CAP via the area flow, K_TERM by component), then unreviewed by title
	if got := cardIDs(out.Cards); !slices.Equal(got, []string{flowtest.CardCap, "K_TERM", flowtest.CardComp, "K_RISK"}) {
		t.Fatalf("area cards = %v", got)
	}
	if code := send(t, h, "GET", base+"/areas/nope/cards", "", nil); code != http.StatusNotFound {
		t.Fatalf("unknown area: %d", code)
	}
}

func TestCallersAPI(t *testing.T) {
	h, _, base, _ := journeyServer(t)
	get := func(target string) extract.Callers {
		t.Helper()
		var out extract.Callers
		if code := send(t, h, "GET", base+"/callers?target="+url.QueryEscape(target), "", &out); code != http.StatusOK {
			t.Fatalf("callers %s: %d", target, code)
		}
		return out
	}
	sym := get(flowtest.API + ":" + flowtest.ServiceFile + "#PaymentService.create")
	if !sym.Found || len(sym.Callers) != 1 || sym.Callers[0].Target != flowtest.API+":src/payment/routes.ts#paymentRoutes" ||
		sym.Callers[0].Kinds[0] != "call_resolved" || sym.Callers[0].Line != 3 {
		t.Fatalf("symbol callers %+v", sym)
	}
	file := get(flowtest.API + ":src/payment/routes.ts")
	if len(file.Callers) != 1 || file.Callers[0].Target != flowtest.Web+":src/api/payment.ts" || file.Callers[0].Kinds[0] != "http" || file.Callers[0].Count != 2 {
		t.Fatalf("file callers %+v", file)
	}
	// calls inside the screen file (onPay → onLoad) are not callers of the file
	if screen := get(flowtest.ScreenKey); !screen.Found || len(screen.Callers) != 0 {
		t.Fatalf("screen callers %+v", screen)
	}
	if missing := get("orbit-api:nope.ts"); missing.Found || len(missing.Callers) != 0 {
		t.Fatalf("missing %+v", missing)
	}
}

func TestEntryAPI(t *testing.T) {
	h, _, base, _ := journeyServer(t)
	type entryBody struct {
		Entry flow.EntryInfo
		Cards []graph.CardRef
	}
	var route entryBody
	if code := send(t, h, "GET", base+"/flow/entry?route="+url.QueryEscape(flowtest.PostRoute), "", &route); code != http.StatusOK {
		t.Fatalf("route entry: %d", code)
	}
	e := route.Entry
	if e.Kind != "route" || e.Label != "POST /v1/payments" || e.FileKey != flowtest.API+":src/payment/routes.ts" || e.Handler != "paymentRoutes" ||
		e.Component == nil || e.Component.ID != "C_API" || e.Area == nil || e.Area.Name != "결제" || e.Calls != 1 {
		t.Fatalf("route entry %+v", e)
	}
	if got := cardIDs(route.Cards); !slices.Equal(got, []string{flowtest.CardCap}) {
		t.Fatalf("route cards %v", got)
	}
	var screen entryBody
	send(t, h, "GET", base+"/flow/entry?file="+url.QueryEscape(flowtest.ScreenKey), "", &screen)
	if !screen.Entry.Screen || screen.Entry.Label != "PaymentPage.vue" || !slices.Contains(cardIDs(screen.Cards), flowtest.CardCap) {
		t.Fatalf("screen entry %+v %v", screen.Entry, cardIDs(screen.Cards))
	}
	if code := send(t, h, "GET", base+"/flow/entry", "", nil); code != http.StatusBadRequest {
		t.Fatalf("no input: %d", code)
	}
	if code := send(t, h, "GET", base+"/flow/entry?route="+url.QueryEscape(flowtest.API+":DELETE /nope"), "", nil); code != http.StatusNotFound {
		t.Fatalf("unknown route: %d", code)
	}
}

// QA-08: an area people make after the map was built (공통 기반 표시) opens on
// the flow and rule reads at once — the flow index sees people's area edits.
func TestAreaMadeAfterIndexOpens(t *testing.T) {
	h, _, base, _ := journeyServer(t)
	if code := send(t, h, "GET", base+"/flow/areas/A_PAY", "", nil); code != http.StatusOK {
		t.Fatalf("warm the index: %d", code)
	}
	var made graph.Area
	if code := send(t, h, "POST", base+"/areas", `{"name":"공통 기반"}`, &made); code != http.StatusCreated {
		t.Fatalf("create area: %d", code)
	}
	if code := send(t, h, "PATCH", base+"/areas/"+made.ID, `{"band":"foundation"}`, nil); code != http.StatusOK {
		t.Fatalf("band: %d", code)
	}
	if code := send(t, h, "PUT", base+"/components/C_WEB/area", `{"areaId":"`+made.ID+`"}`, nil); code != http.StatusOK {
		t.Fatalf("pin: %d", code)
	}
	var af flow.AreaFlow
	if code := send(t, h, "GET", base+"/flow/areas/"+made.ID, "", &af); code != http.StatusOK {
		t.Fatalf("flow of the new area: %d", code)
	}
	if af.Area.Name != "공통 기반" || af.Area.Band != graph.BandFoundation || af.Area.Components != 1 {
		t.Fatalf("new area %+v", af.Area)
	}
	if code := send(t, h, "GET", base+"/areas/"+made.ID+"/cards", "", nil); code != http.StatusOK {
		t.Fatalf("cards of the new area: %d", code)
	}
	// the pin moved C_WEB out of 결제 on the old area's flow too
	if code := send(t, h, "GET", base+"/flow/areas/A_PAY", "", &af); code != http.StatusOK || af.Area.Components != 1 {
		t.Fatalf("old area after the pin: %d %+v", code, af.Area)
	}
}

// 이어 보기: a "repo:path" title reads as its name in every row kind (대화,
// 영향 분석, 코드), the repository moves to the meta; stored records stay.
func TestResumeRowsShortenCodePaths(t *testing.T) {
	m := todayManager(t)
	ws := todayWorkspace(t, m, "Orbit 주문")
	dbExec(t, ws, `UPDATE sources SET last_ok_at = ? WHERE id = ?`, id.Now(), addGit(t, ws))
	dbExec(t, ws, `INSERT INTO ask_threads (id, workspace_id, title, created_at) VALUES ('t1', ?, 'demo-app:src/orders/cart.ts', ?)`, ws.ID, id.Now())
	if _, err := impact.Create(context.Background(), ws.DB(), ws.ID, impact.Input{Kind: impact.KindSymbols, Targets: []string{"demo-app:src/patients/services/index.ts"}}); err != nil {
		t.Fatal(err)
	}
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	list, _ := getCards(t, h, "/v1/today-cards?detail=1&ws="+ws.ID)
	var resume *TodayCard
	for i := range list {
		if list[i].ID == "resume" {
			resume = &list[i]
		}
	}
	if resume == nil || len(resume.Rows) != 2 {
		t.Fatalf("resume %+v", resume)
	}
	for i, w := range []struct{ title, meta string }{{"orders › cart.ts", "대화 · demo-app"}, {"patients › services", "영향 분석 · "}} {
		r := resume.Rows[i]
		if r.Title != w.title || !strings.HasPrefix(r.Meta, w.meta) || !strings.Contains(r.Meta, "demo-app") {
			t.Errorf("row %d = %+v, want %q meta %q… with the repository", i, r, w.title, w.meta)
		}
	}
	var label string
	if err := ws.DB().QueryRow(`SELECT title FROM ask_threads WHERE id = 't1'`).Scan(&label); err != nil {
		t.Fatal(err)
	}
	if label != "demo-app:src/orders/cart.ts" {
		t.Errorf("stored title changed: %q", label)
	}
}
