package ask

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/coverage"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
)

// Event types sent while answering (the SSE events of POST …/ask).
const (
	EventStatus   = "status"   // {phase: searching | writing | verifying | reading}
	EventPack     = "pack"     // {threadId, turnId, pack, coverage?}
	EventDelta    = "delta"    // {index, claim} — one verified claim
	EventDraft    = "draft"    // {answer} — the first answer, while code is read for what it left open
	EventVerified = "verified" // {threadId, turnId, answer, pack}
)

// Phases of EventStatus.
const (
	PhaseSearching = "searching"
	PhaseWriting   = "writing"
	PhaseVerifying = "verifying"
	PhaseReading   = "reading" // the first answer is shown; code is read for what it left open
)

// Event is one progress event.
type Event struct {
	Type string
	Data any
}

// MaxQuestionRunes bounds a question.
const MaxQuestionRunes = 2000

// ErrInvalid wraps rejected input (empty or too long question).
var ErrInvalid = errors.New("invalid input")

// Engine answers questions of one workspace.
type Engine struct {
	DB          *sql.DB
	WorkspaceID string
	// LLM sends L6 calls; nil answers with the evidence pack only.
	LLM *egress.Client
}

// Input is one question.
type Input struct {
	ThreadID   string // empty = a new thread
	Question   string
	Prediction string // the user's guess, written before seeing the answer (optional)
	NoLLM      bool   // answer with the pack only
	NoSave     bool   // do not store the thread / turn (CLI trials)
	// Retry is a failed turn (mode error) of ThreadID this question asks
	// again: the new turn takes its place. Two retries of it at once: the
	// second is ErrRetrying.
	Retry string
}

// Ask builds the pack, answers (or not), verifies, records the prediction
// diff and stores the turn, emitting events in order: status, pack, status,
// delta…, verified. A model failure is returned as an error after the turn
// (mode error, with its pack) is stored.
func (e *Engine) Ask(ctx context.Context, in Input, emit func(Event)) (Turn, error) {
	q := strings.TrimSpace(in.Question)
	if q == "" || utf8.RuneCountInString(q) > MaxQuestionRunes {
		return Turn{}, fmt.Errorf("%w: a question of 1–%d characters is required", ErrInvalid, MaxQuestionRunes)
	}
	t := Turn{ID: id.New(), ThreadID: in.ThreadID, Question: q, Prediction: strings.TrimSpace(in.Prediction), CreatedAt: id.Now()}
	if err := e.thread(ctx, &t, in.NoSave); err != nil {
		return Turn{}, err
	}
	// A retry holds its failed turn first (before any event), so a second
	// retry of it at once is refused instead of storing a second new turn.
	claim := ""
	if in.Retry != "" && !in.NoSave {
		c, err := claimFailedTurn(ctx, e.DB, t.ThreadID, in.Retry)
		if err != nil {
			return Turn{}, err
		}
		claim = c
	}
	stored := false
	defer func() {
		if claim != "" && !stored {
			if err := releaseFailedTurn(context.WithoutCancel(ctx), e.DB, in.Retry, claim); err != nil {
				log.Printf("ask: release retry of %s: %v", in.Retry, err)
			}
		}
	}()
	tm := newStepTimer()
	ctx = withTimer(ctx, tm)
	defer tm.log(t.ID)
	emit(Event{EventStatus, map[string]string{"phase": PhaseSearching}})
	pack, err := BuildPackWith(ctx, e.DB, e.WorkspaceID, q, e.LLM)
	if err != nil {
		return Turn{}, err
	}
	t.Pack = pack
	if t.Coverage, err = coverage.ForSnapshots(ctx, e.DB, splitGroup(pack.SnapshotGroup), time.Now()); err != nil {
		return Turn{}, err
	}
	tm.mark("pack")
	emit(Event{EventPack, map[string]any{"threadId": t.ThreadID, "turnId": t.ID, "pack": pack, "coverage": t.Coverage}})
	answer, used, genErr := e.answer(ctx, in, pack, emit)
	t.Answer, t.Pack = &answer, used
	for i, c := range answer.Claims {
		emit(Event{EventDelta, map[string]any{"index": i, "claim": c}})
	}
	if t.Prediction != "" {
		d := ComparePrediction(t.Prediction, answer, pack)
		t.Answer.Prediction = &d
	}
	if !in.NoSave {
		replace := ""
		if claim != "" {
			replace = in.Retry
		}
		if err := e.store(ctx, t, replace, claim); err != nil {
			return t, errors.Join(genErr, err)
		}
		stored = true
	}
	if genErr != nil {
		return t, genErr
	}
	// pack again: the code read to settle unknowns adds items the answer cites
	emit(Event{EventVerified, map[string]any{"threadId": t.ThreadID, "turnId": t.ID, "answer": t.Answer, "pack": t.Pack}})
	return t, nil
}

