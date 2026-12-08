package httpapi

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func todayManager(t *testing.T) *workspace.Manager {
	t.Helper()
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	if err := app.Migrate(context.Background(), migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, nil, 1)
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func todayWorkspace(t *testing.T, m *workspace.Manager, name string) *workspace.Workspace {
	t.Helper()
	ctx := context.Background()
	info, err := m.Create(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := m.Open(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func dbExec(t *testing.T, ws *workspace.Workspace, q string, args ...any) {
	t.Helper()
	if _, err := ws.DB().ExecContext(context.Background(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// seedKnowledge: a conflicting card, a card to recheck, an unreviewed card and a question.
func seedKnowledge(t *testing.T, ws *workspace.Workspace) {
	t.Helper()
	ctx := context.Background()
	doc := func(quote string) string {
		ev := evidence.Evidence{WorkspaceID: ws.ID, Kind: evidence.KindDocSection, Quote: quote, Anchor: evidence.Anchor{ContentVersion: "1"}}
		if err := evidence.Save(ctx, ws.DB(), &ev); err != nil {
			t.Fatal(err)
		}
		return ev.ID
	}
	mk := func(title, claim string, evs ...string) string {
		c, err := cards.Create(ctx, ws.DB(), cards.NewCard{WorkspaceID: ws.ID, Kind: "policy", Title: title, Origin: "extracted",
			Claims: []cards.NewClaim{{Text: claim, EvidenceIDs: evs}}})
		if err != nil {
			t.Fatal(err)
		}
		return c.Card.ID
	}
	thirty, sixty := doc("세션은 30분 후 만료"), doc("세션은 60분 후 만료")
	mk("세션 만료 규칙", "세션은 30분 후 만료된다.", thirty, sixty) // two documents disagree → conflict
	recheck := mk("결제 금액 계산", "세션은 30분 후 만료된다.", thirty)
	mk("rejectReturn: retryCount >= MAX_RETRY → 오류 '반품 반려 처리 횟수를 넘었어요'", "세션은 30분 후 만료된다.", thirty) // a code-fragment title
	dbExec(t, ws, `UPDATE claims SET status = ? WHERE card_id = ?`, cards.NeedsRecheck, recheck)
	if _, err := cards.ToQuestion(ctx, ws.DB(), ws.ID, "extracted", "야간 할증 기준 시각은?", "근거 없음"); err != nil {
		t.Fatal(err)
	}
}

func addGit(t *testing.T, ws *workspace.Workspace) string {
	t.Helper()
	src, _, err := git.Register(context.Background(), ws.DB(), ws.ID, tempRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	return src.ID
}

func getCards(t *testing.T, h http.Handler, target string) ([]TodayCard, string) {
	t.Helper()
	var out []TodayCard
	if code := send(t, h, "GET", target, "", &out); code != http.StatusOK {
		t.Fatalf("GET %s: %d", target, code)
	}
	raw := ""
	for _, c := range out {
		raw += c.Title + "|"
		for _, r := range c.Rows {
			raw += r.Title + "|" + r.Meta + "|" + r.Href + "|"
		}
	}
	return out, raw
}

func ids(list []TodayCard) string {
	var s []string
	for _, c := range list {
		s = append(s, c.ID)
	}
	return strings.Join(s, ",")
}

func TestTodayStandaloneSetupSteps(t *testing.T) {
	m := todayManager(t)
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	step := func(want int, title, href string) {
		t.Helper()
		list, _ := getCards(t, h, "/v1/today-cards")
		if len(list) != 1 || list[0].ID != "setup" || list[0].Kind != "todo" || list[0].Title != "첫 사용" {
			t.Fatalf("step %d: %+v", want, list)
		}
		row, ob := list[0].Rows[0], list[0].Onboarding
		wantLabel := "첫 사용 " + string(rune('0'+want)) + "/3 · " + title
		if row.Title != wantLabel || ob == nil || ob.Text != "atlas "+wantLabel || ob.ActionLabel != "이어 하기" || ob.Href != "/" || row.Href != "/" {
			t.Fatalf("step %d shell: %+v %+v", want, row, ob)
		}
		detail, _ := getCards(t, h, "/v1/today-cards?detail=1")
		ob = detail[0].Onboarding
		if len(detail) != 1 || ob.Step != want || ob.Of != 3 || ob.StepTitle != title || ob.StepHref != href || detail[0].Rows[0].Href != href {
			t.Fatalf("step %d detail: %+v %+v", want, detail, ob)
		}
	}
	step(1, "작업 공간 만들기", "/settings/collect?new=1")
	ws := todayWorkspace(t, m, "acme")
	step(2, "저장소 고르기", "/settings/collect/"+ws.ID)
	src := addGit(t, ws)
	step(3, "첫 수집", "/settings/collect/"+ws.ID)

	dbExec(t, ws, `UPDATE sources SET last_ok_at = ? WHERE id = ?`, id.Now(), src)
	if list, _ := getCards(t, h, "/v1/today-cards"); len(list) != 0 {
		t.Fatalf("after first collection with nothing to do: %+v, want []", list)
	}
}

func TestTodayShellCard(t *testing.T) {
	m := todayManager(t)
	ws := todayWorkspace(t, m, "Orbit 주문")
	src := addGit(t, ws)
	dbExec(t, ws, `UPDATE sources SET last_ok_at = ?, last_error = 'token expired' WHERE id = ?`, id.Time(time.Now().Add(-3*time.Hour)), src)
	seedKnowledge(t, ws)
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})

	list, raw := getCards(t, h, "/v1/today-cards")
	if ids(list) != "review" || list[0].Title != "처리할 것" || len(list[0].Rows) != 3 {
		t.Fatalf("shell: %+v", list)
	}
	rows := list[0].Rows
	if rows[0].Title != "수집 실패 1곳" || rows[0].Tone != "warning" || !strings.HasPrefix(rows[0].Meta, "Orbit 주문 · ") ||
		rows[0].Href != "/settings/collect/"+ws.ID {
		t.Fatalf("failure row %+v", rows[0])
	}
	// cards, each once (review.CountAll — the app's 오늘, 지식 tab and badge count the same)
	if rows[1].Title != "맞는지 볼 것 3개" || rows[1].Meta != "근거 어긋남 1 · 근거 바뀜 1 · 새 규칙 1" || rows[1].Href != "/knowledge?tab=review" {
		t.Fatalf("knowledge row %+v", rows[1])
	}
	// 처리할 것 = 맞는지 볼 것 + 수집 실패 (atlas.md §9-4); the questions row keeps its own count
	if rows[2].Title != "물어볼 것 1개" || rows[2].Meta != "Orbit 주문" || *list[0].Count != 4 || list[0].More.Href != "/" {
		t.Fatalf("ask row %+v count %v", rows[2], *list[0].Count)
	}
	for _, private := range []string{"세션 만료", "결제 금액", "반품 반려", "야간 할증", "token expired"} {
		if strings.Contains(raw, private) {
			t.Fatalf("shell card carries %q: %s", private, raw)
		}
	}
}

func TestTodayDetailCards(t *testing.T) {
	before := i18n.Current()
	i18n.SetLang(i18n.Korean) // the review package's screen text is checked in Korean
	t.Cleanup(func() { i18n.SetLang(before) })
	m := todayManager(t)
	ws := todayWorkspace(t, m, "Orbit 주문")
	other := todayWorkspace(t, m, "Orbit 마켓")
	src := addGit(t, ws)
	dbExec(t, ws, `UPDATE sources SET last_ok_at = ? WHERE id = ?`, id.Now(), src)
	seedKnowledge(t, ws)
	dbExec(t, ws, `INSERT INTO ask_threads (id, workspace_id, title, created_at) VALUES ('t1', ?, '결제는 어디서?', ?)`, ws.ID, id.Now())
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})

	list, _ := getCards(t, h, "/v1/today-cards?detail=1&ws="+ws.ID)
	if ids(list) != "review,collect,ask,resume,changes" {
		t.Fatalf("detail order %s", ids(list))
	}
	review := list[0]
	if review.Title != "맞는지 볼 것" || *review.Count != 3 || len(review.Rows) != 3 || review.Reason != "" || len(review.Groups) != 4 {
		t.Fatalf("review %+v", review)
	}
	// 근거 어긋남: the two quotes, what the other lacks, why, [문서 근거 떼기] first
	r := review.Rows[0]
	if r.Title != "세션 만료 규칙" || r.Tone != "danger" || r.Badge != "어긋남" || !strings.HasPrefix(r.Href, "/knowledge?tab=review&card=") || r.Judge == nil {
		t.Fatalf("conflict row %+v", r)
	}
	if j := r.Judge; j.Kind != "value_differs" || len(j.Evidence) != 2 || j.Evidence[1].Quote != "세션은 60분 후 만료" || j.Evidence[1].Missing != "‘30분’ 없음" ||
		!strings.Contains(j.Why, "60") || len(j.Actions) == 0 || !j.Actions[0].Primary {
		t.Fatalf("conflict judge %+v", j)
	}
	if r := review.Rows[1]; r.Title != "결제 금액 계산" || r.Tone != "warning" || r.Badge != "바뀜" || r.Judge.Tag != "근거 바뀜" || r.Judge.Actions[0].Label != "맞아요" {
		t.Fatalf("recheck row %+v", r)
	}
	// a code-fragment title in business words; how the user sees it
	if r := review.Rows[2]; r.Title != "반품 반려 처리 횟수를 넘었어요" || r.Tone != "" || r.Judge.WhyLabel != "사용자에게는" || r.Judge.Actions[0].Label != "맞아요" {
		t.Fatalf("rule row %+v", r)
	}
	if g := review.Groups; g[0].ID != "conflict" || g[0].Count != 1 || len(g[0].Rows) != 1 || g[3].ID != "term" || g[3].Empty != "없어요" ||
		g[2].Href != "/knowledge?tab=review&why=rule" {
		t.Fatalf("groups %+v", g)
	}
	collect := list[1]
	if len(collect.Rows) != 2 || collect.Rows[0].Title != "Orbit 주문" || !strings.HasSuffix(collect.Rows[0].Meta, " · 정상") ||
		collect.Rows[1].Meta != "아직 모으지 않았어요" || collect.Rows[1].Href != "/settings/collect/"+other.ID {
		t.Fatalf("collect %+v", collect.Rows)
	}
	if a := list[2]; len(a.Rows) != 1 || a.Rows[0].Title != "야간 할증 기준 시각은?" || a.Rows[0].Href != "/knowledge?tab=ask" {
		t.Fatalf("ask %+v", a)
	}
	if r := list[3]; r.Kind != "read" || len(r.Rows) != 1 || r.Rows[0].Href != "/ask/t1" || !strings.HasPrefix(r.Rows[0].Meta, "대화 · ") {
		t.Fatalf("resume %+v", r)
	}

	// an empty workspace keeps review / collect / ask with no rows; resume goes
	empty, _ := getCards(t, h, "/v1/today-cards?detail=1&ws="+other.ID)
	if ids(empty) != "review,collect,ask,changes" || len(empty[0].Rows) != 0 || len(empty[2].Rows) != 0 || *empty[0].Count != 0 {
		t.Fatalf("empty workspace %+v", empty)
	}
	if code := send(t, h, "GET", "/v1/today-cards?detail=1&ws=nope", "", nil); code != http.StatusNotFound {
		t.Fatalf("unknown workspace: %d", code)
	}
}

type fakeSetup struct {
	reported bool
	planned  int
}

func (f *fakeSetup) SetupState(context.Context) (bool, int, error) { return f.reported, f.planned, nil }

func TestWhenText(t *testing.T) {
	now := time.Date(2026, 11, 27, 15, 0, 0, 0, seoul)
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{now.Add(-20 * time.Second), "방금"},
		{now.Add(-5 * time.Minute), "5분 전"},
		{now.Add(-3 * time.Hour), "3시간 전"},
		{time.Date(2026, 11, 26, 23, 10, 0, 0, seoul), "어제 23:10"},
		{time.Date(2026, 11, 20, 9, 0, 0, 0, seoul), "11/20"},
	} {
		if got := whenText(c.at.UTC(), now); got != c.want {
			t.Errorf("whenText(%v) = %q, want %q", c.at, got, c.want)
		}
	}
}

// TestTodayEnglish: in English the 오늘 words the server makes are English
// (the section titles of 맞는지 볼 것 belong to internal/review).
func TestTodayEnglish(t *testing.T) {
	withLang(t, i18n.English)
	m := todayManager(t)
	h := NewRouter(RouterDependencies{Store: fakeStore{}, Workspaces: m})
	list, _ := getCards(t, h, "/v1/today-cards")
	if len(list) != 1 || list[0].Title != "First use" || list[0].Rows[0].Title != "First use 1/3 · Create a workspace" || list[0].More.Label != "Continue" {
		t.Fatalf("setup: %+v", list)
	}
	ws := todayWorkspace(t, m, "acme")
	src := addGit(t, ws)
	dbExec(t, ws, `UPDATE sources SET last_ok_at = ? WHERE id = ?`, id.Now(), src)
	seedKnowledge(t, ws)
	detail, _ := getCards(t, h, "/v1/today-cards?detail=1&ws="+ws.ID)
	titles := map[string]string{}
	for _, c := range detail {
		titles[c.ID] = c.Title
		if c.More.Label != "See all" {
			t.Errorf("%s more = %q", c.ID, c.More.Label)
		}
	}
	for _, c := range detail {
		for _, g := range c.Groups { // section names come from internal/review in the server language
			if strings.ContainsFunc(g.Title+g.Desc, func(r rune) bool { return r >= 0xAC00 && r <= 0xD7A3 }) {
				t.Errorf("%s group %q / %q is not English", c.ID, g.Title, g.Desc)
			}
		}
	}
	for id, want := range map[string]string{"review": "To check", "collect": "Collection", "ask": "Questions", "changes": "Rule changes"} {
		if titles[id] != want {
			t.Errorf("card %s title = %q, want %q", id, titles[id], want)
		}
	}
	now := time.Date(2026, 11, 27, 15, 0, 0, 0, seoul)
	for at, want := range map[time.Time]string{now.Add(-20 * time.Second): "just now", now.Add(-5 * time.Minute): "5 min ago",
		time.Date(2026, 11, 26, 23, 10, 0, 0, seoul): "yesterday 23:10"} {
		if got := whenText(at, now); got != want {
			t.Errorf("whenText = %q, want %q", got, want)
		}
	}
}
