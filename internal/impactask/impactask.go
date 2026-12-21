// Package impactask is 변경 영향 묻기 (2026-12-09 owner: "브랜치를 찝어서 '이
// 브랜치에서 내가 한 게 어디에 영향이 가고 문제 포인트는 어디지?'", "이런 기능을
// 이렇게 바꾸면 무슨 문제가 생길 수 있을까?"). One question in plain words, with
// a branch or a pull request attached or not:
//
//   - attached: the impact analysis of that diff (internal/impact);
//   - not attached: the features and code the question is about (Find:
//     internal/ask's search and pack, the feature names), then the impact
//     analysis of those as symbols targets;
//
// then an answer to the question on that result (impact.Answer: where it
// reaches, problem points, tests to check, whom to ask, each sentence with
// its evidence, through egress — consent and redaction). Without AI (no
// provider, no consent) the turn ends with the deterministic result and the
// reason. A follow-up in the same thread ("결제 쪽은 빼고") answers again on the
// same analysis with the conversation so far.
//
// In the Witems app a full copy has no git repository: an attached branch or
// pull request goes to the Mac's queue (Mac, internal/witems
// impact_requests.go) and the turn waits; when the Mac's run arrives in the
// copy, the copy answers on it.
//
// Threads and turns live in the app database (atlas.db, migration 005), not
// the workspace one: the Witems copy's workspace database is replaced by
// each full copy from the Mac.
package impactask

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/coverage"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/workspace"
)

// Turn states.
const (
	StateFinding   = "finding"   // looking for the features and code of the question
	StateAnalyzing = "analyzing" // the impact analysis runs
	StateMac       = "mac"       // Witems: the Mac analyses the attached branch or PR
	StateAnswering = "answering" // the answer is being written
	StateDone      = "done"
	StateFailed    = "failed"
)

// Answer statuses besides impact's summary statuses (ok, disabled,
// consent_required, budget, unavailable, error).
const (
	StatusNoCode   = "no_code"   // the attached change touched no code
	StatusUnread   = "unread"    // the attached change touched code the map has not read
	StatusNoTarget = "no_target" // nothing in the question was found
)

var (
	// ErrBadInput is a question this service does not take (400).
	ErrBadInput = errors.New("bad question")
	// ErrTurnBusy: [다시 시도] on a turn that is not a failed one any more —
	// another window started it again first, or it has its answer (409).
	ErrTurnBusy = errors.New("turn is not a failed one")
	// ErrNotFound is an unknown thread (404).
	ErrNotFound = errors.New("impact thread not found")
)

// maxQuestion bounds a question (runes); titleRunes is a thread's title.
const (
	maxQuestion = 2000
	titleRunes  = 80
	historyMax  = 3
	// stale: a turn still working after this long was cut (the server stopped).
	stale       = 30 * time.Minute
	turnTimeout = 15 * time.Minute
)

// Input is POST /impact/ask.
type Input struct {
	ThreadID   string `json:"threadId,omitempty"`
	Question   string `json:"question"`
	Prediction string `json:"prediction,omitempty"`
	// Attach is a branch (diff) or pull request (pr) to analyse.
	Attach *impact.Input `json:"attach,omitempty"`
	// Targets, when present, are the targets to analyse (what Find gave,
	// minus the ones taken off with ✕); absent, they are found again.
	Targets []Target `json:"targets,omitempty"`
}

// Sentence is one verified sentence of an answer and its evidence numbers.
type Sentence struct {
	Section string `json:"section"`        // decide | impact | risk | test | people
	Area    string `json:"area,omitempty"` // short business name of the place (answer map label)
	// Headline is the model's short version of Text for a card line; older
	// answers have none (the screen cuts Text instead).
	Headline string `json:"headline,omitempty"`
	Text     string `json:"text"`
	Grade    string `json:"grade"`
	Refs     []int  `json:"refs"`
	// Change: what the place does now, after the change, and what to do;
	// older answers have none.
	Change *impact.Change `json:"change,omitempty"`
}

// Ref is a numbered piece of evidence of an answer.
type Ref struct {
	N     int    `json:"n"`
	Node  string `json:"node"`
	Label string `json:"label"`
	// Line and Code are the lines of the place the model read (numbered,
	// masked); none for a person, a card or a file not kept in the index.
	Line int    `json:"line,omitempty"`
	Code string `json:"code,omitempty"`
}

