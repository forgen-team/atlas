package impactask

import (
	"context"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/workspace"
)

// Retryable tells whether a turn can be asked again as it is: it failed
// (or was cut), or its answer could not be written (the model call failed:
// a busy or unreachable provider, any other error).
func Retryable(t Turn) bool {
	switch t.State {
	case StateFailed:
		return true
	case StateDone:
		return t.Answer != nil && (t.Answer.Status == impact.SummaryFailed || t.Answer.Status == impact.SummaryUnavailable)
	}
	return t.cut() // the server stopped while it worked
}

// failedAnswer: the answer's model call failed (busy, limit, unreachable,
// budget, any other error) — no text was written.
func failedAnswer(status string) bool {
	switch status {
	case impact.SummaryFailed, impact.SummaryUnavailable, impact.SummaryBudget:
		return true
	}
	return false
}

// started is when the turn last started work (its creation, or its last retry).
func (t Turn) started() string {
	if t.StartedAt != "" {
		return t.StartedAt
	}
	return t.CreatedAt
}

// cut: still working long after it started — the server stopped.
func (t Turn) cut() bool {
	return t.State != StateDone && t.State != StateFailed && olderThan(t.started(), stale)
}

// Retry works on a turn that could not finish again, in place (the same
// question, targets and attached change): from its answer when its analysis
// is there, else from the analysis or the search. The screen reads the thread
// as after Ask.
func (s *Service) Retry(ctx context.Context, ws *workspace.Workspace, turnID string) (Turn, error) {
	app, err := s.M.AppDB()
	if err != nil {
		return Turn{}, err
	}
	t, err := turnOf(ctx, app, ws.ID, turnID)
	if err != nil {
		return Turn{}, err
	}
	if t.State == StateMac || !Retryable(t) {
		return Turn{}, fmt.Errorf("%w: %s", ErrTurnBusy, i18n.T("srv.impactask.bad.retry"))
	}
	from, fromStarted := t.State, t.started()
	t.State, t.Answer, t.Error, t.FinishedAt, t.StartedAt = StateFinding, nil, "", "", id.Now()
	if t.RunID != "" {
		switch r, err := impact.Get(ctx, ws.DB(), t.RunID); {
		case errors.Is(err, impact.ErrNotFound):
			t.RunID = ""
		case err != nil:
			return Turn{}, err
		case r.State == impact.StateFailed:
			t.RunID = ""
		default:
			t.State = StateAnswering
		}
	}
	if t.State == StateFinding && (t.Attach != nil || len(t.Targets) > 0) {
		t.State = StateAnalyzing
	}
	if t.State == StateFinding {
		t.Targets, t.Found = []Target{}, false
	}
	t.RequestID = ""
	mac := t.State == StateAnalyzing && t.Attach != nil && s.Mac != nil
	if mac {
		t.State = StateMac
	}
	// Claim the turn before any work, so two retries at once start it once.
	if ok, err := restart(ctx, app, t, from, fromStarted); err != nil {
		return Turn{}, err
	} else if !ok {
		return Turn{}, fmt.Errorf("%w: %s", ErrTurnBusy, i18n.T("srv.impactask.bad.retry"))
	}
	if mac {
		if t.RequestID, err = s.Mac.RequestImpact(ctx, ws.ID, *t.Attach); err != nil {
			_ = fail(ctx, app, t.ID, i18n.T("srv.impactask.failed"))
			return Turn{}, err
		}
		if _, err := app.ExecContext(ctx, `UPDATE impact_turns SET request_id = ? WHERE id = ?`, t.RequestID, t.ID); err != nil {
			return Turn{}, fmt.Errorf("impact turn request: %w", err)
		}
	}
	if _, err := app.ExecContext(ctx, `UPDATE impact_threads SET updated_at = ? WHERE id = ?`, t.StartedAt, t.ThreadID); err != nil {
		return Turn{}, fmt.Errorf("touch impact thread: %w", err)
	}
	if t.State != StateMac {
		s.work(ctx, ws, app, t)
	}
	s.label(ctx, ws, &t)
	return t, nil
}
