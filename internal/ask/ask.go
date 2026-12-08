package ask

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
)

// Event types sent while answering (the SSE events of POST …/ask).
const (
	EventStatus   = "status"   // {phase: searching | writing | verifying}
	EventPack     = "pack"     // {threadId, turnId, pack}
	EventDelta    = "delta"    // {index, claim} — one verified claim
	EventVerified = "verified" // {threadId, turnId, answer}
)

// Phases of EventStatus.
const (
	PhaseSearching = "searching"
	PhaseWriting   = "writing"
	PhaseVerifying = "verifying"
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
	emit(Event{EventStatus, map[string]string{"phase": PhaseSearching}})
	pack, err := BuildPack(ctx, e.DB, e.WorkspaceID, q)
	if err != nil {
		return Turn{}, err
	}
	t.Pack = pack
	emit(Event{EventPack, map[string]any{"threadId": t.ThreadID, "turnId": t.ID, "pack": pack}})
	answer, genErr := e.answer(ctx, in, pack, emit)
	t.Answer = &answer
	for i, c := range answer.Claims {
		emit(Event{EventDelta, map[string]any{"index": i, "claim": c}})
	}
	if t.Prediction != "" {
		d := ComparePrediction(t.Prediction, answer, pack)
		t.Answer.Prediction = &d
	}
	if !in.NoSave {
		if err := e.store(ctx, t); err != nil {
			return t, errors.Join(genErr, err)
		}
	}
	if genErr != nil {
		return t, genErr
	}
	emit(Event{EventVerified, map[string]any{"threadId": t.ThreadID, "turnId": t.ID, "answer": t.Answer}})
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

func (e *Engine) answer(ctx context.Context, in Input, pack Pack, emit func(Event)) (Answer, error) {
	if in.NoLLM || e.LLM == nil {
		return packOnly(ReasonNoLLM), nil
	}
	if len(pack.Items) == 0 {
		return Answer{Mode: ModeLLM, Claims: []Claim{}, Unseen: []string{}, Removed: []Removed{},
			Unknowns: []Unknown{{Question: pack.Question, Why: i18n.T("srv.ask.why.no_evidence")}}}, nil
	}
	if reason, err := e.offReason(ctx); err != nil || reason != "" {
		return packOnly(reason), err
	}
	emit(Event{EventStatus, map[string]string{"phase": PhaseWriting}})
	a, err := generate(ctx, e.DB, e.LLM, pack, func() { emit(Event{EventStatus, map[string]string{"phase": PhaseVerifying}}) })
	if err != nil {
		failed := packOnly(err.Error())
		failed.Mode = ModeError
		return failed, err
	}
	return a, nil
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
func (e *Engine) store(ctx context.Context, t Turn) error {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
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
