package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

type askTurn struct {
	ID, ThreadID, State, RunID string
	Targets                    []struct{ Key string }
	Answer                     *struct {
		Status   string
		Message  string
		Items    []struct{ Section, Text string }
		Evidence []struct{ N int }
	}
}

// TestImpactAskAPI: POST /impact/ask answers through the workspace's model
// client (the same egress path as 묻기) on the analysis of the code the
// question names; the thread is read until the turn is done.
func TestImpactAskAPI(t *testing.T) {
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
	snap := asktest.Seed(t, ws.DB(), ws.ID)
	if _, err := ws.DB().Exec(`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES (?, ?, '2026-01-02T00:00:00Z', '{}')`, snap, extract.Version); err != nil {
		t.Fatal(err)
	}
	fake := asktest.NewFake(t, func(user string) string {
		return `{"answer":[{"section":"risk","text":"` + "`createAuthToken`" + ` 의 만료가 바뀐다.","evidenceIds":["` + asktest.Ref(user, "token.ts") + `"]}]}`
	})
	llmBase := fake.Use(t, ws.DB(), true)
	llmSecrets = func(*sql.DB) (*secrets.Store, error) {
		return &secrets.Store{DataDir: dir, Getenv: func(string) string { return "" }}, nil
	}
	askClient = func(db *sql.DB, store *secrets.Store) *egress.Client {
		return &egress.Client{DB: db, Secrets: store, Base: llmBase}
	}
	t.Cleanup(func() {
		llmSecrets = secretStore
		askClient = func(db *sql.DB, store *secrets.Store) *egress.Client { return egress.New(db, store) }
	})
	h := NewRouter(RouterDependencies{Store: app, Workspaces: m})
	base := "/v1/workspaces/" + info.ID

	var posted struct{ Turn askTurn }
	if code := send(t, h, "POST", base+"/impact/ask", `{"question":"인증 토큰 만료를 바꾸면 어디가 깨질까?"}`, &posted); code != http.StatusAccepted || posted.Turn.State != "finding" {
		t.Fatalf("ask %d %+v", code, posted)
	}
	var th struct{ Turns []askTurn }
	for i := 0; ; i++ {
		if code := send(t, h, "GET", base+"/impact/threads/"+posted.Turn.ThreadID, "", &th); code != http.StatusOK || len(th.Turns) != 1 {
			t.Fatalf("thread %d %+v", code, th)
		}
		if s := th.Turns[0].State; s == "done" || s == "failed" || i > 300 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	got := th.Turns[0]
	if got.State != "done" || got.RunID == "" || len(got.Targets) == 0 || got.Answer == nil || got.Answer.Status != "ok" ||
		len(got.Answer.Items) != 1 || got.Answer.Items[0].Section != "risk" || len(got.Answer.Evidence) != 1 {
		t.Fatalf("turn %+v answer %+v", got, got.Answer)
	}
	var list struct{ Threads []struct{ ID string } }
	if code := send(t, h, "GET", base+"/impact/threads", "", &list); code != 200 || len(list.Threads) != 1 {
		t.Fatalf("threads %d %+v", code, list)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", base+"/impact/ask", strings.NewReader(`{"question":" "}`))
	req.Host = "127.0.0.1:4720"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "BAD_INPUT") {
		t.Errorf("empty question %d %s", rec.Code, rec.Body)
	}
	if code := send(t, h, "GET", base+"/impact/threads/nope", "", nil); code != http.StatusNotFound {
		t.Errorf("unknown thread %d", code)
	}

	// A busy model (429 queue_full through the retries): the answer says so
	// in the screen language, and POST /impact/turns/{id}/retry answers again.
	wait := func(threadID string) askTurn {
		t.Helper()
		var th struct{ Turns []askTurn }
		for i := 0; ; i++ {
			if code := send(t, h, "GET", base+"/impact/threads/"+threadID, "", &th); code != http.StatusOK || len(th.Turns) != 1 {
				t.Fatalf("thread %d %+v", code, th)
			}
			if s := th.Turns[0].State; s == "done" || s == "failed" || i > 300 {
				return th.Turns[0]
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	fake.Busy.Store(1000)
	if code := send(t, h, "POST", base+"/impact/ask", `{"question":"인증 토큰 만료를 바꾸면 어디가 깨질까?"}`, &posted); code != http.StatusAccepted {
		t.Fatalf("busy ask %d", code)
	}
	busy := wait(posted.Turn.ThreadID)
	if busy.Answer == nil || busy.Answer.Status != "error" || busy.Answer.Message != i18n.T("srv.llm.fail.busy") {
		t.Fatalf("busy turn %+v answer %+v", busy, busy.Answer)
	}
	fake.Busy.Store(0)
	var retried struct{ Turn askTurn }
	if code := send(t, h, "POST", base+"/impact/turns/"+busy.ID+"/retry", ``, &retried); code != http.StatusAccepted || retried.Turn.ID != busy.ID || retried.Turn.State != "answering" {
		t.Fatalf("retry %d %+v", code, retried)
	}
	if got := wait(busy.ThreadID); got.State != "done" || got.Answer == nil || got.Answer.Status != "ok" {
		t.Fatalf("after retry %+v answer %+v", got, got.Answer)
	}
	var refused struct{ Error struct{ Code, Message string } }
	if code := send(t, h, "POST", base+"/impact/turns/"+busy.ID+"/retry", ``, &refused); code != http.StatusConflict || refused.Error.Message != i18n.T("srv.impactask.bad.retry") {
		t.Errorf("retry of an answered turn %d %+v", code, refused)
	}
	if code := send(t, h, "POST", base+"/impact/turns/nope/retry", ``, nil); code != http.StatusNotFound {
		t.Errorf("retry of an unknown turn %d", code)
	}
}
