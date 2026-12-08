package narrate

import (
	"context"
	"database/sql"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/verify"
)

// checker runs the citation check for one target, counting and logging.
type checker struct {
	ctx  context.Context
	db   *sql.DB
	u    *unit
	p    *verify.Pack
	o    *outcome
	logs []verify.TargetLog
}

func newChecker(ctx context.Context, db *sql.DB, u *unit, p *verify.Pack) *checker {
	return &checker{ctx: ctx, db: db, u: u, p: p, o: &outcome{Claims: []verify.Kept{}, Unknowns: []verify.Unknown{}}}
}

// list checks sentences of one output field; unknown ones join the outcome's unknowns.
func (c *checker) list(field string, sents []verify.Sentence) ([]verify.Kept, error) {
	if len(sents) == 0 {
		return []verify.Kept{}, nil
	}
	res, err := verify.Check(c.ctx, c.db, c.p, sents, verify.Options{Allowed: c.u.refs})
	if err != nil {
		return nil, err
	}
	c.o.Kept += len(res.Kept)
	c.o.Dropped += res.Dropped()
	c.o.Unknowns = append(c.o.Unknowns, res.Unknowns...)
	c.logs = append(c.logs, verify.TargetLog{Field: field, Log: res.Log})
	return res.Kept, nil
}

// one checks a single optional sentence (nil when absent or removed).
func (c *checker) one(field string, s *verify.Sentence) (*verify.Kept, error) {
	if s == nil || strings.TrimSpace(s.Text) == "" {
		return nil, nil
	}
	kept, err := c.list(field, []verify.Sentence{*s})
	if err != nil || len(kept) == 0 {
		return nil, err
	}
	return &kept[0], nil
}

// unknowns adds the model's own questions.
func (c *checker) unknowns(list []verify.Unknown) {
	for _, u := range list {
		if q := strings.TrimSpace(u.Question); q != "" {
			c.o.Unknowns = append(c.o.Unknowns, verify.Unknown{Question: clip(q, 200), Why: clip(strings.TrimSpace(u.Why), 300)})
		}
	}
}

// label checks a free-text label (title, name): every literal it states must
// be in the target's evidence quotes or reference text. It returns "" when not.
func (c *checker) label(field, text string) string {
	text = clip(verify.CleanText(text), 120)
	if text == "" {
		return ""
	}
	v := evidence.Verify(text, c.u.corpus())
	entry := verify.Entry{Text: text, Status: verify.StatusKept}
	if len(v.Missing) > 0 {
		entry.Status, entry.Reason, entry.Missing = verify.StatusDropped, verify.ReasonLiteralMissing, v.Missing
		text = ""
		c.o.Dropped++
	}
	c.logs = append(c.logs, verify.TargetLog{Field: field, Log: []verify.Entry{entry}})
	return text
}

// corpus is all the text of a unit a label may draw on.
func (u *unit) corpus() string {
	var b strings.Builder
	b.WriteString(u.label)
	b.WriteByte('\n')
	b.WriteString(u.context)
	for _, ev := range u.evidence {
		b.WriteByte('\n')
		b.WriteString(ev.Quote)
	}
	return b.String()
}

// clip keeps at most n runes.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
