package narrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/verify"
)

// L5 용어 대응: an extracted term card (a code identifier and a Korean term
// seen together in documents) → a definition sentence and the identifiers
// that name it. The definition goes to body.term.definition and becomes a
// claim; identifiers must occur in the evidence.
func init() {
	register(&spec{
		point: llm.L5, bundle: 10,
		task: `Task: define a term from documents where a code identifier and a business term appear together.
- definition: what the term is, in one sentence, using only words from the evidence, with evidence ids. Keep the term itself as written in the evidence.
- identifiers: the code identifiers that name this term (only names actually written in the evidence).
- If the evidence does not show that the two name the same thing, leave definition empty and ask in unknowns.
Schema: {"items":[{"target":"T1","definition":{"text":"…","evidenceIds":["E1"]},"identifiers":["…"],"claims":[],"unknowns":[{"question":"…","why":"…"}]}]}`,
		count: `SELECT COUNT(*) FROM cards WHERE kind = 'term' AND origin = 'extracted' AND archived_at IS NULL`,
		load: func(ctx context.Context, db *sql.DB, limit int) ([]*unit, error) {
			return loadCards(ctx, db, `kind = 'term' AND origin = 'extracted' AND archived_at IS NULL`,
				`COALESCE(json_extract(body_json, '$.cooccurrence'), 0) DESC, id`, limit, termContext)
		},
		valid: func(it item) error {
			if it.Definition == nil && len(it.Unknowns) == 0 && len(it.Claims) == 0 {
				return errors.New("definition, claims and unknowns are all empty")
			}
			return nil
		},
		check: func(ctx context.Context, db *sql.DB, u *unit, it item, p *verify.Pack) (outcome, []verify.TargetLog, error) {
			c := newChecker(ctx, db, u, p)
			var err error
			if c.o.Definition, err = c.one("definition", it.Definition); err != nil {
				return outcome{}, nil, err
			}
			if c.o.Claims, err = c.list("claims", it.Claims); err != nil {
				return outcome{}, nil, err
			}
			c.o.Identifiers = knownIdentifiers(it.Identifiers, u.corpus())
			c.unknowns(it.Unknowns)
			return *c.o, c.logs, nil
		},
		write: func(ctx context.Context, r *runner, u *unit, o outcome) (written, error) {
			claims := o.Claims
			if o.Definition != nil {
				claims = append([]verify.Kept{*o.Definition}, claims...)
			}
			return writeCard(ctx, r, u, o, claims, func(_ cards.Card, body map[string]any) (*string, bool) {
				if term, ok := body["term"].(map[string]any); ok && o.Definition != nil {
					term["definition"] = o.Definition.Text
				}
				body["narrated"] = map[string]any{"point": "L5", "identifiers": nonNilList(o.Identifiers)}
				return nil, true
			})
		},
	})
}

// knownIdentifiers keeps the identifiers that occur as whole names in text.
func knownIdentifiers(ids []string, text string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.Trim(strings.TrimSpace(id), "`")
		if id == "" || seen[id] || !evidence.Verify("`"+id+"`", text).OK {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// termContext: the term label and the identifiers found with it.
func termContext(c cardRow) (string, string) {
	term, _ := c.body["term"].(map[string]any)
	ctx := fmt.Sprintf("용어: %s\n함께 나온 식별자: %s", str(term, "label"), strings.Join(strList(term["codeIdentifiers"]), ", "))
	return "용어 카드 " + c.title, ctx
}
