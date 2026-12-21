package impactask

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/secrets"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

var ctx = context.Background()

func TestMain(m *testing.M) {
	i18n.SetLang(i18n.Korean)
	os.Exit(m.Run())
}

// env is a workspace seeded like 묻기's tests (repo "auth": createAuthToken)
// with its code read, and a fake model that answers with the evidence it
// was given.
type env struct {
	dir   string
	m     *workspace.Manager
	ws    *workspace.Workspace
	fake  *asktest.Fake
	base  llm.Config
	users []string // what the model was sent, in order
	mu    sync.Mutex
}

func newEnv(t *testing.T) *env {
	t.Helper()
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
	snap := asktest.Seed(t, ws.DB(), ws.ID)
	if _, err := ws.DB().Exec(`INSERT INTO extract_runs (snapshot_id, version, finished_at, result_json) VALUES (?, ?, '2026-01-02T00:00:00Z', '{}')`, snap, extract.Version); err != nil {
		t.Fatal(err)
	}
	e := &env{dir: dir, m: m, ws: ws}
	e.fake = asktest.NewFake(t, func(user string) string {
		e.mu.Lock()
		e.users = append(e.users, user)
		e.mu.Unlock()
		ref := asktest.Ref(user, "createAuthToken")
		return `{"answer":[` +
			`{"section":"impact","text":"` + "`createAuthToken`" + ` 이 바뀐다.","evidenceIds":["` + ref + `"]},` +
			`{"section":"risk","text":"토큰 만료가 바뀌면 다시 로그인해야 한다.","evidenceIds":["E99"]}]}`
	})
	return e
}

// service answers with the fake model (consent given) unless noAI.
func (e *env) service(t *testing.T, noAI bool, mac Mac) *Service {
	t.Helper()
	if !noAI {
		e.base = e.fake.Use(t, e.ws.DB(), true)
	}
	return &Service{M: e.m, Mac: mac, Client: func(ws *workspace.Workspace) (*egress.Client, error) {
		return &egress.Client{DB: ws.DB(), Secrets: &secrets.Store{DataDir: e.dir, Getenv: func(string) string { return "" }}, Base: e.base}, nil
	}}
}

func (e *env) sent() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string{}, e.users...)
}