// Answer is what a turn says. Without AI it has a status and a reason only
// (the targets and the analysis are still shown).
type Answer struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	// Reason says why AI was not used (NoAI*), so the screen links the setting to change.
	Reason   string           `json:"reason,omitempty"`
	Items    []Sentence       `json:"items"`
	Evidence []Ref            `json:"evidence"`
	Removed  []impact.Removed `json:"removed"`
	// Said are the files saying the question's words that the analysis did
	// not show as reached, best first (a planned change only): candidates,
	// not found impact. Turn.Places shows them.
	Said []SaidFile `json:"said,omitempty"`
}

// SaidFile is a file saying the question's words.
type SaidFile struct {
	Source string `json:"source"`
	Path   string `json:"path"`
}

// Turn is one question of a thread and how far it got.
type Turn struct {
	ID          string        `json:"id"`
	ThreadID    string        `json:"threadId"`
	WorkspaceID string        `json:"workspaceId"`
	Question    string        `json:"question"`
	Prediction  string        `json:"prediction,omitempty"`
	Attach      *impact.Input `json:"attach,omitempty"`
	AttachLabel string        `json:"attachLabel,omitempty"`
	Targets     []Target      `json:"targets"`
	Found       bool          `json:"found"` // the targets were found in the question
	RunID       string        `json:"runId,omitempty"`
	RequestID   string        `json:"requestId,omitempty"`
	// Mac is the Mac's progress of a StateMac turn (read, not stored).
	Mac *MacState `json:"mac,omitempty"`
	// LeftOut names the previous turn's targets this turn analyzes without
	// (✕ or "leave out …" in a follow-up; read, not stored).
	LeftOut   []string `json:"leftOut,omitempty"`
	State     string   `json:"state"`
	Answer    *Answer  `json:"answer,omitempty"`
	Error     string   `json:"error,omitempty"`
	CreatedAt string   `json:"createdAt"` // its place in the thread
	// StartedAt is when it last started work: its creation, or its last
	// [다시 시도] (which keeps its place).
	StartedAt  string `json:"startedAt,omitempty"`
	FinishedAt string `json:"finishedAt,omitempty"`
	// Coverage is what code the turn's analysis read and did not (a done
	// turn with a run; read, not stored).
	Coverage *coverage.Coverage `json:"coverage,omitempty"`
	// Flow is how the answer's areas hang off the changed code (a done turn
	// with an answer and a run; read, not stored).
	Flow *Flow `json:"flow,omitempty"`
	// Owners is whom to talk to about the answer's problems (a done turn
	// with an answer and a run; read, not stored).
	Owners *Owners `json:"owners,omitempty"`
	// Places is every place the change reaches, file by file (a done turn
	// with a run; read, not stored).
	Places *Places `json:"places,omitempty"`
}

