package narrate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/verify"
)

// Sizes of the raw text sent per item [추정 — 첫 실측 뒤 조정].
const (
	MaxItemBytes  = 4000 // L1: title + body of one PR / issue / thread
	MaxReplies    = 20   // L1: Slack replies appended to a thread root
	maxTopics     = 5
	maxTopicRunes = 30
)

// L1 걸러내기: each PR, issue and Slack thread → {hasDecision, hasPolicy,
// topics} in narrate_flags. Nothing is cited, so no evidence pack; L3 then
// narrates only the PRs marked hasDecision.
func init() {
	register(&spec{
		point: llm.L1, bundle: 10,
		task: `Task: judge each original PR, issue or Slack thread.
- hasDecision: true when it records a decision about what to change and how (and why, when it says so).
- hasPolicy: true when it states a business rule such as an amount, period, count, condition or permission.
- topics: 1–5 topic words copied verbatim from the original text (in the text's own language, not translated).
Schema: {"items":[{"target":"T1","hasDecision":true,"hasPolicy":false,"topics":["…"]}]}`,
		count: `SELECT COUNT(*) FROM raw_items WHERE kind IN ('pr','issue') OR (kind = 'slack_msg' AND parent_external_id IS NULL)`,
		load:  loadL1,
		valid: func(it item) error {
			if it.HasDecision == nil || it.HasPolicy == nil {
				return errors.New("hasDecision and hasPolicy are required booleans")
			}
			return nil
		},
		check: func(_ context.Context, _ *sql.DB, u *unit, it item, _ *verify.Pack) (outcome, []verify.TargetLog, error) {
			f := &flags{HasDecision: *it.HasDecision, HasPolicy: *it.HasPolicy, Topics: topics(it.Topics, u.context)}
			return outcome{Claims: []verify.Kept{}, Unknowns: []verify.Unknown{}, Flags: f}, nil, nil
		},
		write: writeFlags,
		present: func(ctx context.Context, db *sql.DB, s *stored) (bool, error) {
			return rowExists(ctx, db, `SELECT 1 FROM narrate_flags WHERE item_id = ?`, s.Target)
		},
	})
}

// topics keeps the topic words that occur in the item's text.
func topics(in []string, text string) []string {
	out := []string{}
	for _, t := range in {
		t = strings.TrimSpace(t)
		if t == "" || len(out) == maxTopics || !strings.Contains(text, t) {
			continue
		}
		out = append(out, clip(t, maxTopicRunes))
	}
	return out
}

func loadL1(ctx context.Context, db *sql.DB, limit int) ([]*unit, error) {
	if limit <= 0 {
		limit = -1
	}
	rows, err := db.QueryContext(ctx, `SELECT id, source_id, kind, external_id, COALESCE(title,''), body FROM raw_items
		WHERE kind IN ('pr','issue') OR (kind = 'slack_msg' AND parent_external_id IS NULL)
		ORDER BY COALESCE(updated_at, created_at, '') DESC, id LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("L1 targets: %w", err)
	}
	type row struct{ id, source, kind, ext, title, body string }
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.source, &r.kind, &r.ext, &r.title, &r.body); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]*unit, 0, len(list))
	for _, r := range list {
		text := strings.TrimSpace(r.title + "\n" + r.body)
		if r.kind == "slack_msg" {
			if text, err = withReplies(ctx, db, r.source, r.ext, text); err != nil {
				return nil, err
			}
		}
		out = append(out, &unit{target: r.id, label: itemLabel(r.kind, r.ext), context: clipBytes(text, MaxItemBytes)})
	}
	return out, nil
}

// withReplies appends a Slack thread's replies to its root text.
func withReplies(ctx context.Context, db *sql.DB, sourceID, ts, root string) (string, error) {
	rows, err := db.QueryContext(ctx, `SELECT body FROM raw_items WHERE source_id = ? AND kind = 'slack_msg' AND parent_external_id = ?
		ORDER BY created_at, id LIMIT ?`, sourceID, ts, MaxReplies)
	if err != nil {
		return "", fmt.Errorf("slack replies: %w", err)
	}
	defer rows.Close()
	parts := []string{root}
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return "", err
		}
		parts = append(parts, "↳ "+body)
	}
	return strings.Join(parts, "\n"), rows.Err()
}

func itemLabel(kind, ext string) string {
	switch kind {
	case "pr":
		return "PR #" + ext
	case "issue":
		return "이슈 " + ext
	}
	return "Slack 스레드 " + ext
}

// clipBytes keeps at most n bytes without cutting a rune.
func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

// writeFlags stores the L1 answer of one item.
func writeFlags(ctx context.Context, r *runner, u *unit, o outcome) (written, error) {
	if o.Flags == nil {
		return written{}, errors.New("L1 outcome without flags")
	}
	t, err := json.Marshal(o.Flags.Topics)
	if err != nil {
		return written{}, err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO narrate_flags (item_id, has_decision, has_policy, topics_json, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (item_id) DO UPDATE SET has_decision = excluded.has_decision, has_policy = excluded.has_policy,
		topics_json = excluded.topics_json, updated_at = excluded.updated_at`, u.target, o.Flags.HasDecision, o.Flags.HasPolicy, string(t), id.Now())
	if err != nil {
		return written{}, fmt.Errorf("save L1 flags: %w", err)
	}
	return written{claimIDs: []string{}, questionIDs: []string{}}, nil
}
