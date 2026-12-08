package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/flow/flowtest"
	"github.com/forgen-team/atlas/internal/fullcopy"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/narrate"
	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

const journeyAnswer = `{"name":"결제하기","steps":[
 {"text":"결제 직원이 [결제]를 눌러요.","nodes":["n0","n1"]},
 {"text":"상한을 넘으면 0원으로 결제 기록이 저장돼요.","nodes":["n13","n15"],"cards":["K1"]}]}`

// journeyServer is a workspace seeded with flowtest and a fake Anthropic
// API counting its calls.
func journeyServer(t *testing.T) (http.Handler, *sql.DB, string, *atomic.Int32) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	if err := app.Migrate(ctx, migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, nil, 1)
	t.Cleanup(func() { _ = m.Close() })
	info, err := m.Create(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	ws, err := m.Open(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	flowtest.Seed(t, ws.DB(), ws.ID)
	var hits atomic.Int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		out, _ := json.Marshal(map[string]any{"model": "m", "content": []map[string]string{{"type": "text", "text": journeyAnswer}},
			"usage": map[string]int{"input_tokens": 100, "output_tokens": 50}})
		_, _ = w.Write(out)
	}))
	t.Cleanup(fake.Close)
	llmSecrets = func(*sql.DB) (*secrets.Store, error) {
		return &secrets.Store{DataDir: dir, Getenv: func(string) string { return "" }}, nil
	}
	journeyClient = func(db *sql.DB, _ *secrets.Store) *egress.Client {
		return &egress.Client{DB: db, Base: llm.Config{AnthropicAPIKey: "sk-test-0000", AnthropicBaseURL: fake.URL, RetryDelay: time.Millisecond}}
	}
	t.Cleanup(func() {
		llmSecrets = secretStore
		journeyClient = func(db *sql.DB, s *secrets.Store) *egress.Client { return egress.New(db, s) }
	})
	return NewRouter(RouterDependencies{Store: app, Workspaces: m}), ws.DB(), "/v1/workspaces/" + info.ID, &hits
}

func useFakeLLM(t *testing.T, db *sql.DB) {
	t.Helper()
	s := egress.Defaults()
	s.Provider = llm.ProviderAnthropic
	if err := egress.Save(context.Background(), db, s); err != nil {
		t.Fatal(err)
	}
	if _, err := egress.Give(context.Background(), db, "tester", time.Now()); err != nil {
		t.Fatal(err)
	}
}

type errorBody struct {
	Error struct{ Code, Message string } `json:"error"`
}

