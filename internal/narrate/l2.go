package narrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/verify"
)

// L2 정책 문장화: an extracted policy card (code conditions, constants,
// messages and their code / document evidence) → a business-language title
// and narrated claims added next to the extracted ones.
func init() {
	register(&spec{
		point: llm.L2, bundle: 5,
		task: `Task: turn policy candidates (conditions, constants, validations and error messages in code) into business sentences a business owner can read.
- title: the rule in one line ({title_limit}). No numbers or identifiers that are not in the evidence.
- claims: one rule per sentence (condition → result). Numbers and identifiers exactly as written in the evidence.
- Say only what the code does; say why only when the evidence states it.
Schema: {"items":[{"target":"T1","title":"…","claims":[{"text":"…","evidenceIds":["E1"],"quote":"(optional) part of the evidence text, verbatim"}],"unknowns":[{"question":"…","why":"…"}]}]}`,
		frags: []string{"title_limit", "at most 80 characters", "40자 이내"},
		count: `SELECT COUNT(*) FROM cards WHERE kind = 'policy' AND origin = 'extracted' AND archived_at IS NULL`,
		load: func(ctx context.Context, db *sql.DB, limit int) ([]*unit, error) {
			return loadCards(ctx, db, `kind = 'policy' AND origin = 'extracted' AND archived_at IS NULL`,
				`COALESCE(json_extract(body_json, '$.score'), 0) DESC, id`, limit, policyContext)
		},
		valid: func(it item) error {
			if strings.TrimSpace(it.Title) == "" && len(it.Claims) == 0 {
				return errors.New("title and claims are both empty")
			}
			return nil
		},
		check: func(ctx context.Context, db *sql.DB, u *unit, it item, p *verify.Pack) (outcome, []verify.TargetLog, error) {
			c := newChecker(ctx, db, u, p)
			c.o.Title = c.label("title", it.Title)
			var err error
			if c.o.Claims, err = c.list("claims", it.Claims); err != nil {
				return outcome{}, nil, err
			}
			c.unknowns(it.Unknowns)
			return *c.o, c.logs, nil
		},
		write: func(ctx context.Context, r *runner, u *unit, o outcome) (written, error) {
			return writeCard(ctx, r, u, o, o.Claims, func(c cards.Card, body map[string]any) (*string, bool) {
				if o.Title == "" || o.Title == c.Title {
					return nil, false
				}
				body["narrated"] = map[string]any{"point": "L2", "title": o.Title, "originalTitle": originalTitle(c.Title, body)}
				return &o.Title, true
			})
		},
	})
}

// originalTitle is the card's title before narration renamed it.
func originalTitle(title string, body map[string]any) string {
	if t := str(body, "narrated", "originalTitle"); t != "" {
		return t
	}
	return title
}

// policyContext: the extracted title and rule (condition, effect, constants).
func policyContext(c cardRow) (string, string) {
	var b strings.Builder
	rule, _ := c.body["rule"].(map[string]any)
	for _, k := range []struct{ key, name string }{{"condition", "조건"}, {"effect", "결과"}} {
		if v, _ := rule[k.key].(string); v != "" {
			fmt.Fprintf(&b, "%s: %s\n", k.name, clip(v, 400))
		}
	}
	if consts, _ := rule["constants"].([]any); len(consts) > 0 {
		var parts []string
		for _, x := range consts {
			m, _ := x.(map[string]any)
			parts = append(parts, fmt.Sprintf("%v = %v", m["name"], m["value"]))
		}
		fmt.Fprintf(&b, "상수: %s\n", clip(strings.Join(parts, ", "), 400))
	}
	if at := strList(rule["enforcedAt"]); len(at) > 0 {
		fmt.Fprintf(&b, "적용 위치: %s\n", clip(strings.Join(at, ", "), 300))
	}
	return `정책 카드 "` + originalTitle(c.title, c.body) + `"`, strings.TrimSpace(b.String())
}

// strList reads a JSON array of strings.
func strList(v any) []string {
	arr, _ := v.([]any)
	var out []string
	for _, x := range arr {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}
