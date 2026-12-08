// Package golden is the human-judged golden set (plan §2-1): a queue of
// samples the harness draws from atlas's own output — policy candidates,
// impact result files and answers to the evaluation questions — that a
// person judges one by one ([승인] the output is right, [버림] it is wrong,
// 모르겠음 cannot tell) with a short note. The judgments are the ground truth
// the audit "golden" metric is computed from.
//
// Only ids and locations are stored and exported (repository name, path,
// line, symbol path, run id): never the company's code. Judging is a
// standalone-app action (the Witems copy refuses it, internal/witems).
package golden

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

// Sample kinds, in queue order.
const (
	KindPolicy = "policy" // 정책 후보 — is this a real business rule?
	KindImpact = "impact" // 영향 결과 파일 — is this file related to the change?
	KindAnswer = "answer" // 평가 답 — is atlas's answer to the question right?
)

// Kinds lists the sample kinds in queue order.
var Kinds = []string{KindPolicy, KindImpact, KindAnswer}

// KindLabels maps each kind to the message key of its screen name; a kind
// that is not a key here is not a kind (the CLI checks --kind with it). Use
// KindLabel for the words.
var KindLabels = map[string]string{KindPolicy: "srv.golden.kind.policy", KindImpact: "srv.golden.kind.impact", KindAnswer: "srv.golden.kind.answer"}

// KindLabel is the kind's name on the screen, in the server's language ("" for an unknown kind).
func KindLabel(kind string) string {
	if key := KindLabels[kind]; key != "" {
		return i18n.T(key)
	}
	return ""
}

// Verdicts (the review words of policy 23 §4: 승인 · 버림, plus 모르겠음).
const (
	Confirmed = "confirmed" // 승인 — atlas's output is right
	Rejected  = "rejected"  // 버림 — it is wrong
	Unsure    = "unsure"    // 모르겠음 — not counted
)

// Origins of a judgment.
const (
	OriginLocal  = "local"
	OriginImport = "import"
)

// MaxNoteRunes bounds the note.
const MaxNoteRunes = 500

var (
	// ErrInvalid wraps rejected input.
	ErrInvalid = errors.New("invalid input")
	// ErrNotFound: nothing to undo.
	ErrNotFound = errors.New("not found")
)

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Ref locates a sample by ids and positions only (no code text).
type Ref struct {
	Source string `json:"source,omitempty"` // repository (source) name
	Path   string `json:"path,omitempty"`
	Line   int    `json:"line,omitempty"`
	Symbol string `json:"symbol,omitempty"` // symbol path
	CandID string `json:"candId,omitempty"` // policy candidate id
	Seed   string `json:"seed,omitempty"`   // impact: the changed files ("source:path, …")
	Rank   int    `json:"rank,omitempty"`   // impact: 1-based rank in the result
	RunID  string `json:"runId,omitempty"`  // impact run / eval run
	ItemID string `json:"itemId,omitempty"` // eval item
}

// Judgment is one stored human judgment (golden_judgments).
type Judgment struct {
	Kind     string `json:"kind"`
	Key      string `json:"key"`
	Ref      Ref    `json:"ref"`
	Verdict  string `json:"verdict"`
	Note     string `json:"note"`
	Origin   string `json:"origin"`
	JudgedAt string `json:"judgedAt"`
}

// prev is the judgment kept for one undo step (prev_json).
type prev struct {
	Verdict  string `json:"verdict"`
	Note     string `json:"note"`
	Origin   string `json:"origin"`
	JudgedAt string `json:"judgedAt"`
	Ref      Ref    `json:"ref"`
}

func validKind(k string) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

func validVerdict(v string) bool { return v == Confirmed || v == Rejected || v == Unsure }

func check(j Judgment) (Judgment, error) {
	j.Key = strings.TrimSpace(j.Key)
	j.Note = strings.TrimSpace(j.Note)
	switch {
	case !validKind(j.Kind):
		return j, invalid("unknown kind %q", j.Kind)
	case j.Key == "" || utf8.RuneCountInString(j.Key) > 1000:
		return j, invalid("key is required (1000 characters max)")
	case !validVerdict(j.Verdict):
		return j, invalid("verdict must be confirmed, rejected or unsure")
	case utf8.RuneCountInString(j.Note) > MaxNoteRunes:
		return j, invalid("note is longer than %d characters", MaxNoteRunes)
	}
	return j, nil
}

// Judge stores a judgment (replacing the one before, which is kept for Undo).
func Judge(ctx context.Context, db *sql.DB, workspaceID string, j Judgment) (Judgment, error) {
	j, err := check(j)
	if err != nil {
		return j, err
	}
	j.Origin, j.JudgedAt = OriginLocal, id.Now()
	return j, save(ctx, db, workspaceID, j, true)
}

