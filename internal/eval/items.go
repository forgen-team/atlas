// Package eval is the golden-set evaluation (DESIGN §1.3, §3 S9, §10 S21):
// questions the user knows the answer to (eval_items), runs that ask each
// question through internal/ask — and, for change-impact questions, run
// internal/impact — (eval_runs, eval_results linked to the turns), the
// user's judgments, and the nine §1.3 metrics computed deterministically
// from stored facts and judgments, with the pass-line table.
package eval

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
)

// Item types (DESIGN §1.3 table), in the order screens list them.
const (
	TypeFlow    = "flow"    // 시스템 흐름
	TypePolicy  = "policy"  // 정책·규칙
	TypeImpact  = "impact"  // 변경 영향
	TypeHistory = "history" // 히스토리·이유
	TypeOwner   = "owner"   // 사람·소유권
	TypeTrap    = "trap"    // 함정(정답 = 자료에 없음)
)

// Types lists every item type in display order.
var Types = []string{TypeFlow, TypePolicy, TypeImpact, TypeHistory, TypeOwner, TypeTrap}

// Target is the fixed distribution of a 40-question golden set (8/10/8/6/4/4).
var Target = map[string]int{TypeFlow: 8, TypePolicy: 10, TypeImpact: 8, TypeHistory: 6, TypeOwner: 4, TypeTrap: 4}

// TypeLabel names a type as on the screen, in the current language ("" for an unknown type).
func TypeLabel(t string) string {
	if Target[t] == 0 {
		return ""
	}
	return i18n.T("srv.eval.type." + t)
}

// Limits of one item.
const (
	MaxQuestionRunes = 2000
	MaxTextRunes     = 4000
	MaxRefs          = 30
)

var (
	// ErrInvalid wraps rejected input.
	ErrInvalid = errors.New("invalid input")
	// ErrNotFound: no such item, run or result in this workspace.
	ErrNotFound = errors.New("not found")
)

// invalid wraps ErrInvalid with a catalog message (key and its arguments).
func invalid(key string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, i18n.T(key, args...))
}

// Item is one golden-set question (eval_items).
type Item struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Question string `json:"question"`
	// Expected is the gist of the right answer; Refs where it is (files, PRs, documents).
	Expected   string   `json:"expected"`
	Refs       []string `json:"refs"`
	Answerable bool     `json:"answerable"`
	// Change (impact items): what is changed — impact targets "[소스:]경로[#이름]".
	Change []string `json:"change"`
	// Breaks (impact items): the places the user knows break — the recall denominator.
	Breaks    []string `json:"breaks"`
	Note      string   `json:"note"`
	CreatedAt string   `json:"createdAt,omitempty"`
	UpdatedAt string   `json:"updatedAt,omitempty"`
}

// Normalize trims the fields and applies the type rules (a trap is never answerable).
func (it *Item) Normalize() error {
	it.Type = strings.TrimSpace(it.Type)
	it.Question = strings.TrimSpace(it.Question)
	it.Expected = strings.TrimSpace(it.Expected)
	it.Note = strings.TrimSpace(it.Note)
	it.Refs, it.Change, it.Breaks = cleanList(it.Refs), cleanList(it.Change), cleanList(it.Breaks)
	if _, ok := Target[it.Type]; !ok {
		return invalid("srv.eval.err.type", it.Type, strings.Join(Types, " | "))
	}
	if n := utf8.RuneCountInString(it.Question); n == 0 || n > MaxQuestionRunes {
		return invalid("srv.eval.err.question_len", MaxQuestionRunes)
	}
	if it.Type == TypeTrap {
		it.Answerable = false
	}
	if it.Answerable && it.Expected == "" {
		return invalid("srv.eval.err.expected")
	}
	if utf8.RuneCountInString(it.Expected) > MaxTextRunes || utf8.RuneCountInString(it.Note) > MaxTextRunes {
		return invalid("srv.eval.err.text_len", MaxTextRunes)
	}
	if len(it.Refs) > MaxRefs || len(it.Change) > MaxRefs || len(it.Breaks) > MaxRefs {
		return invalid("srv.eval.err.refs", MaxRefs)
	}
	if it.Type != TypeImpact {
		it.Change, it.Breaks = []string{}, []string{}
	}
	return nil
}

