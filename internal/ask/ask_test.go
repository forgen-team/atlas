package ask

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

const ws = "ws1"

var ctx = context.Background()

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	asktest.Seed(t, db(st), ws)
	return st.DB()
}

func db(st *store.SQLiteStore) *sql.DB { return st.DB() }

func count(t *testing.T, d *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := d.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const tokenQ = "인증 토큰은 어디서 만들어지나"

// output builds a model answer JSON citing refs found in the prompt.
func output(claims ...map[string]any) string {
	b, err := json.Marshal(map[string]any{"answer": claims, "unknowns": []any{}, "unseen": []string{"런타임 설정"}})
	if err != nil {
		panic(err)
	}
	return "답입니다:\n```json\n" + string(b) + "\n```"
}

func claim(text string, refs ...string) map[string]any {
	return map[string]any{"text": text, "evidenceIds": refs}
}

func engine(t *testing.T, d *sql.DB, reply func(user string) string, consent bool) (*Engine, *asktest.Fake) {
	t.Helper()
	f := asktest.NewFake(t, reply)
	base := f.Use(t, d, consent)
	return &Engine{DB: d, WorkspaceID: ws, LLM: &egress.Client{DB: d, Base: base}}, f
}

func collect(events *[]Event) func(Event) { return func(e Event) { *events = append(*events, e) } }

// (a) Made-up ids, a wrong number and a made-up quote never reach the answer.
func TestVerificationRemovesUnsupported(t *testing.T) {
	d := openDB(t)
	e, f := engine(t, d, func(user string) string {
		code, doc := asktest.Ref(user, "token.ts"), asktest.Ref(user, "AUTH-1")
		return output(
			claim("`createAuthToken` 은 `ttl` 을 30 으로 둔다.", code, "E99"),
			claim("토큰 유효 시간은 60 분이다.", code),
			claim("`createAuthToken` 이 토큰을 발급한다.", "E77"),
			map[string]any{"text": "인증 토큰은 30분 동안 유효하다.", "evidenceIds": []string{doc}, "quote": "토큰은 1시간 동안 유효"},
			claim("인증 토큰은 30분 동안 유효하다.", doc, code),
		)
	}, true)
	var events []Event
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, collect(&events))
	if err != nil {
		t.Fatal(err)
	}
	a := turn.Answer
	if a.Mode != ModeLLM || len(a.Claims) != 2 {
		t.Fatalf("claims: %+v", a)
	}
	if c := a.Claims[0]; c.Grade != evidence.GradeCode || len(c.Evidence) != 1 {
		t.Errorf("first claim keeps only the real code ref, graded code: %+v", c)
	}
	if c := a.Claims[1]; c.Grade != evidence.GradeCode || len(c.Evidence) != 2 {
		t.Errorf("30분 is in the doc and in the code (ttl = 30): %+v", c)
	}
	if a.RemovedClaims != 3 || len(a.Unknowns) != 3 {
		t.Fatalf("removed claims %d, unknowns %+v", a.RemovedClaims, a.Unknowns)
	}
	reasons := map[string]bool{}
	for _, r := range a.Removed {
		reasons[r.Reason] = true
	}
	for _, want := range []string{i18n.T("srv.ask.removed.unknown_id"), i18n.T("srv.ask.removed.literal"), i18n.T("srv.ask.removed.quote"), i18n.T("srv.ask.removed.no_support")} {
		if !reasons[want] {
			t.Errorf("missing removal reason %q in %+v", want, a.Removed)
		}
	}
	for _, u := range a.Unknowns {
		if !strings.HasSuffix(u.Question, "맞나요?") || u.FromClaim == "" {
			t.Errorf("unsupported claim must become a question: %+v", u)
		}
		if u.Missing == "" || strings.Contains(u.Missing, "검증 실패") || strings.Contains(u.Missing, "verification failed") {
			t.Errorf("failed claim needs a readable missing line: %+v", u)
		}
	}
	if f.Hits.Load() != 1 || count(t, d, `SELECT COUNT(*) FROM egress_log`) != 1 {
		t.Errorf("one call, logged: hits %d", f.Hits.Load())
	}
	if n := count(t, d, `SELECT COUNT(*) FROM llm_outputs WHERE llm_call_id = ? AND verify_log_json LIKE '%E99%'`, a.CallID); n != 1 {
		t.Errorf("verify log not stored")
	}
	// the answer left a question open: its first form goes out (draft, reading) before code is read for it
	if got := types(events); !reflect.DeepEqual(got, []string{"status", "pack", "status", "status", "draft", "status", "delta", "delta", "verified"}) {
		t.Errorf("event order %v", got)
	}
}

