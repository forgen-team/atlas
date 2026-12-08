package policy

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/filerole"
)

// storedTerms / storedRules bound the term and document-rule candidates kept.
const (
	storedTerms = 500
	storedRules = 500
	maxDocRules = 20000
)

// readDocs reads every document section once: term co-occurrence and rule
// sentences, each graded against the code (docmatch.go).
func (sc *scanned) readDocs(ctx context.Context, db *sql.DB, doc *corpus, opt Options) ([]termPair, []docRule, error) {
	vocab, err := codeVocab(ctx, db, doc.snaps)
	if err != nil {
		return nil, nil, err
	}
	ts := newTermStats(vocab)
	var rules []docRule
	if err := doc.each(ctx, sc.docs, func(sec section) {
		ts.add(sec)
		docRulesOf(sec, &rules, maxDocRules)
	}); err != nil {
		return nil, nil, err
	}
	terms := ts.best(storedTerms)
	graded, err := sc.gradeRules(ctx, db, rules, terms)
	return terms, graded, err
}

// gradeRules merges the same sentence found in several places into one rule
// and grades each against the code: its topic words (with the code words the
// term pairs give its Korean nouns) must be stated with its value.
func (sc *scanned) gradeRules(ctx context.Context, db *sql.DB, rules []docRule, terms []termPair) ([]docRule, error) {
	kor2code := map[string][]string{}
	for _, p := range terms {
		kor2code[p.kor] = append(kor2code[p.kor], singular(p.word))
	}
	ix := newCodeIndex(sc.signals)
	text := newCodeText(sc.texts)
	var out []docRule
	seen := map[string]int{} // normalized sentence → index in out
	for _, r := range rules {
		if i, dup := seen[r.norm]; dup {
			if k := &out[i]; k.h.ref.where() != r.h.ref.where() || k.h.line != r.h.line {
				k.also = append(k.also, r.h) // the same rule elsewhere: one candidate, more evidence
			}
			continue
		}
		if len(out) == storedRules {
			continue
		}
		r.keys = ruleKeys(r.phrase, kor2code)
		r.alias = map[string]string{}
		for _, k := range r.keys {
			for _, w := range kor2code[k] {
				r.alias[w] = k
			}
		}
		r.match = ix.match(r.number, r.unit, r.dir, r.keys, r.alias)
		if err := sc.textMatch(ctx, db, text, ix, &r); err != nil {
			return nil, err
		}
		seen[r.norm] = len(out)
		out = append(out, r)
	}
	return out, nil
}

// ruleSignal is the code signal a strong rule was matched to.
func (sc *scanned) ruleSignal(r docRule) (Signal, bool) {
	if r.match.grade != RuleStrong || r.match.sig < 0 || r.match.sig >= len(sc.signals) {
		return Signal{}, false
	}
	return sc.signals[r.match.sig], true
}

// sideCands are the term and question candidates with what their cards need.
type sideCands struct {
	terms, questions []*Candidate
	pairs            map[string]termPair
	comments         map[string]Comment
	rules            map[string]docRule
	ruleHits         map[*Candidate][]DocHit // strong rules, by the policy candidate stating them
	grades           map[string]int
}