func (e *Engine) thread(ctx context.Context, t *Turn, noSave bool) error {
	if t.ThreadID != "" {
		return threadExists(ctx, e.DB, e.WorkspaceID, t.ThreadID)
	}
	if noSave {
		return nil
	}
	tid, err := createThread(ctx, e.DB, e.WorkspaceID, t.Question)
	t.ThreadID = tid
	return err
}

// answer also returns the pack the answer cites: the searched pack plus
// the code read to settle its unknowns.
func (e *Engine) answer(ctx context.Context, in Input, pack Pack, emit func(Event)) (Answer, Pack, error) {
	if in.NoLLM || e.LLM == nil {
		return packOnly(ReasonNoLLM), pack, nil
	}
	if len(pack.Items) == 0 {
		return Answer{Mode: ModeLLM, Claims: []Claim{}, Unseen: []string{}, Removed: []Removed{},
			Unknowns: []Unknown{{Question: pack.Question, Why: i18n.T("srv.ask.why.no_evidence")}}}, pack, nil
	}
	if reason, err := e.offReason(ctx); err != nil || reason != "" {
		return packOnly(reason), pack, err
	}
	emit(Event{EventStatus, map[string]string{"phase": PhaseWriting}})
	a, used, err := generate(ctx, e.DB, e.LLM, e.WorkspaceID, pack, func() { emit(Event{EventStatus, map[string]string{"phase": PhaseVerifying}}) }, func(draft Answer) {
		// encoded now: the rounds go on changing the answer while the stream writes it
		if raw, err := json.Marshal(draft); err == nil {
			emit(Event{EventDraft, map[string]any{"answer": json.RawMessage(raw)}})
			emit(Event{EventStatus, map[string]string{"phase": PhaseReading}})
		}
	})
	if err != nil {
		// The screen gets a line in the server language; the raw error (provider
		// text, HTTP codes) is returned for the log.
		failed := packOnly(llm.FailMessage(err))
		failed.Mode = ModeError
		return failed, pack, err
	}
	return a, used, nil
}

// offReason tells, before any "writing" status, that no call would be made:
// L6 is off (provider none) or nobody consented. egress checks again on send.
func (e *Engine) offReason(ctx context.Context) (string, error) {
	s, err := egress.Load(ctx, e.DB)
	if err != nil || !s.Enabled(llm.L6) {
		return ReasonDisabled, err
	}
	consent, err := egress.LoadConsent(ctx, e.DB)
	if err != nil || !consent.Valid(s) {
		return ReasonConsent, err
	}
	return "", nil
}

// store saves the turn and, when there was a guess, its learning event.
func (e *Engine) store(ctx context.Context, t Turn, replace, claim string) error {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if replace != "" {
		at, err := dropFailedTurn(ctx, tx, t.ThreadID, replace, claim)
		if err != nil {
			return err
		}
		t.CreatedAt = at // the conversation keeps its order: the answer goes where the failed one was
	}
	if err := saveTurn(ctx, tx, t); err != nil {
		return err
	}
	if t.Answer.Prediction != nil {
		if err := recordPrediction(ctx, tx, e.WorkspaceID, t, *t.Answer.Prediction); err != nil {
			return err
		}
	}
	return tx.Commit()
}