// save upserts j; keepPrev stores the replaced judgment for one undo step.
func save(ctx context.Context, db *sql.DB, workspaceID string, j Judgment, keepPrev bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var before sql.NullString
	if keepPrev {
		old, found, err := get(ctx, tx, workspaceID, j.Kind, j.Key)
		if err != nil {
			return err
		}
		if found {
			b, err := json.Marshal(prev{Verdict: old.Verdict, Note: old.Note, Origin: old.Origin, JudgedAt: old.JudgedAt, Ref: old.Ref})
			if err != nil {
				return err
			}
			before = sql.NullString{String: string(b), Valid: true}
		}
	}
	ref, err := json.Marshal(j.Ref)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO golden_judgments (workspace_id, kind, target_key, ref_json, verdict, note, origin, judged_at, prev_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (workspace_id, kind, target_key) DO UPDATE SET ref_json = excluded.ref_json, verdict = excluded.verdict,
		note = excluded.note, origin = excluded.origin, judged_at = excluded.judged_at, prev_json = excluded.prev_json`,
		workspaceID, j.Kind, j.Key, string(ref), j.Verdict, j.Note, j.Origin, j.JudgedAt, before); err != nil {
		return fmt.Errorf("golden: save judgment: %w", err)
	}
	return tx.Commit()
}

type querier interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

const columns = `kind, target_key, ref_json, verdict, note, origin, judged_at`

func scan(row interface{ Scan(...any) error }) (Judgment, error) {
	var j Judgment
	var ref string
	if err := row.Scan(&j.Kind, &j.Key, &ref, &j.Verdict, &j.Note, &j.Origin, &j.JudgedAt); err != nil {
		return j, err
	}
	if err := json.Unmarshal([]byte(ref), &j.Ref); err != nil {
		return j, fmt.Errorf("golden: ref of %s %s: %w", j.Kind, j.Key, err)
	}
	return j, nil
}

func get(ctx context.Context, q querier, workspaceID, kind, key string) (Judgment, bool, error) {
	j, err := scan(q.QueryRowContext(ctx, `SELECT `+columns+` FROM golden_judgments WHERE workspace_id = ? AND kind = ? AND target_key = ?`,
		workspaceID, kind, key))
	if errors.Is(err, sql.ErrNoRows) {
		return j, false, nil
	}
	return j, err == nil, err
}

// Undo takes back the last judgment of a sample: the one before comes back,
// or the sample is unjudged again. It returns the judgment now in force (nil = none).
func Undo(ctx context.Context, db *sql.DB, workspaceID, kind, key string) (*Judgment, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var before sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT prev_json FROM golden_judgments WHERE workspace_id = ? AND kind = ? AND target_key = ?`,
		workspaceID, kind, key).Scan(&before)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("golden: undo: %w", err)
	}
	var out *Judgment
	if !before.Valid {
		if _, err := tx.ExecContext(ctx, `DELETE FROM golden_judgments WHERE workspace_id = ? AND kind = ? AND target_key = ?`, workspaceID, kind, key); err != nil {
			return nil, fmt.Errorf("golden: undo: %w", err)
		}
	} else {
		var p prev
		if err := json.Unmarshal([]byte(before.String), &p); err != nil {
			return nil, fmt.Errorf("golden: undo: %w", err)
		}
		ref, err := json.Marshal(p.Ref)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE golden_judgments SET ref_json = ?, verdict = ?, note = ?, origin = ?, judged_at = ?, prev_json = NULL
			WHERE workspace_id = ? AND kind = ? AND target_key = ?`, string(ref), p.Verdict, p.Note, p.Origin, p.JudgedAt, workspaceID, kind, key); err != nil {
			return nil, fmt.Errorf("golden: undo: %w", err)
		}
		out = &Judgment{Kind: kind, Key: key, Ref: p.Ref, Verdict: p.Verdict, Note: p.Note, Origin: p.Origin, JudgedAt: p.JudgedAt}
	}
	return out, tx.Commit()
}

// List returns every judgment of the workspace (kind order, then key).
func List(ctx context.Context, db *sql.DB, workspaceID string) ([]Judgment, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+columns+` FROM golden_judgments WHERE workspace_id = ?
		ORDER BY CASE kind WHEN 'policy' THEN 0 WHEN 'impact' THEN 1 ELSE 2 END, target_key`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("golden: list: %w", err)
	}
	defer rows.Close()
	out := []Judgment{}
	for rows.Next() {
		j, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// Count is the judgments of one kind (or all): Value = 승인 / (승인 + 버림),
// nil when nothing was judged either way. 모르겠음 is not counted.
type Count struct {
	Kind      string   `json:"kind,omitempty"`
	Label     string   `json:"label,omitempty"`
	Confirmed int      `json:"confirmed"`
	Rejected  int      `json:"rejected"`
	Unsure    int      `json:"unsure"`
	Value     *float64 `json:"value"`
}

func (c *Count) add(verdict string) {
	switch verdict {
	case Confirmed:
		c.Confirmed++
	case Rejected:
		c.Rejected++
	case Unsure:
		c.Unsure++
	}
}

func (c *Count) finish() {
	if d := c.Confirmed + c.Rejected; d > 0 {
		v := float64(c.Confirmed) / float64(d)
		c.Value = &v
	}
}

// Total is every judgment counted together.
func (c Count) Total() int { return c.Confirmed + c.Rejected + c.Unsure }

// Summary counts the judgments by kind and in all.
type Summary struct {
	All   Count   `json:"all"`
	Kinds []Count `json:"kinds"`
}

// Summarize counts every judgment of the workspace.
func Summarize(ctx context.Context, db *sql.DB, workspaceID string) (Summary, error) {
	list, err := List(ctx, db, workspaceID)
	if err != nil {
		return Summary{}, err
	}
	return summarize(list), nil
}

func summarize(list []Judgment) Summary {
	s := Summary{}
	by := map[string]*Count{}
	for _, k := range Kinds {
		by[k] = &Count{Kind: k, Label: KindLabel(k)}
	}
	for _, j := range list {
		s.All.add(j.Verdict)
		if c := by[j.Kind]; c != nil {
			c.add(j.Verdict)
		}
	}
	s.All.finish()
	for _, k := range Kinds {
		by[k].finish()
		s.Kinds = append(s.Kinds, *by[k])
	}
	return s
}