func buildSide(sc *scanned, policies []*Candidate, terms []termPair, rules []docRule) sideCands {
	sd := sideCands{pairs: map[string]termPair{}, comments: map[string]Comment{}, rules: map[string]docRule{},
		ruleHits: map[*Candidate][]DocHit{}, grades: map[string]int{}}
	for _, p := range terms {
		c := &Candidate{Kind: KindTerm, Key: "term:" + p.word + "|" + p.kor, State: StateLive, Source: p.quote.h.ref.source, Path: p.quote.h.ref.path,
			Title:     clip(fmt.Sprintf(sc.lang.Pick("Term candidate: %s ↔ %s (%d sections)", "용어 후보: %s ↔ %s (%d개 절)"), p.kor, p.quote.token, p.count), 90),
			Score:     math.Round(float64(p.count)*p.assoc*100) / 100,
			Breakdown: map[string]float64{"cooccurrence": float64(p.count), "association": math.Round(p.assoc*100) / 100},
			Signals:   []Signal{{Kind: "term", Name: p.word, Value: p.kor, Text: p.quote.h.text, Path: p.quote.h.ref.where(), Start: p.quote.h.line}}}
		c.InputHash = textHash(c.Key + "\x00" + p.quote.h.text + "\x00" + fmt.Sprint(p.count))
		sd.terms, sd.pairs[c.Key] = append(sd.terms, c), p
	}
	for _, cm := range sc.comments {
		key := "comment:" + cm.Source + "|" + cm.Path + "|" + cm.Hash
		if _, dup := sd.comments[key]; dup {
			continue // the same comment twice in one file is one question
		}
		c := &Candidate{Kind: KindQuestion, Key: key, State: StateLive,
			Title: clip(sc.lang.Pick("Comment ", "주석 ")+cm.Tag+": "+withoutTag(cm.Tag, cm.Text), 90), Source: cm.Source, Path: cm.Path, Symbol: cm.Symbol,
			Signals: []Signal{{Kind: "comment", Source: cm.Source, SnapshotID: cm.SnapshotID, Path: cm.Path, Start: cm.Line, End: cm.Line,
				Symbol: cm.Symbol, Name: cm.Tag, Text: cm.Text, Hash: cm.Hash}}}
		c.InputHash = cm.Hash
		commentScore(c, cm, sc.churn[sc.sourceID[cm.Source]+":"+cm.Path])
		sd.questions, sd.comments[c.Key] = append(sd.questions, c), cm
	}
	bySig := map[string]*Candidate{}
	for _, c := range policies {
		for _, s := range c.Signals {
			bySig[sigKey(s)] = c
		}
	}
	for _, r := range rules {
		sd.grades[r.match.grade]++
		if s, ok := sc.ruleSignal(r); ok {
			if c := bySig[sigKey(s)]; c != nil {
				sd.ruleHits[c] = append(sd.ruleHits[c], ruleHit(r, c, s))
				continue
			}
		}
		if r.match.grade == RuleStrong {
			continue // stated by code that is no policy candidate: implemented, nothing to link
		}
		score := map[string]float64{RuleWeak: 2, RuleNone: 1}[r.match.grade]
		c := &Candidate{Kind: KindQuestion, Key: "doc:" + textHash(r.norm), State: StateLive, Source: r.h.ref.source, Path: r.h.ref.path,
			Title: clip(sc.lang.Pick("Not confirmed in code: ", "구현 확인 안 됨: ")+r.phrase, 90), Score: score, Breakdown: map[string]float64{"docRule": 1, r.match.grade: score},
			Signals: []Signal{{Kind: "doc_rule", Path: r.h.ref.where(), Start: r.h.line, Text: r.phrase, Value: r.number, Name: r.match.grade}}}
		where := r.h.ref.where()
		for _, h := range r.also {
			where += "\x00" + h.ref.where()
		}
		c.InputHash = textHash(r.phrase + "\x00" + where + "\x00" + r.match.grade)
		sd.questions, sd.rules[c.Key] = append(sd.questions, c), r
	}
	sortByScore(sd.terms)
	sortByScore(sd.questions)
	return sd
}

func sigKey(s Signal) string {
	return s.Source + "|" + s.Path + "|" + s.Kind + "|" + fmt.Sprint(s.Start, "-", s.End) + "|" + s.Hash
}

// ruleHit is the document line of a strong rule as a match of the policy
// candidate whose signal s states its value.
func ruleHit(r docRule, c *Candidate, s Signal) DocHit {
	i := 0
	for k, o := range c.Signals {
		if sigKey(o) == sigKey(s) {
			i = k
		}
	}
	return DocHit{Probe: strings.Join(r.match.keys, " · "), Kind: "rule", Value: r.number, Where: r.h.ref.where(), Line: r.h.line,
		Quote: r.h.text, Numbers: []string{r.number}, Signal: i, hit: r.h}
}

var tagWeight = map[string]float64{"WARN": 2, "FIXME": 1.5, "HACK": 1.5, "XXX": 1, "TODO": 1}

func commentScore(c *Candidate, cm Comment, churn int) {
	b := map[string]float64{"tag": tagWeight[cm.Tag]}
	for _, w := range words(cm.Path) {
		if domainWords[w] {
			b["domain"] = 2
		}
	}
	if filerole.IsTest(cm.Path) {
		b["test"] = -1
	}
	if churn > 0 {
		b["churn"] = math.Round(math.Min(2, 0.5*math.Log2(1+float64(churn)))*100) / 100
	}
	for _, v := range b {
		c.Score += v
	}
	c.Breakdown = b
}

