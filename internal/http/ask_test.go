package httpapi

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

type sseEvent struct {
	name string
	data map[string]any
}

// postSSE sends POST /ask through a real server (so the stream is flushed) and reads every event.
func postSSE(t *testing.T, srv *httptest.Server, path, body string) (int, []sseEvent) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return res.StatusCode, nil
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") || res.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("headers: %v", res.Header)
	}
	var out []sseEvent
	var cur sseEvent
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			cur = sseEvent{name: strings.TrimPrefix(line, "event: ")}
		case strings.HasPrefix(line, "data: "):
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &cur.data); err != nil {
				t.Fatalf("event %s data: %v", cur.name, err)
			}
		case line == "":
			out = append(out, cur)
		}
	}
	return res.StatusCode, out
}

// eventNamed returns the last event with that name (pings may sit anywhere).
func eventNamed(t *testing.T, events []sseEvent, name string) sseEvent {
	t.Helper()
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].name == name {
			return events[i]
		}
	}
	t.Fatalf("no %q event in %v", name, names(events))
	return sseEvent{}
}

// names lists event names without pings: pings come from a ticker and may
// land anywhere, so order checks ignore them (pingCount counts them).
func names(events []sseEvent) []string {
	var out []string
	for _, e := range events {
		if e.name != "ping" {
			out = append(out, e.name)
		}
	}
	return out
}

func pingCount(events []sseEvent) int {
	n := 0
	for _, e := range events {
		if e.name == "ping" {
			n++
		}
	}
	return n
}

