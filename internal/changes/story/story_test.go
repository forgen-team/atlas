package story

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/changes"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
	snap "github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

var ctx = context.Background()

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func server(withUsers bool, orders string) string {
	s := "import express from 'express'\nconst app = express()\n"
	if withUsers {
		s += "app.get('/users', async (req, res) => { res.json([]) })\n"
	}
	return s + "app.get('/orders', async (req, res) => { res.json(" + orders + ") })\n"
}

// fake answers like the Anthropic Messages API.
type fake struct {
	srv   *httptest.Server
	mu    sync.Mutex
	hits  int
	reply func(system, user string) string
}

func newFake(t *testing.T, reply func(system, user string) string) *fake {
	f := &fake{reply: reply}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body struct {
			Model    string                     `json:"model"`
			System   []struct{ Text string }    `json:"system"`
			Messages []struct{ Content string } `json:"messages"`
		}
		if err := json.Unmarshal(b, &body); err != nil {
			t.Errorf("request body: %v", err)
		}
		f.mu.Lock()
		f.hits++
		f.mu.Unlock()
		text := f.reply(body.System[0].Text, body.Messages[0].Content)
		out, _ := json.Marshal(map[string]any{"model": body.Model, "content": []map[string]string{{"type": "text", "text": text}},
			"usage": map[string]int{"input_tokens": 1200, "output_tokens": 300}})
		_, _ = w.Write(out)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

func client(t *testing.T, db *sql.DB, f *fake) *egress.Client {
	t.Helper()
	s := egress.Defaults()
	s.Provider = llm.ProviderAnthropic
	if err := egress.Save(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	if _, err := egress.Give(ctx, db, "tester", time.Now()); err != nil {
		t.Fatal(err)
	}
	return &egress.Client{DB: db, Base: llm.Config{AnthropicAPIKey: "sk-test-0000", AnthropicBaseURL: f.srv.URL, RetryDelay: time.Millisecond}}
}

var (
	reItem = regexp.MustCompile(`(?m)^(I\d+) \[(\w+)\] .*\n\s+(?:근거|evidence): (.*)$`)
	reRef  = regexp.MustCompile(`E\d+`)
)

// reply writes the week as a model would: the missed item with all three
// parts true to the code, the changed feature with a "now" naming a
// function no code has (it must be dropped), and a summary.
func reply(system, user string) string {
	if strings.Contains(system, "highlights") {
		return `{"summary":[{"text":"` + "`GET /users`" + ` 를 아직 쓰는 곳이 남아 있어요.","evidenceIds":["E2"]}]}`
	}
	var items []string
	for _, m := range reItem.FindAllStringSubmatch(user, -1) {
		refs, _ := json.Marshal(reRef.FindAllString(m[3], -1))
		part := func(text string) string {
			t, _ := json.Marshal(text)
			return `{"text":` + string(t) + `,"evidenceIds":` + string(refs) + `}`
		}
		switch m[2] {
		case SectionMissed:
			items = append(items, `{"id":"`+m[1]+`","title":`+part("회원 목록 화면이 없어진 `GET /users` 를 아직 불러요.")+`,"now":`+part("`loadUsers` 가 `fetch('/users')` 로 회원 목록을 받아 왔어요.")+
				`,"then":`+part("`shop-api` 에서 `GET /users` 경로가 없어져 `loadUsers` 의 요청이 받을 곳이 없어요.")+
				`,"todo":`+part("`src/users.ts` 2행의 `fetch('/users')` 를 바뀐 경로로 고쳐야 해요.")+`}`)
		case SectionChanged:
			items = append(items, `{"id":"`+m[1]+`","now":`+part("`ordersV2Mapper` 가 주문 목록을 정리했어요.")+
				`,"then":`+part("`loadOrders` 가 받은 주문 목록을 뒤집어 보여 줘요.")+`}`)
		}
	}
	return `{"items":[` + strings.Join(items, ",") + `]}`
}

// TestNarrateWeek: a week where the backend drops a route the frontend
// still calls. Its parts are stored with the code they rest on, a part
// naming a function no code has is dropped, the same facts send nothing
// again, changed facts make the stored story stale, and provider none sends
// nothing.
func TestNarrateWeek(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	d := st.DB()
	if err := outlang.Save(ctx, d, outlang.KO); err != nil {
		t.Fatal(err)
	}
	api := filepath.Join(t.TempDir(), "shop-api")
	write(t, api, "package.json", `{"name": "shop-api", "dependencies": {"express": "^4"}}`)
	write(t, api, "src/server.ts", server(true, "[]"))
	gitIn(t, api, "init", "-q", "-b", "main")
	gitIn(t, api, "add", "-A")
	gitIn(t, api, "commit", "-q", "-m", "first")
	web := filepath.Join(t.TempDir(), "shop-web")
	write(t, web, "package.json", `{"name": "shop-web"}`)
	write(t, web, "src/users.ts", "export async function loadUsers() {\n  return fetch('/users').then((r) => r.json())\n}\n")
	write(t, web, "src/orders.ts", "export async function loadOrders() {\n  return fetch('/orders').then((r) => r.json())\n}\n")
	gitIn(t, web, "init", "-q", "-b", "main")
	gitIn(t, web, "add", "-A")
	gitIn(t, web, "commit", "-q", "-m", "first")
	var srcs []git.Source
	for _, dir := range []string{api, web} {
		s, _, err := git.Register(ctx, d, "ws", dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := git.SetBase(ctx, d, s.ID, "main"); err != nil {
			t.Fatal(err)
		}
		srcs = append(srcs, s)
	}
	features := func(context.Context) ([]flow.Feature, error) {
		return []flow.Feature{
			{ID: "order", Name: "주문", Files: []string{"shop-api:src/server.ts", "shop-web:src/orders.ts"}},
			{ID: "user", Name: "회원", Files: []string{"shop-web:src/users.ts"}},
		}, nil
	}
	record := func() {
		t.Helper()
		for _, s := range srcs {
			sn, err := snap.Take(ctx, d, s.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !sn.Skipped {
				if _, err := extract.Run(ctx, d, sn.SnapshotID); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := changes.Record(ctx, d, "ws", features); err != nil {
			t.Fatal(err)
		}
	}
	record()
	write(t, api, "src/server.ts", server(false, "[1]"))
	gitIn(t, api, "add", "-A")
	gitIn(t, api, "commit", "-q", "-m", "drop users")
	write(t, web, "src/orders.ts", "export async function loadOrders() {\n  return fetch('/orders').then((r) => r.json()).then((l) => l.reverse())\n}\n")
	gitIn(t, web, "add", "-A")
	gitIn(t, web, "commit", "-q", "-m", "orders newest first")
	record()

	loc := time.UTC
	f := newFake(t, reply)
	c := client(t, d, f)
	n0, err := changes.Note(ctx, d, loc, time.Now().In(loc).Format("2006-01-02"))
	if err != nil {
		t.Fatal(err)
	}
	start := n0.Start
	end, err := weekEnd(start, loc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { now = time.Now })

	// the week is still going: nothing is told and the note says it comes later
	now = func() time.Time { return end.Add(-time.Hour) }
	if list, err := NarrateRecent(ctx, d, c, loc); err != nil || len(list) != 0 || f.count() != 0 {
		t.Fatalf("ongoing week: %+v %v, hits %d", list, err, f.count())
	}
	if err := AttachStory(ctx, d, loc, &n0); err != nil || n0.Story != nil || !n0.Ongoing {
		t.Fatalf("ongoing note: %+v %v", n0.Story, err)
	}

	// Monday: the week that ended is told once
	now = func() time.Time { return end.Add(time.Hour) }
	list, err := NarrateRecent(ctx, d, c, loc)
	if err != nil || len(list) != 1 || list[0].Week != start {
		t.Fatalf("first run: %+v %v", list, err)
	}
	res := list[0]
	if res.Calls != 2 || f.count() != 2 || res.Pending != 0 {
		t.Fatalf("first run: %+v, hits %d", res, f.count())
	}
	n, err := changes.Note(ctx, d, loc, start)
	if err != nil {
		t.Fatal(err)
	}
	if err := AttachStory(ctx, d, loc, &n); err != nil {
		t.Fatal(err)
	}
	if n.Story == nil || n.Story.Stale || n.Story.Model == "" || n.Story.BuiltAt == "" || len(n.Story.Waiting) != 0 || n.Ongoing {
		t.Fatalf("story: %+v", n.Story)
	}
	missed := n.Story.Items["break:shop-api:route:GET /users"]
	if missed.Title == "" || missed.Now == "" || missed.Then == "" || missed.Todo == "" || !strings.Contains(missed.Todo, "src/users.ts") {
		t.Fatalf("missed item: %+v", missed)
	}
	if !hasRef(missed.Refs, "shop-web:src/users.ts", 2) {
		t.Fatalf("missed item refs: %+v", missed.Refs)
	}
	// each place keeps the code the sentence was written from, for the drawer
	for _, r := range missed.Refs {
		if r.Quote == "" || r.Role == "" {
			t.Fatalf("a ref without its code: %+v", r)
		}
		if strings.Contains(r.Role, r.File) {
			t.Fatalf("the drawer repeats the place in the role: %q", r.Role)
		}
		if strings.HasPrefix(r.Quote, "[") {
			t.Fatalf("the drawer repeats the place above the code: %q", r.Quote)
		}
		// the change log's facts open the code of their place, not the facts
		if !isCode(r.Quote) {
			t.Fatalf("a ref that opens no code: %+v", r)
		}
	}
	for _, r := range n.Story.Summary[0].Refs {
		if r.Quote == "" {
			t.Fatalf("a summary ref without its code: %+v", r)
		}
	}
	order := n.Story.Items["feature:order"]
	if order.Now != "" || !strings.Contains(order.Then, "loadOrders") || len(order.Refs) == 0 {
		t.Fatalf("changed item (made-up name must go): %+v", order)
	}
	if len(n.Story.Summary) != 1 || len(n.Story.Summary[0].Refs) == 0 {
		t.Fatalf("summary: %+v", n.Story.Summary)
	}
	// why each part was kept or dropped is stored with its call
	var logs int
	var dropped string
	if err := d.QueryRow(`SELECT COUNT(*), COALESCE(MAX(CASE WHEN o.verify_log_json LIKE '%literal_missing%' THEN o.verify_log_json END), '')
		FROM llm_calls c JOIN llm_outputs o ON o.llm_call_id = c.id WHERE c.point = 'L13' AND o.verify_log_json != '[]'`).Scan(&logs, &dropped); err != nil {
		t.Fatal(err)
	}
	if logs != 2 || !strings.Contains(dropped, "ordersV2Mapper") || !strings.Contains(dropped, `"field":"now"`) || !strings.Contains(dropped, `"target":"feature:order"`) {
		t.Fatalf("verify logs: %d %s", logs, dropped)
	}
	var stored, target string
	if err := d.QueryRow(`SELECT point, target_id FROM narrate_outputs WHERE point = 'L13'`).Scan(&stored, &target); err != nil || target != "changes-week:"+start {
		t.Fatalf("stored row: %s %s %v", stored, target, err)
	}

	// the same facts: nothing is sent, by the week or by the collection's job
	// (a told week is not told again — the collection's job does not even look)
	if res, err := NarrateWeek(ctx, d, c, loc, start); err != nil || !res.UpToDate || res.Calls != 0 {
		t.Fatalf("second run: %+v %v", res, err)
	}
	if list, err := NarrateRecent(ctx, d, c, loc); err != nil || len(list) != 1 || list[0].Calls != 0 {
		t.Fatalf("recent: %+v %v", list, err)
	}
	if f.count() != 2 {
		t.Fatalf("calls after the same input: %d", f.count())
	}

	// the frontend stops calling it: the stored story no longer fits the facts
	write(t, web, "src/users.ts", "export async function loadUsers() {\n  return fetch('/members').then((r) => r.json())\n}\n")
	gitIn(t, web, "add", "-A")
	gitIn(t, web, "commit", "-q", "-m", "members")
	record()
	n, err = changes.Note(ctx, d, loc, start)
	if err != nil {
		t.Fatal(err)
	}
	if err := AttachStory(ctx, d, loc, &n); err != nil {
		t.Fatal(err)
	}
	if n.Story == nil || !n.Story.Stale {
		t.Fatalf("story after the facts changed: %+v", n.Story)
	}

	// provider none: nothing is sent and the collection does not queue
	if err := egress.Save(ctx, d, egress.Defaults()); err != nil {
		t.Fatal(err)
	}
	if res, err := NarrateWeek(ctx, d, c, loc, start); err != nil || res.Skipped == "" || res.Calls != 0 {
		t.Fatalf("provider none: %+v %v", res, err)
	}
	if why, err := Skip(ctx, d); err != nil || why == "" {
		t.Fatalf("skip with provider none: %q %v", why, err)
	}
	if f.count() != 2 {
		t.Fatalf("calls with provider none: %d", f.count())
	}
}

func TestStaleStory(t *testing.T) {
	n := changes.WeekNote{Start: "2026-12-14", Commits: 3}
	cur, _ := factsHash(n, "m", outlang.KO)
	facts, _ := factsOnly(n, "m", outlang.KO)
	raw, _ := json.Marshal(n)
	old := hashOf("week-6", string(Point), "m", string(outlang.KO), string(raw))
	changed := n
	changed.Commits = 4
	for _, c := range []struct {
		name   string
		s      saved
		stored string
		n      changes.WeekNote
		stale  bool
	}{
		{"saved with its facts", saved{Facts: facts}, "x", n, false},
		{"facts changed", saved{Facts: facts}, "x", changed, true},
		{"the prompt now", saved{}, cur, n, false},
		{"an older prompt, same facts", saved{}, old, n, false},
		{"an older prompt, facts changed", saved{}, old, changed, true},
		{"unknown", saved{}, "x", n, true},
	} {
		got, err := staleStory(&c.s, c.stored, c.n, "m", outlang.KO)
		if err != nil || got != c.stale {
			t.Fatalf("%s: %v %v", c.name, got, err)
		}
	}
}

func TestSameAs(t *testing.T) {
	then := "`console.ts` 에서 이 오류 정의가 없어졌고, 쓰던 1곳도 함께 고쳐졌어요."
	st := changes.Story{Items: map[string]changes.StoryItem{
		"a": {Title: "A 를 지웠어요.", Then: then, Refs: []changes.StoryRef{{File: "r:a.ts"}}},
		"b": {Title: "B 를 지웠어요.", Then: then + " 이제 없어요.", Todo: ""},
		"c": {Title: "C 를 바꿨어요.", Now: "`loadOrders` 가 주문을 그대로 보여 줬어요.", Then: "`loadOrders` 가 뒤집어 보여 줘요."},
		"d": {Title: "제목만"},
	}}
	sameAs(&st, []string{"a", "b", "c", "d"}, map[string]string{"a": "AError"})
	a, b, c, d := st.Items["a"], st.Items["b"], st.Items["c"], st.Items["d"]
	if a.Same != "" || a.Then != then {
		t.Fatalf("the first keeps its story: %+v", a)
	}
	if b.Same != "a" || b.SameName != "AError" || b.Then != "" || b.Title != "B 를 지웠어요." {
		t.Fatalf("the repeat points at the first: %+v", b)
	}
	if c.Same != "" || c.Then == "" || d.Same != "" {
		t.Fatalf("different stories stay: %+v %+v", c, d)
	}
	// the order of the page decides which one keeps the story
	st.Items["b"] = changes.StoryItem{Then: then}
	st.Items["a"] = changes.StoryItem{Then: then}
	sameAs(&st, []string{"b", "a"}, map[string]string{})
	if st.Items["b"].Same != "" || st.Items["a"].Same != "b" {
		t.Fatalf("page order: %+v", st.Items)
	}
}

func TestLendCode(t *testing.T) {
	code := piece{ev: evidence.Evidence{Kind: evidence.KindCodeSpan, Quote: "10\tconst a = 1\n12\tconst b = 2", Locator: evidence.Locator{StartLine: 10, EndLine: 12}},
		ref: changes.StoryRef{File: "r:src/a.ts", Line: 11}, role: "바뀐 뒤 코드"}
	other := piece{ev: evidence.Evidence{Kind: evidence.KindCodeSpan, Quote: "40\tx()", Locator: evidence.Locator{StartLine: 40, EndLine: 40}},
		ref: changes.StoryRef{File: "r:src/a.ts", Line: 40}, role: "쓰는 곳"}
	facts := metric("removed export `b` (r:src/a.ts:12)", changes.StoryRef{File: "r:src/a.ts", Line: 12})
	noLine := metric("[r · 커밋 abc] 파일: r:src/a.ts", changes.StoryRef{File: "r:src/a.ts"})
	elsewhere := metric("removed `z`", changes.StoryRef{File: "r:src/z.ts"})
	it := item{pieces: []piece{other, facts, code, noLine, elsewhere}}
	if err := it.lendCode(ctx, nil, outlang.KO); err != nil {
		t.Fatal(err)
	}
	if s := it.pieces[1].show; s == nil || s.ref.Line != 11 {
		t.Fatalf("facts open the code holding their line: %+v", s)
	}
	if s := it.pieces[3].show; s == nil || s.ref.File != "r:src/a.ts" {
		t.Fatalf("facts without a line open code of their file: %+v", s)
	}
	if it.pieces[4].show != nil || it.pieces[0].show != nil {
		t.Fatalf("code and places with no code of theirs open nothing new")
	}
	r := withQuote(it.pieces[1])
	if r.Quote != "10\tconst a = 1\n12\tconst b = 2" || r.Role != "바뀐 뒤 코드" || r.Line != 11 {
		t.Fatalf("the drawer of the facts: %+v", r)
	}
	for _, c := range []struct {
		q  string
		ok bool
	}{{"12\ta\n13\tb", true}, {"[x 의 바뀐 줄] f\n-12\told\n+12\tnew\n 13\tsame", true}, {"removed export", false}, {"", false}, {"12\ta\nnote", false}} {
		if isCode(c.q) != c.ok {
			t.Fatalf("isCode(%q) != %v", c.q, c.ok)
		}
	}
}

// a story saved before week-6 kept a count under "pending": it still reads
func TestFinal(t *testing.T) {
	end := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	after, before := id.Time(end.Add(time.Hour)), id.Time(end.Add(-time.Hour))
	for _, c := range []struct {
		s    *saved
		want bool
	}{
		{nil, false},
		{&saved{Story: changes.Story{BuiltAt: after}}, true},
		{&saved{Story: changes.Story{BuiltAt: before}}, false},                        // told mid-week: told again
		{&saved{Story: changes.Story{BuiltAt: after, Waiting: []string{"k"}}}, false}, // left over: goes on
	} {
		if got := final(c.s, end); got != c.want {
			t.Errorf("final(%+v) = %v, want %v", c.s, got, c.want)
		}
	}
}

func TestOldSavedReads(t *testing.T) {
	var s saved
	if err := json.Unmarshal([]byte(`{"builtAt":"x","model":"m","stale":false,"summary":[],"items":{},"pending":48,"hashes":{"a":"h"}}`), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Waiting) != 0 || s.Hashes["a"] != "h" {
		t.Fatalf("old story: %+v", s)
	}
}

func TestTrimHeads(t *testing.T) {
	st := changes.Story{
		Summary: []changes.StoryLine{{Refs: []changes.StoryRef{{File: "a:b", Quote: "[x] a:b\n1  y"}}}},
		Items:   map[string]changes.StoryItem{"k": {Refs: []changes.StoryRef{{File: "a:b", Quote: "[x] a:b\n2  z"}}}},
	}
	trimHeads(&st)
	if st.Summary[0].Refs[0].Quote != "1  y" || st.Items["k"].Refs[0].Quote != "2  z" {
		t.Fatalf("heads kept: %+v", st)
	}
}

func TestShortPlace(t *testing.T) {
	if got := shortPlace("새로 생긴 r:src/a/b.ts 의 앞부분", "r:src/a/b.ts"); got != "새로 생긴 b.ts 의 앞부분" {
		t.Fatalf("shortPlace = %q", got)
	}
	if got := shortPlace("x 의 바뀐 줄", ""); got != "x 의 바뀐 줄" {
		t.Fatalf("shortPlace without a file = %q", got)
	}
}

func TestWithoutPlace(t *testing.T) {
	for in, want := range map[string]string{
		"지금도 옛것을 쓰는 곳(import): shop-web:src/users.ts:2": "지금도 옛것을 쓰는 곳(import)",
		"uses a (call): r:src/x.ts:10":                  "uses a (call)",
		"CouponService.applyToCart 의 바뀐 줄":          "CouponService.applyToCart 의 바뀐 줄",
		"note: see this": "note: see this",
	} {
		if got := withoutPlace(in); got != want {
			t.Errorf("withoutPlace(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWithoutHead(t *testing.T) {
	for in, want := range map[string]string{
		"[changed lines of f · - before, + after] a:b.ts\n-1  x\n+1  y": "-1  x\n+1  y",
		"  12  const a = 1\n  13  b()":                                  "12  const a = 1\n  13  b()",
		"[only a head]":                                                 "[only a head]",
	} {
		if got := withoutHead(in); got != want {
			t.Errorf("withoutHead(%q) = %q, want %q", in, got, want)
		}
	}
}

func hasRef(refs []changes.StoryRef, file string, line int) bool {
	for _, r := range refs {
		if r.File == file && r.Line == line {
			return true
		}
	}
	return false
}