// done waits for the background work and returns the thread.
func done(t *testing.T, s *Service, ws *workspace.Workspace, threadID string) Thread {
	t.Helper()
	s.Wait()
	th, err := s.Thread(ctx, ws, threadID)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func last(th Thread) Turn { return th.Turns[len(th.Turns)-1] }

func runTargets(t *testing.T, ws *workspace.Workspace, runID string) []string {
	t.Helper()
	r, err := impact.Get(ctx, ws.DB(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return r.Input.Targets
}

// TestQuestionOnly: a question with nothing attached finds its code, runs
// the impact analysis on it and answers with numbered evidence; a sentence
// citing evidence it was not given is dropped. Then ✕ (explicit targets)
// analyses again and a follow-up answers on the same analysis with the
// conversation so far.
func TestQuestionOnly(t *testing.T) {
	e := newEnv(t)
	s := e.service(t, false, nil)
	turn, err := s.Ask(ctx, e.ws, Input{Question: "인증 토큰 만료 시간을 바꾸면 어디가 깨질까?", Prediction: "로그인"})
	if err != nil || turn.State != StateFinding {
		t.Fatalf("ask = %+v %v", turn, err)
	}
	th := done(t, s, e.ws, turn.ThreadID)
	got := last(th)
	if got.State != StateDone || !got.Found || len(got.Targets) == 0 || got.RunID == "" {
		t.Fatalf("turn = %+v", got)
	}
	if got.Targets[0].Key != "auth:src/auth/token.ts#createAuthToken" {
		t.Errorf("targets = %+v", got.Targets)
	}
	a := got.Answer
	if a == nil || a.Status != impact.SummaryOK || len(a.Items) != 1 || a.Items[0].Section != impact.SectionImpact || len(a.Removed) == 0 {
		t.Fatalf("answer = %+v", a)
	}
	if len(a.Evidence) != 1 || a.Items[0].Refs[0] != 1 || !strings.Contains(a.Evidence[0].Label, "createAuthToken") {
		t.Errorf("evidence = %+v refs %v", a.Evidence, a.Items[0].Refs)
	}
	if r, _ := impact.Get(ctx, e.ws.DB(), got.RunID); r.Input.Prediction != "로그인" || r.Summary != nil {
		t.Errorf("run = prediction %q summary %+v", r.Input.Prediction, r.Summary)
	}
	if user := e.sent()[0]; !strings.Contains(user, "인증 토큰 만료 시간을 바꾸면 어디가 깨질까?\n") {
		t.Errorf("model was not asked the question:\n%s", user)
	}
	if list, err := s.Threads(ctx, e.ws, 0); err != nil || len(list) != 1 || list[0].Title != "인증 토큰 만료 시간을 바꾸면 어디가 깨질까?" || list[0].TurnCount != 1 {
		t.Errorf("threads = %+v %v", list, err)
	}

	// ✕: the same question with the targets left → a new analysis of those.
	keep := []Target{{Key: "auth:src/lib/schema.ts", Label: "auth:src/lib/schema.ts"}}
	turn, err = s.Ask(ctx, e.ws, Input{ThreadID: th.ID, Question: "인증 토큰 만료 시간을 바꾸면 어디가 깨질까?", Targets: keep})
	if err != nil || turn.State != StateAnalyzing {
		t.Fatalf("ask again = %+v %v", turn, err)
	}
	th = done(t, s, e.ws, th.ID)
	again := last(th)
	if again.State != StateDone || again.Found || again.RunID == got.RunID || strings.Join(runTargets(t, e.ws, again.RunID), ",") != "auth:src/lib/schema.ts" {
		t.Fatalf("after ✕ = %+v", again)
	}

	// A follow-up: no new analysis, the same run, the conversation sent.
	turn, err = s.Ask(ctx, e.ws, Input{ThreadID: th.ID, Question: "테스트는 뭘 봐야 해?"})
	if err != nil || turn.State != StateAnswering || turn.RunID != again.RunID {
		t.Fatalf("follow-up = %+v %v", turn, err)
	}
	th = done(t, s, e.ws, th.ID)
	if f := last(th); f.State != StateDone || f.Answer == nil || f.Answer.Status != impact.SummaryOK || len(th.Turns) != 3 {
		t.Fatalf("follow-up done = %+v", f)
	}
	sent := e.sent()
	// the earlier questions and answers come before the new question (in the workspace's output language)
	if user := sent[len(sent)-1]; strings.Count(user, "인증 토큰 만료 시간을 바꾸면") != 2 || !strings.Contains(user, ": `createAuthToken` 이 바뀐다.") ||
		strings.Index(user, "테스트는 뭘 봐야 해?") < strings.LastIndex(user, "인증 토큰 만료 시간을 바꾸면") {
		t.Errorf("follow-up prompt:\n%s", user)
	}
	// nothing attached: the model is told the change is only planned, not made
	if user := sent[len(sent)-1]; !strings.Contains(user, "아직 계획일 뿐이다") {
		t.Errorf("no planned line:\n%s", user)
	}

	// The run is gone (a Witems full copy replaced the workspace DB): the follow-up analyzes the same targets again.
	if _, err := e.ws.DB().ExecContext(ctx, `DELETE FROM impact_runs WHERE id = ?`, again.RunID); err != nil {
		t.Fatal(err)
	}
	turn, err = s.Ask(ctx, e.ws, Input{ThreadID: th.ID, Question: "결제는?"})
	if err != nil || turn.State != StateAnalyzing || turn.RunID != "" {
		t.Fatalf("follow-up without the run = %+v %v", turn, err)
	}
	th = done(t, s, e.ws, th.ID)
	if f := last(th); f.State != StateDone || f.RunID == "" || f.RunID == again.RunID || strings.Join(runTargets(t, e.ws, f.RunID), ",") != "auth:src/lib/schema.ts" {
		t.Fatalf("follow-up without the run done = %+v", f)
	}

	if _, err := s.Ask(ctx, e.ws, Input{Question: "  "}); !errors.Is(err, ErrBadInput) {
		t.Errorf("empty question: %v", err)
	}
	if _, err := s.Ask(ctx, e.ws, Input{ThreadID: "nope", Question: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown thread: %v", err)
	}
	if _, err := s.Ask(ctx, e.ws, Input{Question: "x", Targets: []Target{}}); !errors.Is(err, ErrBadInput) {
		t.Errorf("every target taken off: %v", err)
	}
}

// TestNoAI: without AI the turn ends with the targets and the analysis, and
// the actual reason in one line (provider · environment · the 영향 설명 switch
// · consent), so the screen links that setting; nothing is sent.
func TestNoAI(t *testing.T) {
	e := newEnv(t)
	l7 := func(on bool) {
		st, err := egress.Load(ctx, e.ws.DB())
		if err != nil {
			t.Fatal(err)
		}
		st.Points[llm.L7] = egress.PointSetting{Enabled: on}
		if err := egress.Save(ctx, e.ws.DB(), st); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name   string
		setup  func() *Service
		status string
		reason string
	}{
		{"provider none", func() *Service { return e.service(t, true, nil) }, impact.SummaryDisabled, NoAIProvider},
		{"no client", func() *Service { return &Service{M: e.m} }, impact.SummaryDisabled, NoAIProvider},
		{"no consent", func() *Service {
			s := e.service(t, true, nil)
			e.base = e.fake.Use(t, e.ws.DB(), false)
			return s
		}, impact.SummaryNoConsent, NoAIConsent},
		{"영향 설명 off", func() *Service {
			s := e.service(t, false, nil) // provider and consent
			l7(false)
			return s
		}, impact.SummaryDisabled, NoAIPoint},
		{"environment off", func() *Service {
			s := e.service(t, false, nil)
			l7(true)
			old := egress.Getenv
			egress.Getenv = func(k string) string {
				if k == "ATLAS_LLM_PROVIDER_L7" {
					return "none"
				}
				return ""
			}
			t.Cleanup(func() { egress.Getenv = old })
			return s
		}, impact.SummaryDisabled, NoAIEnv},
	} {
		s := c.setup()
		turn, err := s.Ask(ctx, e.ws, Input{Question: "인증 토큰 만료 시간을 바꾸면 어디가 깨질까?"})
		if err != nil {
			t.Fatal(err)
		}
		got := last(done(t, s, e.ws, turn.ThreadID))
		if got.State != StateDone || got.RunID == "" || len(got.Targets) == 0 || got.Answer == nil || got.Answer.Status != c.status ||
			got.Answer.Reason != c.reason || got.Answer.Message != i18n.T("srv.impactask.noai."+c.reason) || len(got.Answer.Items) != 0 {
			t.Errorf("%s: %+v answer %+v", c.name, got, got.Answer)
		}
	}
	if n := e.fake.Hits.Load(); n != 0 {
		t.Errorf("sent %d requests without AI", n)
	}
}

// TestNothingFound: a question naming nothing that was read ends with a
// line saying so (no analysis).
func TestNothingFound(t *testing.T) {
	e := newEnv(t)
	s := e.service(t, false, nil)
	turn, err := s.Ask(ctx, e.ws, Input{Question: "날씨 위젯 색을 바꾸면?"})
	if err != nil {
		t.Fatal(err)
	}
	got := last(done(t, s, e.ws, turn.ThreadID))
	if got.State != StateDone || got.RunID != "" || got.Answer == nil || got.Answer.Status != StatusNoTarget {
		t.Fatalf("turn = %+v", got)
	}
}

// gitBranch makes the seeded repository real: main with the seeded files,
// feature changing createAuthToken's ttl, docs changing a README only.
func gitBranch(t *testing.T, e *env) {
	t.Helper()
	dir := t.TempDir()
	g := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(p, content string) {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g("init", "-q", "-b", "main")
	for p, c := range asktest.Files {
		write(p, c)
	}
	g("add", ".")
	g("commit", "-q", "-m", "init")
	g("checkout", "-q", "-b", "feature")
	write("src/auth/token.ts", strings.Replace(asktest.Files["src/auth/token.ts"], "30", "60", 1))
	g("commit", "-q", "-am", "ttl")
	g("checkout", "-q", "-b", "docs", "main")
	write("README.md", "# auth\n")
	g("add", ".")
	g("commit", "-q", "-m", "docs")
	// code the map has never read (a new file under scripts/), like a seed script on a hotfix branch
	g("checkout", "-q", "-b", "scripts", "main")
	write("scripts/seed-fee.ts", "export function seedFee() { return 1 }\n")
	g("add", ".")
	g("commit", "-q", "-m", "scripts")
	cfg, _ := json.Marshal(map[string]string{"path": dir})
	if _, err := e.ws.DB().Exec(`UPDATE sources SET config_json = ? WHERE name = 'auth'`, string(cfg)); err != nil {
		t.Fatal(err)
	}
}

// TestBranchAttached: a branch attached → the diff's impact → the answer on
// it (no targets found from the question); a branch that changed no code
// says so instead of asking the model.
func TestBranchAttached(t *testing.T) {
	e := newEnv(t)
	gitBranch(t, e)
	s := e.service(t, false, nil)
	turn, err := s.Ask(ctx, e.ws, Input{Question: "이 브랜치에서 내가 한 게 어디에 영향이 가?", Attach: &impact.Input{Kind: impact.KindDiff, Source: "auth", Head: "feature"}})
	if err != nil || turn.State != StateAnalyzing || turn.AttachLabel != "auth "+i18n.T("srv.impact.label.default_base")+"…feature" {
		t.Fatalf("ask = %+v %v", turn, err)
	}
	got := last(done(t, s, e.ws, turn.ThreadID))
	if got.State != StateDone || got.Found || len(got.Targets) != 0 || got.Answer == nil || got.Answer.Status != impact.SummaryOK || got.AttachLabel != "auth main…feature" {
		t.Fatalf("turn = %+v answer %+v", got, got.Answer)
	}
	r, err := impact.Get(ctx, e.ws.DB(), got.RunID)
	if err != nil || r.Input.Kind != impact.KindDiff || r.Graph == nil || len(r.Graph.Seeds) != 1 || r.Graph.Seeds[0].Symbol != "src/auth/token.ts#createAuthToken" {
		t.Fatalf("run = %+v %v", r.Graph, err)
	}
	// a branch attached: the change is made, so no "planned" line
	if sent := e.sent(); strings.Contains(sent[len(sent)-1], "아직 계획일 뿐이다") {
		t.Errorf("branch prompt says planned:\n%s", sent[len(sent)-1])
	}

	hits := e.fake.Hits.Load()
	turn, err = s.Ask(ctx, e.ws, Input{Question: "문서만 고쳤는데 문제 있어?", Attach: &impact.Input{Kind: impact.KindDiff, Source: "auth", Head: "docs"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := last(done(t, s, e.ws, turn.ThreadID)); got.Answer == nil || got.Answer.Status != StatusNoCode || e.fake.Hits.Load() != hits {
		t.Fatalf("docs only = %+v answer %+v", got, got.Answer)
	}
	// the recent list says so (the first thread, the newest)
	if list, err := s.Threads(ctx, e.ws, 0); err != nil || len(list) == 0 || list[0].ID != turn.ThreadID || list[0].LastStatus != StatusNoCode {
		t.Errorf("threads after docs only = %+v %v", list, err)
	}
	// code changed, but none the map has read: its own answer (not a failure, no AI), and the list says so
	hits = e.fake.Hits.Load()
	turn, err = s.Ask(ctx, e.ws, Input{Question: "이 브랜치 문제 포인트는?", Attach: &impact.Input{Kind: impact.KindDiff, Source: "auth", Head: "scripts"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := last(done(t, s, e.ws, turn.ThreadID)); got.State != StateDone || got.Answer == nil || got.Answer.Status != StatusUnread ||
		!strings.Contains(got.Answer.Message, "1") || e.fake.Hits.Load() != hits {
		t.Fatalf("unread = %+v answer %+v", got, got.Answer)
	}
	if list, err := s.Threads(ctx, e.ws, 0); err != nil || list[0].LastStatus != StatusUnread {
		t.Errorf("threads after unread = %+v %v", list, err)
	}
	if _, err := s.Ask(ctx, e.ws, Input{Question: "x", Attach: &impact.Input{Kind: impact.KindSymbols, Targets: []string{"a"}}}); !errors.Is(err, ErrBadInput) {
		t.Errorf("symbols attached: %v", err)
	}
}

// fakeMac is the Witems request queue: it records requests and reports
// what the test sets.
type fakeMac struct {
	mu    sync.Mutex
	asked []impact.Input
	state MacState
}

func (m *fakeMac) RequestImpact(_ context.Context, _ string, in impact.Input) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = append(m.asked, in)
	return "REQ1", nil
}

func (m *fakeMac) ImpactState(context.Context, string) (MacState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state, nil
}

// TestWitemsCopy: in the Witems app a question with nothing attached is
// answered by the copy itself; an attached branch goes to the Mac, the turn
// shows the Mac's progress and, once the Mac's run is in the copy, the copy
// answers on it (once, however many screens read the thread).
func TestWitemsCopy(t *testing.T) {
	e := newEnv(t)
	gitBranch(t, e) // the Mac's repository (the copy itself does not read it)
	mac := &fakeMac{state: MacState{Stage: "requested", Recent: true}}
	s := e.service(t, false, mac)

	turn, err := s.Ask(ctx, e.ws, Input{Question: "인증 토큰 만료 시간을 바꾸면 어디가 깨질까?"})
	if err != nil {
		t.Fatal(err)
	}
	if got := last(done(t, s, e.ws, turn.ThreadID)); got.State != StateDone || got.Answer.Status != impact.SummaryOK || len(mac.asked) != 0 {
		t.Fatalf("question only = %+v (mac asked %d)", got, len(mac.asked))
	}

	attach := &impact.Input{Kind: impact.KindDiff, Source: "auth", Head: "feature"}
	turn, err = s.Ask(ctx, e.ws, Input{Question: "이 브랜치 문제 포인트는?", Prediction: "토큰", Attach: attach})
	if err != nil || turn.State != StateMac || turn.RequestID != "REQ1" || len(mac.asked) != 1 || mac.asked[0].Head != "feature" {
		t.Fatalf("attached = %+v %v %+v", turn, err, mac.asked)
	}
	th := done(t, s, e.ws, turn.ThreadID)
	if w := last(th); w.State != StateMac || w.Mac == nil || w.Mac.Stage != "requested" || !w.Mac.Recent {
		t.Fatalf("waiting = %+v", w)
	}

	// The Mac analyses with its own git and uploads the run into the copy.
	run, err := impact.Create(ctx, e.ws.DB(), e.ws.ID, impact.Input{Kind: impact.KindDiff, Source: "auth", Base: "main", Head: "feature", NoLLM: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := impact.Execute(ctx, e.ws.DB(), nil, run.ID); err != nil {
		t.Fatal(err)
	}
	mac.state = MacState{Stage: "done", RunID: run.ID}
	hits := e.fake.Hits.Load()
	for range 3 {
		if _, err := s.Thread(ctx, e.ws, th.ID); err != nil {
			t.Fatal(err)
		}
	}
	th = done(t, s, e.ws, th.ID)
	if got := last(th); got.State != StateDone || got.RunID != run.ID || got.Answer == nil || got.Answer.Status != impact.SummaryOK {
		t.Fatalf("answered on the Mac's run = %+v", got)
	}
	if n := e.fake.Hits.Load() - hits; n != 1 {
		t.Errorf("the Mac's run was answered %d times", n)
	}

	// The Mac could not analyse it: the turn says so.
	turn, err = s.Ask(ctx, e.ws, Input{Question: "다른 브랜치는?", Attach: &impact.Input{Kind: impact.KindDiff, Source: "auth", Head: "docs"}})
	if err != nil {
		t.Fatal(err)
	}
	mac.state = MacState{Stage: "failed", Error: "브랜치가 없어요"}
	if got := last(done(t, s, e.ws, turn.ThreadID)); got.State != StateFailed || !strings.Contains(got.Error, "브랜치가 없어요") {
		t.Fatalf("mac failed = %+v", got)
	}

	// The Mac finished, but its run failed (it uploads the failed run): the turn
	// shows the run's own reason, not "something went wrong".
	turn, err = s.Ask(ctx, e.ws, Input{Question: "없는 브랜치는?", Attach: &impact.Input{Kind: impact.KindDiff, Source: "auth", Head: "nope"}})
	if err != nil {
		t.Fatal(err)
	}
	bad, err := impact.Create(ctx, e.ws.DB(), e.ws.ID, impact.Input{Kind: impact.KindDiff, Source: "auth", Base: "main", Head: "nope", NoLLM: true})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = impact.Execute(ctx, e.ws.DB(), nil, bad.ID) // fails: the branch does not exist
	if r, err := impact.Get(ctx, e.ws.DB(), bad.ID); err != nil || r.State != impact.StateFailed || r.ErrorMessage == "" {
		t.Fatalf("bad run = %+v %v", r, err)
	}
	mac.state = MacState{Stage: "done", RunID: bad.ID}
	done(t, s, e.ws, turn.ThreadID) // this read sees the Mac done and starts the answer
	got := last(done(t, s, e.ws, turn.ThreadID))
	r, _ := impact.Get(ctx, e.ws.DB(), bad.ID)
	if got.State != StateFailed || !strings.Contains(got.Error, i18n.T("srv.impactask.mac_failed")) || !strings.Contains(got.Error, r.ErrorMessage) {
		t.Fatalf("mac run failed = %+v (run message %q)", got, r.ErrorMessage)
	}
}

// TestFollowUpNarrows: "… 는 빼고" in a follow-up leaves that target out of
// the turn — its targets and a new impact analysis — and the turn says what it
// left out; the answer is in the question's language (Korean here, English
// for an English question).
func TestFollowUpNarrows(t *testing.T) {
	e := newEnv(t)
	s := e.service(t, false, nil)
	two := []Target{
		{Key: "auth:src/auth/token.ts#createAuthToken", Label: "auth:src/auth/token.ts#createAuthToken"},
		{Key: "auth:src/lib/schema.ts", Label: "auth:src/lib/schema.ts"},
	}
	turn, err := s.Ask(ctx, e.ws, Input{Question: "인증 토큰 만료 시간을 바꾸면 어디가 깨질까?", Targets: two})
	if err != nil {
		t.Fatal(err)
	}
	first := last(done(t, s, e.ws, turn.ThreadID))
	if len(first.Targets) < 2 || first.State != StateDone {
		t.Fatalf("need two targets to leave one out: %+v", first.Targets)
	}
	if sys := e.fake.LastSystem(); !strings.Contains(sys, "Write the output in Korean (한국어).") {
		t.Errorf("a Korean question is not answered in Korean:\n%s", sys)
	}
	gone := first.Targets[len(first.Targets)-1]
	stem := strings.TrimSuffix(targetPath(gone.Key)[strings.LastIndex(targetPath(gone.Key), "/")+1:], ".ts")
	turn, err = s.Ask(ctx, e.ws, Input{ThreadID: turn.ThreadID, Question: stem + " 파일은 빼고, 문제 포인트를 알려 줘"})
	if err != nil || turn.State != StateAnalyzing || len(turn.Targets) != len(first.Targets)-1 {
		t.Fatalf("follow-up = %+v %v", turn, err)
	}
	th := done(t, s, e.ws, turn.ThreadID)
	got := last(th)
	if got.State != StateDone || got.RunID == "" || got.RunID == first.RunID || slices.Contains(runTargets(t, e.ws, got.RunID), gone.Key) {
		t.Fatalf("narrowed turn = %+v", got)
	}
	if len(got.LeftOut) != 1 || got.LeftOut[0] != gone.name() || len(th.Turns[0].LeftOut) != 0 {
		t.Errorf("left out = %v (first %v)", got.LeftOut, th.Turns[0].LeftOut)
	}
	// a follow-up that names nothing to leave out answers on the same analysis
	turn, err = s.Ask(ctx, e.ws, Input{ThreadID: turn.ThreadID, Question: "테스트는 뭘 봐야 해?"})
	if err != nil || turn.State != StateAnswering || turn.RunID != got.RunID {
		t.Fatalf("plain follow-up = %+v %v", turn, err)
	}
	s.Wait()

	turn, err = s.Ask(ctx, e.ws, Input{Question: "What breaks if the auth token expiry changes?", Targets: first.Targets})
	if err != nil {
		t.Fatal(err)
	}
	done(t, s, e.ws, turn.ThreadID)
	if sys := e.fake.LastSystem(); !strings.Contains(sys, "Write the output in English.") {
		t.Errorf("an English question is not answered in English:\n%s", sys)
	}
}