// Thread is a conversation; Turns oldest first (empty in lists).
type Thread struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Title       string `json:"title"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
	TurnCount   int    `json:"turnCount"`
	// LastState is the newest turn's state (lists).
	LastState string `json:"lastState,omitempty"`
	// LastStatus is the newest turn's answer status (lists: no_code shows as "No code change").
	LastStatus string `json:"lastStatus,omitempty"`
	Turns      []Turn `json:"turns,omitempty"`
}

// MacState is a request to the Mac as a turn shows it.
type MacState struct {
	Stage string `json:"stage"` // requested | received | analyze | upload | done | failed
	RunID string `json:"-"`
	Error string `json:"error,omitempty"`
	// Recent: a Mac asked for requests lately (an older collector never answers them).
	Recent bool `json:"recent"`
}

// Mac sends branch and pull request analyses to the Mac (Witems app mode).
type Mac interface {
	RequestImpact(ctx context.Context, workspaceID string, in impact.Input) (requestID string, err error)
	ImpactState(ctx context.Context, requestID string) (MacState, error)
}

// Service answers questions. Client gives the workspace's model client
// (nil: no AI); Mac is nil outside the Witems app.
type Service struct {
	M      *workspace.Manager
	Client func(ws *workspace.Workspace) (*egress.Client, error)
	Mac    Mac

	wg sync.WaitGroup
}

// Wait waits for the turns being worked on (tests, shutdown).
func (s *Service) Wait() { s.wg.Wait() }

func bad(key string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadInput, i18n.T(key, args...))
}

// Ask stores a turn and works on it in the background; the screen reads the
// thread until the turn is done or failed.
func (s *Service) Ask(ctx context.Context, ws *workspace.Workspace, in Input) (Turn, error) {
	q := strings.TrimSpace(in.Question)
	if q == "" {
		return Turn{}, bad("srv.impactask.bad.empty")
	}
	if utf8.RuneCountInString(q) > maxQuestion {
		return Turn{}, bad("srv.impactask.bad.long", maxQuestion)
	}
	if in.Attach != nil {
		if in.Attach.Kind != impact.KindDiff && in.Attach.Kind != impact.KindPR {
			return Turn{}, bad("srv.impactask.bad.attach")
		}
		a := *in.Attach
		a.Couplings, a.Prediction, a.NoLLM = nil, "", false
		if err := a.Validate(); err != nil {
			return Turn{}, err
		}
		in.Attach = &a
	}
	if in.Targets != nil && in.Attach == nil && len(in.Targets) == 0 {
		return Turn{}, bad("srv.impactask.bad.no_targets")
	}
	if len(in.Targets) > MaxTargets {
		in.Targets = in.Targets[:MaxTargets]
	}
	app, err := s.M.AppDB()
	if err != nil {
		return Turn{}, err
	}
	now := id.Now()
	t := Turn{ID: id.New(), WorkspaceID: ws.ID, Question: q, Prediction: strings.TrimSpace(in.Prediction), Attach: in.Attach, Targets: []Target{}, CreatedAt: now}
	if in.ThreadID == "" {
		t.ThreadID = id.New()
		if _, err := app.ExecContext(ctx, `INSERT INTO impact_threads (id, workspace_id, title, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			t.ThreadID, ws.ID, title(q), now, now); err != nil {
			return Turn{}, fmt.Errorf("insert impact thread: %w", err)
		}
	} else {
		th, err := s.thread(ctx, app, ws.ID, in.ThreadID)
		if err != nil {
			return Turn{}, err
		}
		t.ThreadID = th.ID
	}
	switch {
	case in.Attach != nil:
		t.State = StateAnalyzing
	case in.Targets != nil:
		t.State, t.Targets = StateAnalyzing, in.Targets
	default:
		t.State = StateFinding
		if prev, ok, err := lastAnalysis(ctx, app, t.ThreadID); err != nil {
			return Turn{}, err
		} else if ok { // a follow-up: the same analysis, answered again
			t.State, t.Targets, t.Found, t.Attach, t.RunID = StateAnswering, prev.Targets, prev.Found, prev.Attach, prev.RunID
			if keep, changed := narrow(q, prev.Targets); changed && prev.Attach == nil {
				// "결제 쪽은 빼고": the targets it leaves out go, and the analysis runs again on the rest.
				t.State, t.Targets, t.RunID = StateAnalyzing, keep, ""
			} else if _, err := impact.Get(ctx, ws.DB(), prev.RunID); errors.Is(err, impact.ErrNotFound) {
				// The run is gone (a Witems full copy replaced the workspace DB): analyze the same targets again.
				t.State, t.RunID = StateAnalyzing, ""
			} else if err != nil {
				return Turn{}, err
			}
		}
	}
	if t.State == StateAnalyzing && t.Attach != nil && s.Mac != nil {
		reqID, err := s.Mac.RequestImpact(ctx, ws.ID, *t.Attach)
		if err != nil {
			return Turn{}, err
		}
		t.State, t.RequestID = StateMac, reqID
	}
	if err := insertTurn(ctx, app, t); err != nil {
		return Turn{}, err
	}
	if _, err := app.ExecContext(ctx, `UPDATE impact_threads SET updated_at = ? WHERE id = ?`, now, t.ThreadID); err != nil {
		return Turn{}, fmt.Errorf("touch impact thread: %w", err)
	}
	if t.State != StateMac {
		s.work(ctx, ws, app, t)
	}
	s.label(ctx, ws, &t)
	return t, nil
}