// makeCards stores the side candidates and makes the cards of the top
// candidates of each kind that have none yet.
func makeCards(ctx context.Context, db *sql.DB, ws, group string, doc *corpus, sc *scanned, policies []*Candidate,
	sd sideCands, opt Options, res *Result) error {
	res.DocRules, res.DocRuleGrades = len(sd.rules), sd.grades
	for _, k := range []struct {
		kind  string
		cands []*Candidate
	}{{KindTerm, sd.terms}, {KindQuestion, sd.questions}} {
		ch, err := persist(ctx, db, ws, group, k.kind, k.cands)
		if err != nil {
			return err
		}
		res.Changes.add(ch)
	}
	if err := retireOrphanDocCards(ctx, db, ws, &res.Changes); err != nil {
		return err
	}
	dropped, err := dropWordOnlyClaims(ctx, db, ws)
	if err != nil {
		return err
	}
	res.Cards.WordOnly = dropped
	m := &cardMaker{db: db, ws: ws, doc: doc, ruleHits: sd.ruleHits, lang: sc.lang}
	rules := make([]*Candidate, 0, len(policies))
	var others []*Candidate
	for _, c := range policies {
		if ruleShaped(c) {
			rules = append(rules, c)
		} else {
			others = append(others, c)
		}
	}
	res.Cards.NotRule = len(others)
	if res.Cards.Retired, err = retireNonRules(ctx, db, others); err != nil {
		return err
	}
	if err := retitleCards(ctx, db, rules); err != nil {
		return err
	}
	if err := m.each(ctx, rules, opt.CardLimit, res, m.policyCard); err != nil {
		return err
	}
	// a policy candidate a document rule backs gets its card even past the limit
	backed := make([]*Candidate, 0, len(sd.ruleHits))
	for c := range sd.ruleHits {
		backed = append(backed, c)
	}
	sortByScore(backed)
	if err := m.each(ctx, backed, len(backed), res, m.policyCard); err != nil {
		return err
	}
	if err := plainSummaries(ctx, db, append(rules, backed...), SharedConstants(policies), sc.lang); err != nil {
		return err
	}
	if err := m.backRules(ctx, res); err != nil {
		return err
	}
	if err := m.each(ctx, sd.terms, opt.TermLimit, res, func(ctx context.Context, c *Candidate) (cards.Card, error) {
		return m.termCard(ctx, c, sd.pairs[c.Key])
	}); err != nil {
		return err
	}
	var comments, docRules []*Candidate
	for _, c := range sd.questions {
		if _, ok := sd.comments[c.Key]; ok {
			comments = append(comments, c)
		} else {
			docRules = append(docRules, c)
		}
	}
	if err := undoubleTags(ctx, db, comments); err != nil {
		return err
	}
	if err := m.each(ctx, comments, opt.QuestionLimit, res, func(ctx context.Context, c *Candidate) (cards.Card, error) {
		return m.commentCard(ctx, c, sd.comments[c.Key])
	}); err != nil {
		return err
	}
	if err := m.each(ctx, docRules, opt.DocQuestionLimit, res, func(ctx context.Context, c *Candidate) (cards.Card, error) {
		return m.docRuleCard(ctx, c, sd.rules[c.Key])
	}); err != nil {
		return err
	}
	if err := attachComponents(ctx, db, ws, sc.sourceID, res); err != nil {
		return err
	}
	return countCards(ctx, db, ws, res)
}

func (ch *Changes) add(o Changes) {
	ch.New += o.New
	ch.Changed += o.Changed
	ch.Same += o.Same
	ch.Gone += o.Gone
	ch.Returned += o.Returned
	ch.Events += o.Events
	ch.Retired += o.Retired
}

// each makes the card of each of the first limit candidates that has none.
func (m *cardMaker) each(ctx context.Context, list []*Candidate, limit int, res *Result, mk func(context.Context, *Candidate) (cards.Card, error)) error {
	for _, c := range list[:min(limit, len(list))] {
		if c.CardID != "" {
			continue
		}
		card, err := mk(ctx, c)
		if errors.Is(err, errNoClaim) {
			res.Cards.Skipped++
			continue
		}
		if err != nil {
			return fmt.Errorf("card for candidate %s: %w", c.Key, err)
		}
		c.CardID = card.ID
		if err := setCard(ctx, m.db, c); err != nil {
			return err
		}
	}
	return nil
}