func types(events []Event) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.Type
	}
	return out
}

// (b) Nothing verifiable → "모름" with the question to ask; no evidence → no call at all.
func TestUnknownBecomesQuestion(t *testing.T) {
	d := openDB(t)
	e, f := engine(t, d, func(string) string {
		return output(claim("토큰은 Redis 에 저장된다."))
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if a := turn.Answer; len(a.Claims) != 0 || len(a.Unknowns) != 1 || a.Unknowns[0].FromClaim == "" {
		t.Fatalf("no evidence → unknown: %+v", a)
	}
	turn, err = e.Ask(ctx, Input{Question: "결제 대행사 정산 주기는?"}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if a := turn.Answer; len(turn.Pack.Items) != 0 || len(a.Unknowns) != 1 || a.Unknowns[0].Question != "결제 대행사 정산 주기는?" {
		t.Fatalf("empty pack → unknown question: %+v %+v", turn.Pack, a)
	}
	if f.Hits.Load() != 1 {
		t.Errorf("an empty pack must not call the model (hits %d)", f.Hits.Load())
	}
}

// (c) Same snapshot + same question → the same pack, item for item.
func TestPackIsReproducible(t *testing.T) {
	d := openDB(t)
	a, err := BuildPack(ctx, d, ws, tokenQ)
	if err != nil {
		t.Fatal(err)
	}
	b, err := BuildPack(ctx, d, ws, tokenQ)
	if err != nil {
		t.Fatal(err)
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) || a.Hash == "" {
		t.Fatalf("packs differ:\n%s\n%s", ja, jb)
	}
	sources := map[string]bool{}
	for _, it := range a.Items {
		sources[it.Source] = true
	}
	if !sources[SourceSymbol] || !sources[SourceItem] {
		t.Errorf("pack should mix sources: %v", sources)
	}
	if a.Items[0].Evidence.Locator.Path != "src/auth/token.ts" {
		t.Errorf("best item: %+v", a.Items[0])
	}
	tables, err := BuildPack(ctx, d, ws, "고객 표는 어디 정의돼 있나")
	if err != nil {
		t.Fatal(err)
	}
	if len(tables.Items) == 0 || tables.Items[0].Evidence.Locator.Path != "src/lib/schema.ts" {
		t.Errorf("table question: %+v", tables.Items)
	}
}

// (e) Provider none, no consent, or --no-llm: the pack only, nothing sent.
func TestPackOnlyModes(t *testing.T) {
	d := openDB(t)
	none := &Engine{DB: d, WorkspaceID: ws, LLM: &egress.Client{DB: d}}
	turn, err := none.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil || turn.Answer.Mode != ModePackOnly || turn.Answer.Reason != ReasonDisabled || len(turn.Pack.Items) == 0 {
		t.Fatalf("none: %v %+v", err, turn.Answer)
	}
	e, f := engine(t, d, func(string) string { return "{}" }, false)
	if turn, err = e.Ask(ctx, Input{Question: tokenQ}, func(Event) {}); err != nil || turn.Answer.Reason != ReasonConsent {
		t.Fatalf("no consent: %v %+v", err, turn.Answer)
	}
	if turn, err = e.Ask(ctx, Input{Question: tokenQ, NoLLM: true, NoSave: true}, func(Event) {}); err != nil || turn.Answer.Reason != ReasonNoLLM || turn.ThreadID != "" {
		t.Fatalf("no llm: %v %+v", err, turn)
	}
	if f.Hits.Load() != 0 || count(t, d, `SELECT COUNT(*) FROM egress_log`) != 0 {
		t.Errorf("pack-only modes must send nothing")
	}
}

func TestPredictionThreadsCardsExport(t *testing.T) {
	d := openDB(t)
	e, _ := engine(t, d, func(user string) string {
		return output(claim("`createAuthToken` 은 `ttl` 을 30 으로 둔다.", asktest.Ref(user, "token.ts")), claim("토큰은 Redis 에 저장된다.", "E50"))
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ, Prediction: "createAuthToken 에서 60 으로"}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	p := turn.Answer.Prediction
	if p == nil || len(p.Matched) != 1 || !reflect.DeepEqual(p.Wrong, []string{"60"}) || !reflect.DeepEqual(p.Found, []string{"createAuthToken"}) {
		t.Fatalf("prediction diff: %+v", p)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM learning_events WHERE kind = 'prediction_diff' AND ref_id = ?`, turn.ID); n != 1 {
		t.Fatalf("learning events %d", n)
	}
	if _, err := e.Ask(ctx, Input{ThreadID: turn.ThreadID, Question: "토큰 만료는?", NoLLM: true}, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Ask(ctx, Input{ThreadID: "nope", Question: "x"}, func(Event) {}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown thread: %v", err)
	}
	list, err := ListThreads(ctx, d, ws)
	if err != nil || len(list) != 1 || list[0].TurnCount != 2 || list[0].Title != tokenQ {
		t.Fatalf("threads %v %+v", err, list)
	}
	saveAndExport(t, d, turn)
	if err := DeleteThread(ctx, d, ws, turn.ThreadID); err != nil {
		t.Fatal(err)
	}
	if count(t, d, `SELECT COUNT(*) FROM ask_turns`)+count(t, d, `SELECT COUNT(*) FROM learning_events`) != 0 {
		t.Errorf("delete leaves turns or learning events")
	}
	if err := DeleteThread(ctx, d, ws, turn.ThreadID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}

func saveAndExport(t *testing.T, d *sql.DB, turn Turn) {
	t.Helper()
	created, err := SaveCard(ctx, d, ws, turn.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	c, err := cards.Get(ctx, d, created.Card.ID)
	if err != nil || c.Origin != "narrated" || c.Kind != "system" || len(c.Claims) != 1 || c.Claims[0].Grade != evidence.GradeCode {
		t.Fatalf("saved card %v %+v", err, c)
	}
	if len(created.Questions) != 1 || created.Questions[0].Kind != "question" {
		t.Errorf("unknowns become question cards: %+v", created.Questions)
	}
	if _, err := SaveCard(ctx, d, ws, turn.ID, ""); !errors.Is(err, ErrAlreadySaved) {
		t.Errorf("second save: %v", err)
	}
	th, err := GetThread(ctx, d, ws, turn.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	if th.Turns[0].CardID != created.Card.ID {
		t.Errorf("turn does not remember its card")
	}
	if _, err := SaveCard(ctx, d, ws, th.Turns[1].ID, ""); !errors.Is(err, ErrNothingToSave) {
		t.Errorf("pack-only turn: %v", err)
	}
	md := Markdown(th)
	for _, want := range []string{"# " + tokenQ, "**내 예상**", "● 코드로 확인됨", "근거로 확인 못 한 것 · 담당자에게 물어볼 질문", "src/auth/token.ts", "AI 답 없이 근거 묶음만"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
}

func TestConcepts(t *testing.T) {
	got := Concepts("인증 토큰은 어디서 만들어지나? `jwtSign` 과 평가", nil)
	var keys []string
	for _, c := range got {
		keys = append(keys, c.Key)
	}
	if want := []string{"jwtSign", "인증", "토큰", "만들", "평가"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("keys %v, want %v", keys, want)
	}
	if got := Concepts("어디서 하나", nil); len(got) != 0 {
		t.Errorf("stopwords only: %v", got)
	}
	extra := map[string][]string{"본부금": {"headquarterFee"}}
	if c := Concepts("본부금은", extra); len(c) != 1 || !strings.Contains(fmt.Sprint(c[0].Terms), "headquarterFee") {
		t.Errorf("term card synonyms: %+v", c)
	}
}
