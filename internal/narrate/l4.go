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

// L4 컴포넌트 서술: an extracted system card (component paths, routes,
// tables, entrypoints and their code spans) → a business name, a one-line
// description and narrated claims. They live in body.narrated and as claims
// because the graph sync rewrites the card's title and component body.
func init() {
	register(&spec{
		point: llm.L4, bundle: 3,
		task: `Task: describe a component (a bundle of code in one repository) for someone who sees it for the first time.
- name: a business name ({name_limit}), made only from the paths and names in the reference or words in the evidence.
- oneLine: what this component does, in one sentence, with evidence ids.
- claims: what routes, DB tables and main functions do, one per sentence. Identifiers exactly as in the evidence, in backticks.
Schema: {"items":[{"target":"T1","name":"…","oneLine":{"text":"…","evidenceIds":["E1"]},"claims":[{"text":"…","evidenceIds":["E2"]}],"unknowns":[{"question":"…","why":"…"}]}]}`,
		frags: []string{"name_limit", "at most 40 characters", "20자 이내"},
		count: `SELECT COUNT(*) FROM cards WHERE kind = 'system' AND origin = 'extracted' AND archived_at IS NULL`,
		load: func(ctx context.Context, db *sql.DB, limit int) ([]*unit, error) {
			return loadCards(ctx, db, `kind = 'system' AND origin = 'extracted' AND archived_at IS NULL`, `title, id`, limit, componentContext)
		},
		valid: func(it item) error {
			if it.OneLine == nil && len(it.Claims) == 0 && strings.TrimSpace(it.Name) == "" {
				return errors.New("name, oneLine and claims are all empty")
			}
			return nil
		},
		check: func(ctx context.Context, db *sql.DB, u *unit, it item, p *verify.Pack) (outcome, []verify.TargetLog, error) {
			c := newChecker(ctx, db, u, p)
			c.o.Name = c.label("name", it.Name)
			var err error
			if c.o.OneLine, err = c.one("oneLine", it.OneLine); err != nil {
				return outcome{}, nil, err
			}
			if c.o.Claims, err = c.list("claims", it.Claims); err != nil {
				return outcome{}, nil, err
			}
			c.unknowns(it.Unknowns)
			return *c.o, c.logs, nil
		},
		write: func(ctx context.Context, r *runner, u *unit, o outcome) (written, error) {
			claims := o.Claims
			if o.OneLine != nil {
				claims = append([]verify.Kept{*o.OneLine}, claims...)
			}
			return writeCard(ctx, r, u, o, claims, func(_ cards.Card, body map[string]any) (*string, bool) {
				n := map[string]any{"point": "L4", "name": o.Name}
				if o.OneLine != nil {
					n["oneLine"], n["oneLineGrade"] = o.OneLine.Text, o.OneLine.Grade
				}
				body["narrated"] = n
				return nil, true
			})
		},
	})
}

// componentContext: the component's repository, paths, routes, tables and entrypoints.
func componentContext(c cardRow) (string, string) {
	comp, _ := c.body["component"].(map[string]any)
	var b strings.Builder
	fmt.Fprintf(&b, "저장소: %s · 규칙: %s\n", str(comp, "repo"), str(comp, "rule"))
	for _, f := range []struct{ key, name string }{{"paths", "경로"}, {"entrypoints", "진입점"}, {"routes", "라우트"}, {"tables", "DB 표"}} {
		if l := strList(comp[f.key]); len(l) > 0 {
			fmt.Fprintf(&b, "%s: %s\n", f.name, clip(strings.Join(l[:min(len(l), 15)], ", "), 600))
		}
	}
	for _, f := range []struct{ key, name string }{{"dependsOn", "의존하는 컴포넌트 수"}, {"dependedBy", "의존받는 컴포넌트 수"}} {
		if l := strList(comp[f.key]); len(l) > 0 {
			fmt.Fprintf(&b, "%s: %d\n", f.name, len(l))
		}
	}
	return "컴포넌트 " + c.title, strings.TrimSpace(b.String())
}
