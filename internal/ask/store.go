package ask

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
)

// ErrNotFound: no such thread or turn in this workspace.
var ErrNotFound = errors.New("not found")

// Thread is one conversation (ask_threads) with its turns (Get only).
type Thread struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	CreatedAt string `json:"createdAt"`
	LastAt    string `json:"lastAt"`
	TurnCount int    `json:"turnCount"`
	Turns     []Turn `json:"turns,omitempty"`
}

// Turn is one question with its pack and verified answer (ask_turns).
type Turn struct {
	ID         string  `json:"id"`
	ThreadID   string  `json:"threadId"`
	Question   string  `json:"question"`
	Prediction string  `json:"prediction,omitempty"`
	Pack       Pack    `json:"pack"`
	Answer     *Answer `json:"answer"`
	CardID     string  `json:"cardId,omitempty"`
	// AskedUnknowns: indexes of answer.unknowns already in the questions —
	// put one by one before that action was removed (the rows stay), or all
	// of them after 카드로 저장 (cardId).
	AskedUnknowns []int  `json:"askedUnknowns"`
	CreatedAt     string `json:"createdAt"`
}

const titleRunes = 80

func threadTitle(question string) string {
	q := strings.Join(strings.Fields(question), " ")
	if utf8.RuneCountInString(q) <= titleRunes {
		return q
	}
	return string([]rune(q)[:titleRunes-1]) + "…"
}

func createThread(ctx context.Context, db evidence.DB, workspaceID, question string) (string, error) {
	tid := id.New()
	_, err := db.ExecContext(ctx, `INSERT INTO ask_threads (id, workspace_id, title, created_at) VALUES (?, ?, ?, ?)`,
		tid, workspaceID, threadTitle(question), id.Now())
	if err != nil {
		return "", fmt.Errorf("ask: create thread: %w", err)
	}
	return tid, nil
}

func threadExists(ctx context.Context, db evidence.DB, workspaceID, threadID string) error {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ask_threads WHERE id = ? AND workspace_id = ?`, threadID, workspaceID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("thread %s: %w", threadID, ErrNotFound)
	}
	return nil
}

func saveTurn(ctx context.Context, db evidence.DB, t Turn) error {
	pack, err := json.Marshal(t.Pack)
	if err != nil {
		return err
	}
	answer, err := json.Marshal(t.Answer)
	if err != nil {
		return err
	}
	var call any
	if t.Answer != nil && t.Answer.CallID != "" {
		call = t.Answer.CallID
	}
	_, err = db.ExecContext(ctx, `INSERT INTO ask_turns (id, thread_id, question, prediction, pack_json, answer_json, llm_call_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, t.ID, t.ThreadID, t.Question, nullable(t.Prediction), string(pack), string(answer), call, t.CreatedAt)
	if err != nil {
		return fmt.Errorf("ask: save turn: %w", err)
	}
	return nil
}

// ListThreads returns the workspace's conversations, most recent activity first.
func ListThreads(ctx context.Context, db evidence.DB, workspaceID string) ([]Thread, error) {
	rows, err := db.QueryContext(ctx, `SELECT t.id, COALESCE(t.title,''), t.created_at, COALESCE(MAX(u.created_at), t.created_at), COUNT(u.id)
		FROM ask_threads t LEFT JOIN ask_turns u ON u.thread_id = t.id WHERE t.workspace_id = ?
		GROUP BY t.id ORDER BY 4 DESC, t.id DESC LIMIT 200`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("ask: list threads: %w", err)
	}
	defer rows.Close()
	out := []Thread{}
	for rows.Next() {
		var t Thread
		if err := rows.Scan(&t.ID, &t.Title, &t.CreatedAt, &t.LastAt, &t.TurnCount); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetThread reads a conversation with all its turns, oldest first.
func GetThread(ctx context.Context, db evidence.DB, workspaceID, threadID string) (Thread, error) {
	var t Thread
	err := db.QueryRowContext(ctx, `SELECT id, COALESCE(title,''), created_at FROM ask_threads WHERE id = ? AND workspace_id = ?`,
		threadID, workspaceID).Scan(&t.ID, &t.Title, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Thread{}, fmt.Errorf("thread %s: %w", threadID, ErrNotFound)
	}
	if err != nil {
		return Thread{}, err
	}
	t.Turns, err = turns(ctx, db, `thread_id = ?`, threadID)
	t.TurnCount, t.LastAt = len(t.Turns), t.CreatedAt
	if n := len(t.Turns); n > 0 {
		t.LastAt = t.Turns[n-1].CreatedAt
	}
	return t, err
}

// GetTurn reads one turn of the workspace.
func GetTurn(ctx context.Context, db evidence.DB, workspaceID, turnID string) (Turn, error) {
	list, err := turns(ctx, db, `id = ? AND thread_id IN (SELECT id FROM ask_threads WHERE workspace_id = ?)`, turnID, workspaceID)
	if err != nil {
		return Turn{}, err
	}
	if len(list) == 0 {
		return Turn{}, fmt.Errorf("turn %s: %w", turnID, ErrNotFound)
	}
	return list[0], nil
}

func turns(ctx context.Context, db evidence.DB, where string, args ...any) ([]Turn, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, thread_id, question, COALESCE(prediction,''), pack_json, COALESCE(answer_json,'null'),
		COALESCE(card_id,''), created_at FROM ask_turns WHERE `+where+` ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("ask: list turns: %w", err)
	}
	defer rows.Close()
	out := []Turn{}
	for rows.Next() {
		var t Turn
		var pack, answer string
		if err := rows.Scan(&t.ID, &t.ThreadID, &t.Question, &t.Prediction, &pack, &answer, &t.CardID, &t.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(pack), &t.Pack); err != nil {
			return nil, fmt.Errorf("turn %s pack: %w", t.ID, err)
		}
		if err := json.Unmarshal([]byte(answer), &t.Answer); err != nil {
			return nil, fmt.Errorf("turn %s answer: %w", t.ID, err)
		}
		t.Answer.localize()
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		var err error
		if out[i].AskedUnknowns, err = askedUnknowns(ctx, db, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// DeleteThread removes a conversation, its turns and their prediction
// records. Cards saved from it stay (they are knowledge now).
func DeleteThread(ctx context.Context, db *sql.DB, workspaceID, threadID string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := threadExists(ctx, tx, workspaceID, threadID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM learning_events WHERE kind = 'prediction_diff' AND ref_id IN (SELECT id FROM ask_turns WHERE thread_id = ?)`, threadID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ask_turns WHERE thread_id = ?`, threadID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM ask_threads WHERE id = ?`, threadID); err != nil {
		return err
	}
	return tx.Commit()
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