func cleanList(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// CreateItem validates and stores a new item.
func CreateItem(ctx context.Context, db *sql.DB, workspaceID string, it Item) (Item, error) {
	if err := it.Normalize(); err != nil {
		return Item{}, err
	}
	it.ID, it.CreatedAt = id.New(), id.Now()
	it.UpdatedAt = it.CreatedAt
	if err := insertItem(ctx, db, workspaceID, it); err != nil {
		return Item{}, err
	}
	return it, nil
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func insertItem(ctx context.Context, db execer, workspaceID string, it Item) error {
	refs, change, breaks := mustJSON(it.Refs), mustJSON(it.Change), mustJSON(it.Breaks)
	_, err := db.ExecContext(ctx, `INSERT INTO eval_items (id, workspace_id, type, question, expected, expected_refs_json, answerable,
		change_json, breaks_json, note, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		it.ID, workspaceID, it.Type, it.Question, it.Expected, refs, boolInt(it.Answerable), change, breaks, it.Note, it.CreatedAt, it.UpdatedAt)
	if err != nil {
		return fmt.Errorf("eval: insert item: %w", err)
	}
	return nil
}

// UpdateItem replaces an item's fields (runs keep their own copy).
func UpdateItem(ctx context.Context, db *sql.DB, workspaceID, itemID string, it Item) (Item, error) {
	if err := it.Normalize(); err != nil {
		return Item{}, err
	}
	old, err := GetItem(ctx, db, workspaceID, itemID)
	if err != nil {
		return Item{}, err
	}
	it.ID, it.CreatedAt, it.UpdatedAt = old.ID, old.CreatedAt, id.Now()
	_, err = db.ExecContext(ctx, `UPDATE eval_items SET type = ?, question = ?, expected = ?, expected_refs_json = ?, answerable = ?,
		change_json = ?, breaks_json = ?, note = ?, updated_at = ? WHERE id = ? AND workspace_id = ?`,
		it.Type, it.Question, it.Expected, mustJSON(it.Refs), boolInt(it.Answerable), mustJSON(it.Change), mustJSON(it.Breaks),
		it.Note, it.UpdatedAt, itemID, workspaceID)
	if err != nil {
		return Item{}, fmt.Errorf("eval: update item: %w", err)
	}
	return it, nil
}

// DeleteItem removes an item; past runs keep their copy of it.
func DeleteItem(ctx context.Context, db *sql.DB, workspaceID, itemID string) error {
	res, err := db.ExecContext(ctx, `DELETE FROM eval_items WHERE id = ? AND workspace_id = ?`, itemID, workspaceID)
	if err != nil {
		return fmt.Errorf("eval: delete item: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, fmt.Errorf("item %s: %w", itemID, ErrNotFound))
	}
	return nil
}

const itemColumns = `id, type, question, expected, expected_refs_json, answerable, change_json, breaks_json, note, created_at, updated_at`

// GetItem reads one item of the workspace.
func GetItem(ctx context.Context, db *sql.DB, workspaceID, itemID string) (Item, error) {
	list, err := queryItems(ctx, db, `id = ? AND workspace_id = ?`, itemID, workspaceID)
	if err != nil {
		return Item{}, err
	}
	if len(list) == 0 {
		return Item{}, fmt.Errorf("item %s: %w", itemID, ErrNotFound)
	}
	return list[0], nil
}

// ListItems returns the workspace's items, oldest first.
func ListItems(ctx context.Context, db *sql.DB, workspaceID string) ([]Item, error) {
	return queryItems(ctx, db, `workspace_id = ?`, workspaceID)
}

func queryItems(ctx context.Context, db *sql.DB, where string, args ...any) ([]Item, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+itemColumns+` FROM eval_items WHERE `+where+` ORDER BY created_at, rowid`, args...)
	if err != nil {
		return nil, fmt.Errorf("eval: list items: %w", err)
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		var it Item
		var refs, change, breaks string
		var answerable int
		if err := rows.Scan(&it.ID, &it.Type, &it.Question, &it.Expected, &refs, &answerable, &change, &breaks,
			&it.Note, &it.CreatedAt, &it.UpdatedAt); err != nil {
			return nil, err
		}
		it.Answerable = answerable != 0
		if err := errors.Join(json.Unmarshal([]byte(refs), &it.Refs), json.Unmarshal([]byte(change), &it.Change),
			json.Unmarshal([]byte(breaks), &it.Breaks)); err != nil {
			return nil, fmt.Errorf("eval: item %s lists: %w", it.ID, err)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Distribution counts items per type against the target (8/10/8/6/4/4).
type Distribution struct {
	Type   string `json:"type"`
	Label  string `json:"label"`
	Count  int    `json:"count"`
	Target int    `json:"target"`
}

// Distribute counts items per type, in display order.
func Distribute(items []Item) []Distribution {
	counts := map[string]int{}
	for _, it := range items {
		counts[it.Type]++
	}
	out := make([]Distribution, len(Types))
	for i, t := range Types {
		out[i] = Distribution{Type: t, Label: TypeLabel(t), Count: counts[t], Target: Target[t]}
	}
	return out
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("eval: marshal %T: %v", v, err)) // only plain slices/structs are passed
	}
	return string(b)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