// work goes on with a turn in the background (the request returns at once).
func (s *Service) work(ctx context.Context, ws *workspace.Workspace, app *sql.DB, t Turn) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), turnTimeout)
		defer cancel()
		if err := s.run(ctx, ws, app, t); err != nil {
			log.Printf("impactask: turn %s: %v", t.ID, err)
			msg := i18n.T("srv.impactask.failed")
			var se screenError
			switch {
			case errors.As(err, &se):
				msg = string(se)
			case errors.Is(err, llm.ErrBusy), errors.Is(err, llm.ErrLimit), errors.Is(err, llm.ErrUnavailable):
				msg = llm.FailMessage(err) // the raw text is in the log above
			}
			if ferr := fail(context.WithoutCancel(ctx), app, t.ID, msg); ferr != nil {
				log.Printf("impactask: turn %s: %v", t.ID, ferr)
			}
		}
	}()
}

// run takes a turn from its state to done (or failed with a screen line).
func (s *Service) run(ctx context.Context, ws *workspace.Workspace, app *sql.DB, t Turn) error {
	db := ws.DB()
	if t.State == StateFinding {
		found, err := Find(ctx, db, ws.ID, t.Question)
		if err != nil {
			return err
		}
		t.Targets, t.Found = found, true
		if len(found) == 0 {
			return finish(ctx, app, t.ID, &Answer{Status: StatusNoTarget, Message: i18n.T("srv.impactask.no_target"), Items: []Sentence{}, Evidence: []Ref{}, Removed: []impact.Removed{}})
		}
		t.State = StateAnalyzing
		if err := save(ctx, app, t); err != nil {
			return err
		}
	}
	if t.State == StateAnalyzing {
		in := impact.Input{Kind: impact.KindSymbols, Prediction: t.Prediction, NoLLM: true}
		if t.Attach != nil {
			in = *t.Attach
			in.Prediction, in.NoLLM = t.Prediction, true
		} else {
			for _, x := range t.Targets {
				in.Targets = append(in.Targets, x.Key)
			}
			in.HintSymbolIDs = Hints(ctx, db, t.Question)
		}
		r, err := impact.Create(ctx, db, ws.ID, in)
		if err != nil {
			return fail(ctx, app, t.ID, describe(err))
		}
		t.RunID = r.ID
		if t.Attach != nil { // the base the run compared with (the default branch when left empty)
			a := r.Input
			a.Prediction, a.NoLLM = "", false
			t.Attach = &a
		}
		if err := save(ctx, app, t); err != nil {
			return err
		}
		r, err = impact.Execute(ctx, db, nil, r.ID)
		if err != nil {
			return err
		}
		if r.State == impact.StateFailed {
			return fail(ctx, app, t.ID, r.ErrorMessage)
		}
		t.State = StateAnswering
		if err := save(ctx, app, t); err != nil {
			return err
		}
	}
	a, err := s.answer(ctx, ws, app, t)
	if err != nil {
		return err
	}
	return finish(ctx, app, t.ID, a)
}