func TestJourneyAPI(t *testing.T) {
	h, db, base, hits := journeyServer(t)
	pay := flow.JourneyID(flowtest.ScreenKey, "onPay", 1)
	var list struct{ Journeys []narrate.JourneySummary }
	if code := send(t, h, "GET", base+"/flow/journeys", "", &list); code != 200 || len(list.Journeys) != 2 || list.Journeys[1].ID != pay ||
		list.Journeys[1].Named || list.Journeys[1].StepCount != nil || list.Journeys[1].Area.Name != "결제" {
		t.Fatalf("list: %d %+v", code, list)
	}
	send(t, h, "GET", base+"/flow/journeys?route="+url.QueryEscape(flowtest.PostRoute), "", &list)
	if len(list.Journeys) != 1 || list.Journeys[0].ID != pay {
		t.Fatalf("route filter: %+v", list)
	}
	// QA-09: the file filter follows the impact rule — the client file making
	// the call and the server file declaring the route have the journeys.
	for file, n := range map[string]int{"orbit-web:src/api/payment.ts": 2, flowtest.API + ":src/payment/routes.ts": 2, flowtest.API + ":src/schema.ts": 0} {
		send(t, h, "GET", base+"/flow/journeys?file="+url.QueryEscape(file), "", &list)
		if len(list.Journeys) != n {
			t.Fatalf("file filter %s: %+v", file, list)
		}
	}
	var d narrate.JourneyDetail
	if code := send(t, h, "GET", base+"/flow/journeys/"+pay, "", &d); code != 200 || d.Narration != nil || d.Trace.Steps[1].Label != "onPay" {
		t.Fatalf("detail: %d %+v", code, d)
	}
	if code := send(t, h, "GET", base+"/flow/journeys/bm9wZQ", "", nil); code != 404 {
		t.Fatalf("unknown: %d", code)
	}
	var eb errorBody
	if code := send(t, h, "POST", base+"/flow/journeys/"+pay+"/narrate", "", &eb); code != http.StatusConflict || eb.Error.Code != "LLM_DISABLED" {
		t.Fatalf("ai off: %d %+v", code, eb)
	}
	useFakeLLM(t, db)
	if code := send(t, h, "POST", base+"/flow/journeys/"+pay+"/narrate", "", &d); code != 200 || d.Narration == nil || len(d.Narration.Steps) != 3 ||
		!d.Narration.Steps[2].Unknown || d.Narration.Steps[1].Cards[0].ID != flowtest.CardCap || !d.Journey.Named {
		t.Fatalf("narrate: %d %+v", code, d.Narration)
	}
	send(t, h, "POST", base+"/flow/journeys/"+pay+"/narrate", "", &d)
	if hits.Load() != 1 {
		t.Fatalf("same input sent again: %d", hits.Load())
	}

	var created struct{ Question struct{ ID string } }
	if code := send(t, h, "POST", base+"/flow/journeys/"+pay+"/report", `{"step":2,"text":"금액이 달라요"}`, &created); code != 201 || created.Question.ID == "" {
		t.Fatalf("report: %d %+v", code, created)
	}
	if code := send(t, h, "POST", base+"/flow/journeys/"+pay+"/report", `{"step":9,"text":"x"}`, nil); code != 400 {
		t.Fatalf("bad step: %d", code)
	}
	var queue struct{ Items []review.Item }
	send(t, h, "GET", base+"/review-queue?tab=questions", "", &queue)
	if len(queue.Items) != 1 || queue.Items[0].Card.ID != created.Question.ID || queue.Items[0].Question.Question != "「결제 › 결제하기」 2단계 설명이 틀려요: 금액이 달라요" {
		t.Fatalf("questions: %+v", queue.Items)
	}
}

func TestJourneySearchAPI(t *testing.T) {
	h, db, base, _ := journeyServer(t)
	useFakeLLM(t, db)
	pay := flow.JourneyID(flowtest.ScreenKey, "onPay", 1)
	send(t, h, "POST", base+"/flow/journeys/"+pay+"/narrate", "", nil)

	var old struct{ Hits []flow.Hit }
	if code := send(t, h, "GET", base+"/flow/search?q=payments", "", &old); code != 200 || len(old.Hits) == 0 || old.Hits[0].Kind != "route" {
		t.Fatalf("no scope keeps the trace starts: %d %+v", code, old)
	}
	var js struct{ Journeys []narrate.JourneyHit }
	if code := send(t, h, "GET", base+"/flow/search?scope=journey&q="+url.QueryEscape("결제하기"), "", &js); code != 200 || len(js.Journeys) != 1 ||
		js.Journeys[0].Match.Kind != "name" || js.Journeys[0].Journey.ID != pay {
		t.Fatalf("journey search: %d %+v", code, js)
	}
	var erd flow.ERD
	send(t, h, "GET", base+"/flow/erd?scope=system", "", &erd)
	ids := []string{}
	for _, b := range erd.Boxes {
		ids = append(ids, b.ID)
		for _, r := range b.Rows {
			ids = append(ids, r.ID)
		}
	}
	var items struct{ Items []string }
	if code := send(t, h, "GET", base+"/flow/search?scope=erd&erdScope=system&q=visit_id", "", &items); code != 200 || len(items.Items) == 0 {
		t.Fatalf("erd search: %d %+v", code, items)
	}
	for _, id := range items.Items {
		if !slices.Contains(ids, id) {
			t.Errorf("%s is not a flow/erd id (%v)", id, ids)
		}
	}
	if code := send(t, h, "GET", base+"/flow/search?scope=erd&erdScope=area:nope&q=x", "", nil); code != 404 {
		t.Errorf("unknown erd scope: %d", code)
	}
	if code := send(t, h, "GET", base+"/flow/search?scope=bad&q=x", "", nil); code != 400 {
		t.Errorf("bad scope: %d", code)
	}
}

