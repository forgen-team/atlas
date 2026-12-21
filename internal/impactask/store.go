package impactask

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/llm"
)

func (s *Service) thread(ctx context.Context, app *sql.DB, workspaceID, threadID string) (Thread, error) {
	var th Thread
	err := app.QueryRowContext(ctx, `SELECT id, workspace_id, title, created_at, updated_at FROM impact_threads WHERE id = ? AND workspace_id = ?`,
		threadID, workspaceID).Scan(&th.ID, &th.WorkspaceID, &th.Title, &th.CreatedAt, &th.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return th, ErrNotFound
	}
	if err != nil {
		return th, fmt.Errorf("read impact thread: %w", err)
	}
	return th, nil
}

const turnColumns = `id, thread_id, workspace_id, question, COALESCE(prediction, ''), COALESCE(attach_json, ''), targets_json, found,
	COALESCE(run_id, ''), COALESCE(request_id, ''), state, COALESCE(answer_json, ''), COALESCE(error, ''), created_at, COALESCE(started_at, created_at), COALESCE(finished_at, '')`

func turns(ctx context.Context, app *sql.DB, threadID string) ([]Turn, error) {
	return turnsWhere(ctx, app, `thread_id = ?`, threadID)
}

// turnOf is one turn of a workspace (ErrNotFound when there is none).
func turnOf(ctx context.Context, app *sql.DB, workspaceID, turnID string) (Turn, error) {
	list, err := turnsWhere(ctx, app, `id = ? AND workspace_id = ?`, turnID, workspaceID)
	if err != nil {
		return Turn{}, err
	}
	if len(list) == 0 {
		return Turn{}, fmt.Errorf("turn %s: %w", turnID, ErrNotFound)
	}
	return list[0], nil
}

func turnsWhere(ctx context.Context, app *sql.DB, where string, args ...any) ([]Turn, error) {
	rows, err := app.QueryContext(ctx, `SELECT `+turnColumns+` FROM impact_turns WHERE `+where+` ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("read impact turns: %w", err)
	}
	defer rows.Close()
	out := []Turn{}
	for rows.Next() {
		var t Turn
		var attach, targets, answer string
		if err := rows.Scan(&t.ID, &t.ThreadID, &t.WorkspaceID, &t.Question, &t.Prediction, &attach, &targets, &t.Found,
			&t.RunID, &t.RequestID, &t.State, &answer, &t.Error, &t.CreatedAt, &t.StartedAt, &t.FinishedAt); err != nil {
			return nil, err
		}
		if attach != "" {
			t.Attach = &impact.Input{}
			if err := json.Unmarshal([]byte(attach), t.Attach); err != nil {
				return nil, fmt.Errorf("impact turn attach: %w", err)
			}
		}
		if err := json.Unmarshal([]byte(targets), &t.Targets); err != nil {
			return nil, fmt.Errorf("impact turn targets: %w", err)
		}
		if t.Targets == nil {
			t.Targets = []Target{}
		}
		if answer != "" {
			t.Answer = &Answer{}
			if err := json.Unmarshal([]byte(answer), t.Answer); err != nil {
				return nil, fmt.Errorf("impact turn answer: %w", err)
			}
			// A failed model call: answers saved before screen lines kept the raw error (English, HTTP codes).
			if st := t.Answer.Status; st == impact.SummaryFailed || st == impact.SummaryUnavailable {
				t.Answer.Message = llm.StoredFailLine(t.Answer.Message, st == impact.SummaryUnavailable)
			}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// lastAnalysis is the thread's newest turn with a finished analysis (a follow-up answers on it).
func lastAnalysis(ctx context.Context, app *sql.DB, threadID string) (Turn, bool, error) {
	list, err := turns(ctx, app, threadID)
	if err != nil {
		return Turn{}, false, err
	}
	for i := len(list) - 1; i >= 0; i-- {
		if t := list[i]; t.State == StateDone && t.RunID != "" {
			return t, true, nil
		}
	}
	return Turn{}, false, nil
}

func insertTurn(ctx context.Context, app *sql.DB, t Turn) error {
	attach, err := encode(t.Attach)
	if err != nil {
		return err
	}
	targets, err := json.Marshal(t.Targets)
	if err != nil {
		return err
	}
	_, err = app.ExecContext(ctx, `INSERT INTO impact_turns (id, thread_id, workspace_id, question, prediction, attach_json, targets_json, found, run_id, request_id, state, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, t.ThreadID, t.WorkspaceID, t.Question, nullable(t.Prediction), attach, string(targets), t.Found,
		nullable(t.RunID), nullable(t.RequestID), t.State, t.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert impact turn: %w", err)
	}
	return nil
}

// save stores a working turn's targets, attached input, run and state.
func save(ctx context.Context, app *sql.DB, t Turn) error {
	targets, err := json.Marshal(t.Targets)
	if err != nil {
		return err
	}
	attach, err := encode(t.Attach)
	if err != nil {
		return err
	}
	if _, err := app.ExecContext(ctx, `UPDATE impact_turns SET targets_json = ?, found = ?, attach_json = ?, run_id = ?, state = ? WHERE id = ?`,
		string(targets), t.Found, attach, nullable(t.RunID), t.State, t.ID); err != nil {
		return fmt.Errorf("update impact turn: %w", err)
	}
	return nil
}

// finish ends a turn with its answer.
func finish(ctx context.Context, app *sql.DB, turnID string, a *Answer) error {
	ans, err := encode(a)
	if err != nil {
		return err
	}
	if _, err := app.ExecContext(ctx, `UPDATE impact_turns SET state = ?, answer_json = ?, finished_at = ? WHERE id = ?`, StateDone, ans, id.Now(), turnID); err != nil {
		return fmt.Errorf("finish impact turn: %w", err)
	}
	return nil
}

// restart puts a turn that was in state from back to work in t.State: no
// answer, no error, and a new start time (so it is not taken for a cut turn,
// which is told by its age). Its place in the thread (created_at) stays. It
// matches the state and start time the turn was read with: false means
// another request restarted it first.
func restart(ctx context.Context, app *sql.DB, t Turn, from, fromStarted string) (bool, error) {
	targets, err := json.Marshal(t.Targets)
	if err != nil {
		return false, err
	}
	res, err := app.ExecContext(ctx, `UPDATE impact_turns SET state = ?, targets_json = ?, found = ?, run_id = ?, request_id = ?, answer_json = NULL, error = NULL, finished_at = NULL, started_at = ?
		WHERE id = ? AND state = ? AND COALESCE(started_at, created_at) = ?`, t.State, string(targets), t.Found, nullable(t.RunID), nullable(t.RequestID), t.StartedAt, t.ID, from, fromStarted)
	if err != nil {
		return false, fmt.Errorf("restart impact turn: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func fail(ctx context.Context, app *sql.DB, turnID, msg string) error {
	if _, err := app.ExecContext(ctx, `UPDATE impact_turns SET state = ?, error = ?, finished_at = ? WHERE id = ?`, StateFailed, msg, id.Now(), turnID); err != nil {
		return fmt.Errorf("fail impact turn: %w", err)
	}
	return nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