// answer answers the question on the turn's run.
func (s *Service) answer(ctx context.Context, ws *workspace.Workspace, app *sql.DB, t Turn) (*Answer, error) {
	r, err := impact.Get(ctx, ws.DB(), t.RunID)
	if err != nil {
		return nil, err
	}
	if r.State == impact.StateFailed { // the Mac's analysis failed: say why, not "something went wrong"
		return nil, screenError(i18n.T("srv.impactask.mac_failed") + " — " + r.ErrorMessage)
	}
	if r.Graph == nil {
		return nil, fmt.Errorf("run %s has no result", r.ID)
	}
	if nc := r.Graph.NoCodeChange; nc != nil && nc.Unread > 0 {
		return &Answer{Status: StatusUnread, Message: i18n.T("srv.impactask.unread", nc.Unread), Items: []Sentence{}, Evidence: []Ref{}, Removed: []impact.Removed{}}, nil
	}
	if r.Graph.NoCodeChange != nil {
		return &Answer{Status: StatusNoCode, Message: i18n.T("srv.impactask.no_code"), Items: []Sentence{}, Evidence: []Ref{}, Removed: []impact.Removed{}}, nil
	}
	var client *egress.Client
	if s.Client != nil {
		if client, err = s.Client(ws); err != nil {
			return nil, err
		}
	}
	var said []evidence.Evidence
	if t.Attach == nil { // a planned change named in words: the files saying them
		if said, err = Said(ctx, ws.DB(), ws.ID, t.Question, *r.Graph); err != nil {
			log.Printf("impact ask: files saying the words: %v", err) // the graph answer stands alone
		}
	}
	files := make([]SaidFile, len(said))
	for i, ev := range said {
		files[i] = SaidFile{Source: ev.Locator.Repo, Path: ev.Locator.Path}
	}
	if client == nil {
		return noAI(ctx, ws.DB(), &Answer{Status: impact.SummaryDisabled, Items: []Sentence{}, Evidence: []Ref{}, Removed: []impact.Removed{}, Said: files})
	}
	history, err := history(ctx, app, t)
	if err != nil {
		return nil, err
	}
	screen := outlang.EN
	if i18n.Current() == i18n.Korean {
		screen = outlang.KO
	}
	var vals impact.Values
	if t.Attach == nil { // a planned change named in words: what its values reach
		if reach, err := ask.Reach(ctx, ws.DB(), ws.ID, t.Question); err != nil {
			log.Printf("impact ask: value places: %v", err) // the graph answer stands alone
		} else {
			vals = impact.Values{Literal: reach.Literal, Column: reach.Column, Table: reach.Table, Sibling: reach.Sibling, Code: reach.Code, Kinds: valueKinds(reach.Kinds)}
		}
	}
	vals.Said = said[:min(len(said), saidRead)]
	a := toAnswer(impact.AnswerWith(ctx, ws.DB(), client, *r.Graph, t.Question, history, t.Attach == nil, screen, vals))
	a.Said = files
	return noAI(ctx, ws.DB(), a)
}

// saidRead: the files saying the question's words the model reads.
const saidRead = 10

// Said is the code of the files saying the question's words that g does not
// show as reached: the ones it folded away (Graph.More) are named again here,
// since the screen only counts them.
func Said(ctx context.Context, db *sql.DB, workspaceID, question string, g impact.Graph) ([]evidence.Evidence, error) {
	shown := map[string]bool{}
	for _, list := range [][]impact.Node{g.Seeds, g.Nodes} {
		for _, n := range list {
			shown[n.Source+"\x00"+n.Path] = true
		}
	}
	return ask.Said(ctx, db, workspaceID, question, func(source, path string) bool { return shown[source+"\x00"+path] })
}

// valueKinds names ask's kinds of value places in impact's words.
func valueKinds(kinds []string) []string {
	out := make([]string, len(kinds))
	for i, k := range kinds {
		switch k {
		case ask.ValuePrecedent:
			out[i] = impact.ValuePrecedent
		case ask.ValueRegistry:
			out[i] = impact.ValueRegistry
		case ask.ValueLiteral:
			out[i] = impact.ValueLiteral
		}
	}
	return out
}

// Why AI was not used (Answer.Reason).
const (
	NoAIProvider = "no_provider" // no provider chosen
	NoAIEnv      = "env_off"     // the environment turns it off (ATLAS_LLM_PROVIDER…=none)
	NoAIPoint    = "point_off"   // the 영향 설명 (L7) switch is off
	NoAIConsent  = "no_consent"  // sending out not agreed to
	NoAIBudget   = "budget"      // today's limit reached
)

// noAI fills the reason of an answer AI could not write, read from the
// workspace's settings (a disabled call does not say whether the provider or
// the 영향 설명 switch is off).
func noAI(ctx context.Context, db *sql.DB, a *Answer) (*Answer, error) {
	switch a.Status {
	case impact.SummaryNoConsent:
		a.Reason = NoAIConsent
	case impact.SummaryBudget:
		a.Reason = NoAIBudget
	case impact.SummaryDisabled:
		st, err := egress.Load(ctx, db)
		if err != nil {
			return nil, err
		}
		switch {
		case st.EnvOff(llm.L7):
			a.Reason = NoAIEnv
		case st.Effective() == llm.ProviderNone:
			a.Reason = NoAIProvider
		default:
			a.Reason = NoAIPoint
		}
	default:
		return a, nil
	}
	a.Message = i18n.T("srv.impactask.noai." + a.Reason)
	return a, nil
}