// countCards counts every card made from candidates, by kind and grade.
func countCards(ctx context.Context, db *sql.DB, ws string, res *Result) error {
	res.Cards.ByKind, res.Cards.ByGrade = map[string]int{}, map[string]int{}
	rows, err := db.QueryContext(ctx, `SELECT c.kind, c.grade, c.conflict, COUNT(*) FROM cards c JOIN policy_candidates p ON p.card_id = c.id
		WHERE p.workspace_id = ? GROUP BY c.kind, c.grade, c.conflict`, ws)
	if err != nil {
		return fmt.Errorf("count cards: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind, grade string
		var conflict bool
		var n int
		if err := rows.Scan(&kind, &grade, &conflict, &n); err != nil {
			return err
		}
		res.Cards.ByKind[kind] += n
		res.Cards.ByGrade[kind+":"+grade] += n
		if conflict {
			res.Cards.ByGrade[kind+":conflict"] += n
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return countDocs(ctx, db, ws, res)
}

// countDocs sums the document matches / conflicts / word-only lines of carded candidates.
func countDocs(ctx context.Context, db *sql.DB, ws string, res *Result) error {
	return db.QueryRowContext(ctx, `SELECT COALESCE(SUM(json_array_length(docs_json, '$.matches')), 0),
		COALESCE(SUM(json_array_length(docs_json, '$.conflicts')), 0), COALESCE(SUM(json_array_length(docs_json, '$.wordOnly')), 0) FROM policy_candidates
		WHERE workspace_id = ? AND card_id IS NOT NULL AND json_type(docs_json, '$.matches') = 'array'`, ws).Scan(&res.Docs.Matches, &res.Docs.Conflicts, &res.Docs.WordOnly)
}

// reTagLead is a comment tag at the start of the comment text ("TODO: …", "fixme - …").
var reTagLead = regexp.MustCompile(`(?i)^\s*(TODO|FIXME|HACK|XXX|WARN)\b[\s:：.,-]*`)

// withoutTag is the comment text without its leading tag, which the title
// already says ("Comment TODO: " + "TODO: x" read "TODO: TODO: x").
func withoutTag(tag, text string) string {
	if m := reTagLead.FindStringSubmatch(text); m != nil && strings.EqualFold(m[1], tag) {
		if rest := strings.TrimSpace(text[len(m[0]):]); rest != "" {
			return rest
		}
	}
	return text
}

// reDoubledTag is a card title made before withoutTag: "Comment TODO: TODO: x".
var reDoubledTag = regexp.MustCompile(`(?i)((?:Comment|주석) (TODO|FIXME|HACK|XXX|WARN): )(TODO|FIXME|HACK|XXX|WARN)\b[\s:：.,-]*`)

// undoubled removes a repeated tag from a card title (false: none there).
func undoubled(title string) (string, bool) {
	m := reDoubledTag.FindStringSubmatchIndex(title)
	if m == nil || !strings.EqualFold(title[m[4]:m[5]], title[m[6]:m[7]]) || strings.TrimSpace(title[m[1]:]) == "" {
		return title, false
	}
	return title[:m[3]] + title[m[1]:], true
}

// undoubleTags retitles earlier comment question cards whose title repeats
// the tag; only an untouched extracted card, as retitleCards.
func undoubleTags(ctx context.Context, db *sql.DB, list []*Candidate) error {
	for _, c := range list {
		if c.CardID == "" {
			continue
		}
		var title, origin string
		err := db.QueryRowContext(ctx, `SELECT title, origin FROM cards WHERE id = ?`, c.CardID).Scan(&title, &origin)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("card %s title: %w", c.CardID, err)
		}
		fixed, doubled := undoubled(title)
		if !doubled || origin != "extracted" {
			continue
		}
		ok, err := untouched(ctx, db, c.CardID)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if _, err := cards.Update(ctx, db, c.CardID, cards.Patch{Title: &fixed}); err != nil {
			return fmt.Errorf("retitle card %s: %w", c.CardID, err)
		}
	}
	return nil
}