func TestAskAPI(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(ctx, migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, nil, 1)
	defer m.Close()
	info, err := m.Create(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := m.Open(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	asktest.Seed(t, ws.DB(), ws.ID)
	llmSecrets = func(*sql.DB) (*secrets.Store, error) {
		return &secrets.Store{DataDir: dir, Getenv: func(string) string { return "" }}, nil
	}
	askPing = 10 * time.Millisecond
	t.Cleanup(func() { llmSecrets, askPing = secretStore, 15*time.Second })
	srv := httptest.NewServer(NewRouter(RouterDependencies{Store: app, Workspaces: m}))
	defer srv.Close()
	base := "/v1/workspaces/" + info.ID

	// (e) provider none: the pack only, nothing sent.
	code, events := postSSE(t, srv, base+"/ask", `{"question":"인증 토큰은 어디서 만들어지나"}`)
	if code != 200 || strings.Join(names(events), ",") != "status,pack,verified,done" {
		t.Fatalf("none mode: %d %v", code, names(events))
	}
	if a := eventNamed(t, events, "verified").data["answer"].(map[string]any); a["mode"] != "pack_only" || a["reason"] != "disabled" {
		t.Fatalf("none answer: %v", a)
	}
	if items := eventNamed(t, events, "pack").data["pack"].(map[string]any)["items"].([]any); len(items) == 0 {
		t.Fatal("empty pack")
	}
	threadID := eventNamed(t, events, "done").data["threadId"].(string)

	// (d) SSE order with a slow model: pings while it thinks, then verified claims.
	fake := asktest.NewFake(t, func(user string) string {
		ref := asktest.Ref(user, "token.ts")
		return `{"answer":[{"text":"` + "`createAuthToken`" + ` 은 ` + "`ttl`" + ` 을 30 으로 둔다.","evidenceIds":["` + ref + `","E99"]}],"unknowns":[],"unseen":[]}`
	})
	fake.Delay = 60 * time.Millisecond
	llmBase := fake.Use(t, ws.DB(), true)
	askClient = func(db *sql.DB, store *secrets.Store) *egress.Client {
		return &egress.Client{DB: db, Secrets: store, Base: llmBase}
	}
	t.Cleanup(func() {
		askClient = func(db *sql.DB, store *secrets.Store) *egress.Client { return egress.New(db, store) }
	})
	code, events = postSSE(t, srv, base+"/ask", `{"threadId":"`+threadID+`","question":"인증 토큰은 어디서 만들어지나","prediction":"createAuthToken"}`)
	// Pings are timing-dependent (10 ms ticker vs a 60 ms model): check the
	// order without them and that at least one arrived while the model thought.
	if got := strings.Join(names(events), ","); code != 200 || got != "status,pack,status,status,delta,verified,done" || pingCount(events) == 0 {
		t.Fatalf("llm stream: %d %s (pings %d)", code, got, pingCount(events))
	}
	a := eventNamed(t, events, "verified").data["answer"].(map[string]any)
	if a["mode"] != "llm" || a["removedEvidence"].(float64) != 1 || len(a["claims"].([]any)) != 1 || a["prediction"] == nil {
		t.Fatalf("verified answer: %v", a)
	}
	turnID := eventNamed(t, events, "done").data["turnId"].(string)

	if code, _ := postSSE(t, srv, base+"/ask", `{"question":"  "}`); code != http.StatusBadRequest {
		t.Errorf("empty question: %d", code)
	}
	if code, _ := postSSE(t, srv, base+"/ask", `{"threadId":"nope","question":"x"}`); code != http.StatusNotFound {
		t.Errorf("unknown thread: %d", code)
	}
	threadAPI(t, srv, base, threadID, turnID)

	// A busy model (429 queue_full through the retries): the error event has
	// a screen line, not the raw error; asking again with retryOf replaces
	// the failed turn.
	fake.Delay = 0
	fake.Busy.Store(1000)
	_, events = postSSE(t, srv, base+"/ask", `{"question":"인증 토큰은 어디서 만들어지나"}`)
	if e := eventNamed(t, events, "error").data; e["code"] != "GEN_BUSY" || e["message"] != i18n.T("srv.llm.fail.busy") {
		t.Fatalf("busy error event: %v", e)
	}
	done := eventNamed(t, events, "done").data
	busyThread, busyTurn := done["threadId"].(string), done["turnId"].(string)
	fake.Busy.Store(0)
	_, events = postSSE(t, srv, base+"/ask", `{"threadId":"`+busyThread+`","question":"인증 토큰은 어디서 만들어지나","retryOf":"`+busyTurn+`"}`)
	if a := eventNamed(t, events, "verified").data["answer"].(map[string]any); a["mode"] != "llm" {
		t.Fatalf("retry answer: %v", a)
	}
	var th struct {
		Turns []struct{ ID string } `json:"turns"`
	}
	if code := send(t, srv.Config.Handler, "GET", base+"/ask/threads/"+busyThread, "", &th); code != 200 || len(th.Turns) != 1 || th.Turns[0].ID == busyTurn {
		t.Fatalf("thread after retry %d %+v", code, th)
	}

	// The account hit its weekly limit: sent once, the
	// error event says when it can be used again, in Korea's time; the saved
	// turn is a failed one (mode error) with the same line, not an empty answer.
	fake.Limit.Store(true)
	hits := fake.Hits.Load()
	_, events = postSSE(t, srv, base+"/ask", `{"question":"인증 토큰은 어디서 만들어지나"}`)
	e := eventNamed(t, events, "error").data
	msg, _ := e["message"].(string)
	if e["code"] != "GEN_LIMIT" || !strings.Contains(msg, "AI 사용 한도에 걸려") || !strings.Contains(msg, "한국 시각") || !strings.Contains(msg, "오후 9시") || strings.Contains(msg, "HTTP") {
		t.Fatalf("limit error event: %v", e)
	}
	if n := fake.Hits.Load() - hits; n != 1 {
		t.Errorf("a usage limit was sent %d times, want once", n)
	}
	done = eventNamed(t, events, "done").data
	limitThread, limitTurn := done["threadId"].(string), done["turnId"].(string)
	var saved struct {
		Turns []struct {
			Answer struct{ Mode, Reason string } `json:"answer"`
		} `json:"turns"`
	}
	if code := send(t, srv.Config.Handler, "GET", base+"/ask/threads/"+limitThread, "", &saved); code != 200 || len(saved.Turns) != 1 || saved.Turns[0].Answer.Mode != "error" || saved.Turns[0].Answer.Reason != msg {
		t.Fatalf("saved limit turn %d %+v", code, saved)
	}
	fake.Limit.Store(false)

	// Another window is already asking that turn again: 409 with a line.
	if _, err := ws.DB().ExecContext(context.Background(), `UPDATE ask_turns SET answer_json = json_set(answer_json, '$.retrying', ?) WHERE id = ?`, id.Now(), limitTurn); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+base+"/ask", strings.NewReader(`{"threadId":"`+limitThread+`","question":"인증 토큰은 어디서 만들어지나","retryOf":"`+limitTurn+`"}`))
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var body struct{ Error struct{ Message string } }
	_ = json.NewDecoder(res.Body).Decode(&body)
	res.Body.Close()
	if res.StatusCode != http.StatusConflict || body.Error.Message != i18n.T("srv.ask.retrying") {
		t.Fatalf("second retry: %d %+v", res.StatusCode, body)
	}
}

func threadAPI(t *testing.T, srv *httptest.Server, base, threadID, turnID string) {
	h := srv.Config.Handler
	var list struct {
		Threads []struct {
			ID        string `json:"id"`
			TurnCount int    `json:"turnCount"`
		} `json:"threads"`
	}
	if code := send(t, h, "GET", base+"/ask/threads", "", &list); code != 200 || len(list.Threads) != 1 || list.Threads[0].TurnCount != 2 {
		t.Fatalf("threads %d %+v", code, list)
	}
	var th struct {
		Turns []struct{ ID string } `json:"turns"`
	}
	if code := send(t, h, "GET", base+"/ask/threads/"+threadID, "", &th); code != 200 || len(th.Turns) != 2 {
		t.Fatalf("thread %d %+v", code, th)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", base+"/ask/threads/"+threadID+"/export?format=md", nil)
	req.Host = "127.0.0.1:4720"
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") || !strings.Contains(rec.Body.String(), "● 코드로 확인됨") {
		t.Fatalf("export %d %s", rec.Code, rec.Body)
	}
	// 모름을 하나씩 물어볼 것에 넣는 API는 없앴다(N12): 경로가 남아 있지 않다.
	for _, u := range []string{base + "/ask/turns/" + turnID + "/unknowns/0/ask", base + "/ask/turns/nope/unknowns/0/ask"} {
		if code := send(t, h, "POST", u, "", nil); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
			t.Errorf("removed unknown route %s: %d, want 404/405", u, code)
		}
	}
	if code := send(t, h, "POST", base+"/ask/turns/"+turnID+"/save-card", `{"kind":"bogus"}`, nil); code != http.StatusBadRequest {
		t.Errorf("bad kind: %d", code)
	}
	var created struct {
		Card struct {
			ID     string `json:"id"`
			Origin string `json:"origin"`
		} `json:"card"`
	}
	if code := send(t, h, "POST", base+"/ask/turns/"+turnID+"/save-card", "", &created); code != http.StatusCreated || created.Card.Origin != "narrated" {
		t.Fatalf("save card %d %+v", code, created)
	}
	if code := send(t, h, "POST", base+"/ask/turns/"+turnID+"/save-card", "", nil); code != http.StatusConflict {
		t.Errorf("second save: %d", code)
	}
	if code := send(t, h, "POST", base+"/ask/turns/"+th.Turns[0].ID+"/save-card", "", nil); code != http.StatusConflict {
		t.Errorf("pack-only turn: %d", code)
	}
	if code := send(t, h, "DELETE", base+"/ask/threads/"+threadID, "", nil); code != http.StatusNoContent {
		t.Fatalf("delete %d", code)
	}
	if code := send(t, h, "GET", base+"/ask/threads/"+threadID, "", nil); code != http.StatusNotFound {
		t.Errorf("deleted thread: %d", code)
	}
}
