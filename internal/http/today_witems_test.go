//go:build witems

package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/fullcopy"
)

// TestTodayWitems: the Witems app's first-use steps (today_witems.go) and its read-only cards.
func TestTodayWitems(t *testing.T) {
	m := todayManager(t)
	setup := &fakeSetup{}
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m, Setup: setup, App: http.NotFoundHandler(),
		Mode: map[string]any{"mode": "witems", "readOnly": true}})
	get := func(target string) []TodayCard {
		t.Helper()
		var out []TodayCard
		req := target
		if code := send(t, h, "GET", req, "", &out); code != http.StatusOK {
			t.Fatalf("GET %s: %d", target, code)
		}
		return out
	}
	steps := []struct {
		reported bool
		planned  int
		title    string
		href     string
	}{{false, 0, "맥 연결", "/apps/atlas/settings/collect"}, {true, 0, "저장소 고르기", "/apps/atlas/settings/collect?new=1"}, {true, 1, "첫 수집", "/apps/atlas/settings/collect"}}
	for i, s := range steps {
		setup.reported, setup.planned = s.reported, s.planned
		list := get("/v1/today-cards")
		if len(list) != 1 || list[0].Onboarding.Href != "/apps/atlas/" || !strings.HasSuffix(list[0].Rows[0].Title, s.title) {
			t.Fatalf("W step %d: %+v", i+1, list)
		}
		if d := get("/v1/today-cards?detail=1"); d[0].Onboarding.Step != i+1 || d[0].Onboarding.StepHref != s.href {
			t.Fatalf("W step %d detail: %+v", i+1, d[0].Onboarding)
		}
	}

	ws := todayWorkspace(t, m, "Orbit 주문")
	dbExec(t, ws, `INSERT INTO settings (key, value) VALUES (?, 'sha')`, fullcopy.KeySHA256)
	seedKnowledge(t, ws)
	// An older Mac collector never reports an inventory and runs without a
	// plan: the copy that arrived still ends first use (owner report 11/28).
	setup.reported, setup.planned = false, 0
	list := get("/v1/today-cards")
	if ids(list) != "review" || list[0].Rows[0].Meta != "근거 어긋남 1 · 근거 바뀜 1 · 새 규칙 1 · 판정은 맥 단독판에서 해요" ||
		list[0].Rows[0].Href != "/apps/atlas/knowledge?tab=review" || list[0].More.Href != "/apps/atlas/" {
		t.Fatalf("W shell: %+v", list)
	}
	detail := get("/v1/today-cards?detail=1&ws=" + ws.ID)
	if detail[0].ID != "review" || detail[0].Reason != "맥에서 올린 사본이라 판정은 맥 단독판에서 해요" ||
		!strings.HasPrefix(detail[0].Rows[0].Href, "/apps/atlas/knowledge?tab=review&card=") {
		t.Fatalf("W detail: %+v", detail[0])
	}
	// read-only: what differs and why, no actions here
	if r := detail[0].Rows[0]; r.Judge == nil || r.Judge.Why == "" || len(r.Judge.Actions) != 0 {
		t.Fatalf("W review row action: %+v", r)
	}
	if ids(detail) != "review,collect,ask" && !strings.HasPrefix(ids(detail), "review,collect,ask") {
		t.Fatalf("W detail cards without an inventory: %s", ids(detail))
	}
	for _, c := range detail {
		for _, r := range append([]TodayRow{{Href: c.More.Href}}, c.Rows...) {
			if !strings.HasPrefix(r.Href, "/apps/atlas/") || strings.Contains(r.Href, "#") {
				t.Fatalf("W href %q", r.Href)
			}
		}
	}
}
