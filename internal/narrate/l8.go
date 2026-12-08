package narrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/verify"
)

// L8 질문 다듬기: an extracted question card (a claim without evidence, a
// conflict, a TODO/FIXME comment) → one polite, concrete question for a
// senior person. The question's literals must be in its evidence; the
// original stays in body.narrated.originalQuestion.
func init() {
	register(&spec{
		point: llm.L8, bundle: 10,
		task: `Task: rewrite a question that came from an unsupported claim, a conflict or a code comment into one concrete question that can be sent as is to a senior developer or business owner.
- question.text: {question_style}. Use only identifiers and numbers from the evidence, with evidence ids.
- Do not change the meaning of the original question.
Schema: {"items":[{"target":"T1","question":{"text":"…?","evidenceIds":["E1"]}}]}`,
		frags: []string{"question_style", "one polite question sentence", "존댓말(…나요?/…까요?) 질문 한 문장"},
		count: `SELECT COUNT(*) FROM cards WHERE kind = 'question' AND origin = 'extracted' AND archived_at IS NULL`,
		load: func(ctx context.Context, db *sql.DB, limit int) ([]*unit, error) {
			return loadCards(ctx, db, `kind = 'question' AND origin = 'extracted' AND archived_at IS NULL`, `created_at, id`, limit, questionContext)
		},
		valid: func(it item) error {
			if it.Question == nil || it.Question.Text == "" {
				return errors.New("question is empty")
			}
			return nil
		},
		check: func(ctx context.Context, db *sql.DB, u *unit, it item, p *verify.Pack) (outcome, []verify.TargetLog, error) {
			c := newChecker(ctx, db, u, p)
			var err error
			if len(u.evidence) == 0 {
				c.o.Title = c.label("question", it.Question.Text) // nothing to cite: literals must be in the original
			} else if c.o.Question, err = c.one("question", it.Question); err != nil {
				return outcome{}, nil, err
			}
			c.o.Unknowns = nil // a question card does not spawn more questions
			return *c.o, c.logs, nil
		},
		write: func(ctx context.Context, r *runner, u *unit, o outcome) (written, error) {
			q := o.Title
			if o.Question != nil {
				q = o.Question.Text
			}
			return writeCard(ctx, r, u, o, nil, func(c cards.Card, body map[string]any) (*string, bool) {
				if q == "" || q == c.Title {
					return nil, false
				}
				orig := originalQuestion(c.Title, body)
				body["question"] = q
				body["narrated"] = map[string]any{"point": "L8", "originalQuestion": orig}
				t := clip(q, 120)
				return &t, true
			})
		},
	})
}

func originalQuestion(title string, body map[string]any) string {
	if q := str(body, "narrated", "originalQuestion"); q != "" {
		return q
	}
	if q := str(body, "question"); q != "" {
		return q
	}
	return title
}

// questionContext: the original question and why it was asked.
func questionContext(c cardRow) (string, string) {
	return "질문 카드", fmt.Sprintf("원래 질문: %s\n질문이 나온 이유: %s", originalQuestion(c.title, c.body), str(c.body, "why"))
}