// A copy received from the Mac (the Witems app) refuses both writes.
func TestJourneyStandaloneOnly(t *testing.T) {
	h, db, base, hits := journeyServer(t)
	useFakeLLM(t, db)
	if _, err := db.Exec(`INSERT INTO settings (key, value) VALUES (?, 'sha')`, fullcopy.KeySHA256); err != nil {
		t.Fatal(err)
	}
	pay := flow.JourneyID(flowtest.ScreenKey, "onPay", 1)
	for _, p := range []string{"/narrate", "/report"} {
		var eb errorBody
		if code := send(t, h, "POST", base+"/flow/journeys/"+pay+p, `{"step":0,"text":"x"}`, &eb); code != 403 || eb.Error.Code != "STANDALONE_ONLY" ||
			!strings.Contains(eb.Error.Message, "Mac") {
			t.Errorf("%s: %d %+v", p, code, eb)
		}
	}
	if code := send(t, h, "GET", base+"/flow/journeys/"+pay, "", nil); code != 200 || hits.Load() != 0 {
		t.Errorf("reads stay open: %d, %d calls", code, hits.Load())
	}
}

// The list tells whether journeys without a narration get one after
// collection; a copy received from the Mac (Witems) reads the cached
// business name and narration, and follows the Mac's consent.
func TestJourneyAutoNarrateAndCopy(t *testing.T) {
	h, db, base, hits := journeyServer(t)
	pay := flow.JourneyID(flowtest.ScreenKey, "onPay", 1)
	type listBody struct {
		Journeys    []narrate.JourneySummary
		AutoNarrate bool
	}
	var list listBody
	if code := send(t, h, "GET", base+"/flow/journeys", "", &list); code != 200 || list.AutoNarrate {
		t.Fatalf("AI off: %d %+v", code, list)
	}
	useFakeLLM(t, db)
	if send(t, h, "GET", base+"/flow/journeys", "", &list); !list.AutoNarrate {
		t.Fatalf("AI on with consent: %+v", list)
	}
	send(t, h, "POST", base+"/flow/journeys/"+pay+"/narrate", "", nil)

	// What fullsync leaves on the server: the copy mark, the Mac's consent
	// mark, and the server's own consent.
	for _, k := range []string{fullcopy.KeySHA256, fullcopy.KeyMacConsent} {
		if _, err := db.Exec(`INSERT INTO settings (key, value) VALUES (?, '1')`, k); err != nil {
			t.Fatal(err)
		}
	}
	list = listBody{}
	if send(t, h, "GET", base+"/flow/journeys", "", &list); !list.AutoNarrate || len(list.Journeys) != 2 ||
		list.Journeys[1].Name != "결제하기" || !list.Journeys[1].Named || list.Journeys[0].Named {
		t.Fatalf("copy list: %+v", list)
	}
	var d narrate.JourneyDetail
	if code := send(t, h, "GET", base+"/flow/journeys/"+pay, "", &d); code != 200 || d.Narration == nil || d.Narration.Name != "결제하기" ||
		len(d.Narration.Steps) != 3 || d.Narration.Stale {
		t.Fatalf("copy detail: %d %+v", code, d.Narration)
	}
	if _, err := db.Exec(`DELETE FROM settings WHERE key = ?`, fullcopy.KeyMacConsent); err != nil {
		t.Fatal(err)
	}
	if send(t, h, "GET", base+"/flow/journeys", "", &list); list.AutoNarrate {
		t.Fatalf("copy without the Mac's consent: %+v", list)
	}
	if hits.Load() != 1 {
		t.Fatalf("the copy sent %d calls", hits.Load()-1)
	}
}