// toAnswer numbers the evidence in the order the sentences cite it and
// says why there is no answer in the screen's words.
func toAnswer(sum impact.Summary) *Answer {
	a := &Answer{Status: sum.Status, Message: sum.Message, Items: []Sentence{}, Evidence: []Ref{}, Removed: sum.Removed}
	if a.Removed == nil {
		a.Removed = []impact.Removed{}
	}
	num := map[string]int{} // by label: the same file or person cited twice (a node and its "no test" line) is one number
	for _, it := range sum.Items {
		x := Sentence{Section: it.Section, Area: it.Area, Headline: it.Headline, Text: it.Text, Grade: it.Grade, Refs: []int{}, Change: it.Change}
		if x.Section == "" {
			x.Section = impact.SectionImpact
		}
		for _, node := range it.Nodes {
			key := sum.Labels[node]
			if key == "" {
				key = "\x00" + node
			}
			n, ok := num[key]
			if !ok {
				n = len(a.Evidence) + 1
				num[key] = n
				a.Evidence = append(a.Evidence, Ref{N: n, Node: node, Label: sum.Labels[node], Line: sum.Spans[node].Line, Code: sum.Spans[node].Text})
			}
			if !slices.Contains(x.Refs, n) {
				x.Refs = append(x.Refs, n)
			}
		}
		a.Items = append(a.Items, x)
	}
	return a
}

// screenError is a turn failure whose text is the screen line itself.
type screenError string

func (e screenError) Error() string { return string(e) }

// describe is the screen line of an analysis that could not start.
func describe(err error) string {
	if errors.Is(err, impact.ErrBadInput) || errors.Is(err, impact.ErrNoSnapshot) {
		_, msg := impact.DescribeError(err.Error())
		return msg
	}
	return i18n.T("srv.impactask.failed")
}

func title(q string) string {
	q = strings.Join(strings.Fields(q), " ")
	if utf8.RuneCountInString(q) <= titleRunes {
		return q
	}
	return string([]rune(q)[:titleRunes-1]) + "…"
}

// Threads lists a workspace's threads, most recent first.
func (s *Service) Threads(ctx context.Context, ws *workspace.Workspace, limit int) ([]Thread, error) {
	app, err := s.M.AppDB()
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 20
	}
	rows, err := app.QueryContext(ctx, `SELECT t.id, t.workspace_id, t.title, t.created_at, t.updated_at,
		(SELECT COUNT(*) FROM impact_turns u WHERE u.thread_id = t.id),
		COALESCE((SELECT u.state FROM impact_turns u WHERE u.thread_id = t.id ORDER BY u.created_at DESC, u.id DESC LIMIT 1), ''),
		COALESCE((SELECT json_extract(u.answer_json, '$.status') FROM impact_turns u WHERE u.thread_id = t.id ORDER BY u.created_at DESC, u.id DESC LIMIT 1), '')
		FROM impact_threads t WHERE t.workspace_id = ? ORDER BY t.updated_at DESC, t.id DESC LIMIT ?`, ws.ID, limit)
	if err != nil {
		return nil, fmt.Errorf("read impact threads: %w", err)
	}
	defer rows.Close()
	out := []Thread{}
	for rows.Next() {
		var th Thread
		if err := rows.Scan(&th.ID, &th.WorkspaceID, &th.Title, &th.CreatedAt, &th.UpdatedAt, &th.TurnCount, &th.LastState, &th.LastStatus); err != nil {
			return nil, err
		}
		out = append(out, th)
	}
	return out, rows.Err()
}

// Thread is a thread with its turns. A turn waiting for the Mac moves on
// here: its progress is read, and the answer starts once the Mac's run is in.
func (s *Service) Thread(ctx context.Context, ws *workspace.Workspace, threadID string) (Thread, error) {
	app, err := s.M.AppDB()
	if err != nil {
		return Thread{}, err
	}
	th, err := s.thread(ctx, app, ws.ID, threadID)
	if err != nil {
		return th, err
	}
	th.Turns, err = turns(ctx, app, th.ID)
	if err != nil {
		return th, err
	}
	th.TurnCount = len(th.Turns)
	seen := map[string]*coverage.Coverage{}
	graphs := map[string]*impact.Graph{}
	for i := range th.Turns {
		t := &th.Turns[i]
		if t.State == StateMac {
			if err := s.advance(ctx, ws, app, t); err != nil {
				return th, err
			}
		} else if t.cut() {
			t.State, t.Error = StateFailed, i18n.T("srv.impactask.stale")
		}
		s.label(ctx, ws, t)
		if err := turnCoverage(ctx, ws.DB(), t, seen); err != nil {
			return th, err
		}
		if err := turnFlow(ctx, ws.DB(), t, graphs); err != nil {
			return th, err
		}
		if err := turnOwners(ctx, ws.DB(), t, graphs); err != nil {
			return th, err
		}
		if err := turnPlaces(ctx, ws.DB(), t, graphs); err != nil {
			return th, err
		}
		if i > 0 {
			t.LeftOut = leftOut(th.Turns[i-1], *t)
		}
	}
	if n := len(th.Turns); n > 0 {
		th.LastState = th.Turns[n-1].State
	}
	return th, nil
}

// leftOut names the targets of prev that t analyzes without (both on targets, not an attached diff).
func leftOut(prev, t Turn) []string {
	if prev.Attach != nil || t.Attach != nil || len(t.Targets) == 0 {
		return nil
	}
	keep := map[string]bool{}
	for _, x := range t.Targets {
		keep[x.Key] = true
	}
	var out []string
	for _, x := range prev.Targets {
		if !keep[x.Key] {
			out = append(out, x.name())
		}
	}
	return out
}

// advance reads the Mac's progress of a turn; when the run arrived the turn
// goes on to its answer (one reader wins: the state changes only from mac).
func (s *Service) advance(ctx context.Context, ws *workspace.Workspace, app *sql.DB, t *Turn) error {
	if s.Mac == nil {
		t.State, t.Error = StateFailed, i18n.T("srv.impactask.stale")
		return nil
	}
	st, err := s.Mac.ImpactState(ctx, t.RequestID)
	if err != nil {
		t.State, t.Error = StateFailed, i18n.T("srv.impactask.mac_gone")
		return fail(ctx, app, t.ID, t.Error)
	}
	t.Mac = &st
	switch st.Stage {
	case "failed":
		msg := i18n.T("srv.impactask.mac_failed")
		if st.Error != "" {
			msg += " — " + st.Error
		}
		t.State, t.Error = StateFailed, msg
		return fail(ctx, app, t.ID, msg)
	case "done":
		res, err := app.ExecContext(ctx, `UPDATE impact_turns SET state = ?, run_id = ? WHERE id = ? AND state = ?`, StateAnswering, st.RunID, t.ID, StateMac)
		if err != nil {
			return fmt.Errorf("impact turn from the Mac: %w", err)
		}
		t.State, t.RunID = StateAnswering, st.RunID
		if n, _ := res.RowsAffected(); n == 1 {
			s.work(ctx, ws, app, *t)
		}
	}
	return nil
}

// label names the attached branch or PR by its source's name.
func (s *Service) label(ctx context.Context, ws *workspace.Workspace, t *Turn) {
	if t.Attach == nil {
		return
	}
	names, err := impact.SourceNames(ctx, ws.DB())
	if err != nil {
		log.Printf("impactask: source names: %v", err)
	}
	t.AttachLabel = t.Attach.LabelIn(names)
}

func olderThan(at string, d time.Duration) bool {
	t, err := time.Parse(time.RFC3339Nano, at)
	return err == nil && time.Since(t) > d
}

// history is the thread's earlier answered turns (the last few), oldest first.
func history(ctx context.Context, app *sql.DB, t Turn) ([]impact.Exchange, error) {
	list, err := turns(ctx, app, t.ThreadID)
	if err != nil {
		return nil, err
	}
	out := []impact.Exchange{}
	for _, x := range list {
		if x.ID == t.ID || x.State != StateDone || x.CreatedAt > t.CreatedAt {
			continue
		}
		if x.Answer != nil && failedAnswer(x.Answer.Status) {
			continue // the model call failed: no answer to build on, the question stays open
		}
		ex := impact.Exchange{Question: x.Question}
		if x.Answer != nil {
			for _, it := range x.Answer.Items {
				ex.Answer = append(ex.Answer, it.Text)
			}
		}
		out = append(out, ex)
	}
	if len(out) > historyMax {
		out = out[len(out)-historyMax:]
	}
	return out, nil
}

// encode is a JSON column value (NULL for nil).
func encode(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if string(b) == "null" {
		return nil, nil
	}
	return string(b), nil
}
