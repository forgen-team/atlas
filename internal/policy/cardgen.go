package policy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/outlang"
)

// maxClaims is how many signals of a candidate become claims; maxPlaces is
// how many code places one claim cites when the rule is written in several.
const (
	maxClaims = 6
	maxPlaces = 8
)

// errNoClaim: no template sentence of the candidate verified against its code.
var errNoClaim = errors.New("no verifiable claim")

// cardMaker creates cards for one run.
type cardMaker struct {
	db       *sql.DB
	ws       string
	doc      *corpus
	ruleHits map[*Candidate][]DocHit // strong document rules of each policy candidate
	fresh    map[*Candidate]bool     // policy cards made this run
	lang     outlang.Lang            // output language of titles and claims
}

// policyCard makes the policy card of a candidate (origin extracted): one
// claim per signal (template sentence + code_span evidence), document hits
// added as doc evidence, value hits as claims comparing code and document.
func (m *cardMaker) policyCard(ctx context.Context, c *Candidate) (cards.Card, error) {
	checked := c.Docs.Matches != nil // by the document check of the run (checkDocs)
	if !checked {
		if err := matchDocs(ctx, m.doc, c); err != nil {
			return cards.Card{}, err
		}
	}
	order := claimOrder(c.Signals)
	claims := map[int]*cards.NewClaim{}
	codeEv := map[int]evidence.Evidence{}
	byText := map[string]int{} // one rule in several places: one claim, every place its evidence
	var list []int
	for _, i := range order {
		cl, ev, err := m.signalClaim(ctx, c.Signals[i])
		if err != nil {
			return cards.Card{}, err
		}
		if cl == nil {
			continue
		}
		j, dup := byText[cl.Text]
		if dup && len(claims[j].EvidenceIDs) >= maxPlaces || !dup && len(list) == maxClaims {
			continue
		}
		if err := evidence.Save(ctx, m.db, &ev); err != nil {
			return cards.Card{}, err
		}
		if dup {
			claims[j].EvidenceIDs = append(claims[j].EvidenceIDs, ev.ID)
			continue
		}
		cl.EvidenceIDs = []string{ev.ID}
		byText[cl.Text] = i
		claims[i], codeEv[i] = cl, ev
		list = append(list, i)
	}
	if len(list) == 0 {
		return cards.Card{}, errNoClaim
	}
	extra, err := m.docClaims(ctx, c, claims, codeEv)
	if err != nil {
		return cards.Card{}, err
	}
	if !checked {
		c.Docs.Matches = append(c.Docs.Matches, m.ruleHits[c]...) // linked by backRules
	}
	body, err := policyBody(c, codeEv)
	if err != nil {
		return cards.Card{}, err
	}
	in := cards.NewCard{WorkspaceID: m.ws, Kind: "policy", Title: c.Title, Origin: "extracted", CandidateID: c.ID, Body: body}
	for _, i := range list {
		in.Claims = append(in.Claims, *claims[i])
	}
	in.Claims = append(in.Claims, extra...)
	created, err := cards.Create(ctx, m.db, in)
	if err != nil {
		return cards.Card{}, err
	}
	if m.fresh == nil {
		m.fresh = map[*Candidate]bool{}
	}
	m.fresh[c] = true
	return created.Card, m.linkSymbols(ctx, created.Card.ID, c)
}

// claimOrder: strongest kinds first, messages before others, source order otherwise.
func claimOrder(sigs []Signal) []int {
	idx := make([]int, len(sigs))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		x, y := sigs[idx[a]], sigs[idx[b]]
		if kindWeight[x.Kind] != kindWeight[y.Kind] {
			return kindWeight[x.Kind] > kindWeight[y.Kind]
		}
		return x.Message != "" && y.Message == ""
	})
	return idx
}

// signalClaim reads the signal's code evidence (not saved yet) and returns
// its claim, or nil when no template sentence verifies against the quote.
func (m *cardMaker) signalClaim(ctx context.Context, s Signal) (*cards.NewClaim, evidence.Evidence, error) {
	ev, err := evidence.CodeSpan(ctx, m.db, m.ws, s.SnapshotID, s.Path, s.Start, s.End, s.Symbol)
	if err != nil {
		return nil, ev, err
	}
	text, ok := pickClaim(s, ev.Quote, m.lang)
	if !ok {
		return nil, ev, nil
	}
	return &cards.NewClaim{Text: text}, ev, nil
}

// docClaims attaches message / code-value hits to their signal's claim and
// returns one extra claim per value hit (match or conflict).
func (m *cardMaker) docClaims(ctx context.Context, c *Candidate, claims map[int]*cards.NewClaim, codeEv map[int]evidence.Evidence) ([]cards.NewClaim, error) {
	var extra []cards.NewClaim
	all := append(append([]DocHit{}, c.Docs.Matches...), c.Docs.Conflicts...)
	for _, d := range all {
		cl, ok := claims[d.Signal]
		if !ok {
			continue
		}
		quote := d.Quote
		if d.Kind == "message" {
			quote = d.Probe
		}
		ev, err := docEvidence(ctx, m.db, m.doc, m.ws, d.hit, quote)
		if err != nil {
			return nil, err
		}
		if err := evidence.Save(ctx, m.db, &ev); err != nil {
			return nil, err
		}
		// a name in a ticket is about the code, not the rule's wording: no
		// claim evidence; rule hits are linked by backRules
		if d.Kind == "identifier" || d.Kind == "rule" {
			continue
		}
		if d.Kind != "value" {
			cl.EvidenceIDs = append(cl.EvidenceIDs, ev.ID)
			continue
		}
		if text := valueClaim(c.Signals[d.Signal], d, m.lang); text != "" && evidence.Verify(text, codeEv[d.Signal].Quote).OK {
			extra = append(extra, cards.NewClaim{Text: text, EvidenceIDs: []string{codeEv[d.Signal].ID, ev.ID}})
		}
	}
	return extra, nil
}

type ruleConst struct {
	Name       string `json:"name"`
	Value      string `json:"value"`
	EvidenceID string `json:"evidenceId"`
}

// policyBody is the §4.3 policy body: rule{condition, effect, constants,
// enforcedAt, tests, docRefs} and the candidate id.
func policyBody(c *Candidate, codeEv map[int]evidence.Evidence) (json.RawMessage, error) {
	var conds, effects, enforced, tests, docRefs []string
	consts := []ruleConst{}
	for i, s := range c.Signals {
		switch s.Kind {
		case SigConstant:
			if ev, ok := codeEv[i]; ok {
				consts = append(consts, ruleConst{Name: s.Name, Value: s.Value, EvidenceID: ev.ID})
			}
		case SigCondition, SigPermission, SigDateTime:
			conds = append(conds, s.Text)
			effects = append(effects, s.EffectText)
		case SigTest:
			tests = append(tests, s.Name)
		}
		if s.Symbol != "" {
			enforced = append(enforced, s.Symbol)
		}
	}
	for _, d := range c.Docs.Matches {
		docRefs = append(docRefs, d.Where)
	}
	body := map[string]any{"rule": map[string]any{"condition": strings.Join(uniq(conds), " / "), "effect": strings.Join(uniq(effects), " / "),
		"constants": consts, "enforcedAt": nonNil(uniq(enforced)), "tests": nonNil(uniq(tests)), "docRefs": nonNil(uniq(docRefs))},
		"candidateId": c.ID, "score": c.Score, "docConflicts": len(c.Docs.Conflicts)}
	return json.Marshal(body)
}

func nonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// linkSymbols adds implements links card → symbol (method static).
func (m *cardMaker) linkSymbols(ctx context.Context, cardID string, c *Candidate) error {
	done := map[string]bool{}
	for _, s := range c.Signals {
		if s.Symbol == "" || done[s.Symbol] || s.Kind == SigTest {
			continue
		}
		done[s.Symbol] = true
		if _, err := cards.AddLink(ctx, m.db, cards.Link{WorkspaceID: m.ws, FromKind: "card", FromID: cardID, ToKind: "symbol",
			ToID: s.Symbol, Rel: "implements", Method: "static"}); err != nil {
			return err
		}
	}
	return nil
}

// termCard: claim "code `x` and document term 'y' appear in the same section"
// with the document line as evidence (graded doc).
func (m *cardMaker) termCard(ctx context.Context, c *Candidate, p termPair) (cards.Card, error) {
	ev, err := docEvidence(ctx, m.db, m.doc, m.ws, p.quote.h, p.quote.h.text)
	if err != nil {
		return cards.Card{}, err
	}
	if err := evidence.Save(ctx, m.db, &ev); err != nil {
		return cards.Card{}, err
	}
	body, err := json.Marshal(map[string]any{"term": map[string]any{"label": p.kor, "aliases": []string{}, "codeIdentifiers": uniq([]string{p.quote.token, p.word}),
		"definition": "", "notSameAs": []string{}}, "cooccurrence": p.count, "association": p.assoc, "candidateId": c.ID})
	if err != nil {
		return cards.Card{}, err
	}
	created, err := cards.Create(ctx, m.db, cards.NewCard{WorkspaceID: m.ws, Kind: "term", Title: c.Title, Origin: "extracted", CandidateID: c.ID,
		Body: body, Claims: []cards.NewClaim{{Text: termClaim(p, m.lang), EvidenceIDs: []string{ev.ID}}}})
	return created.Card, err
}

// commentCard: a TODO/FIXME/HACK or "do not touch" comment as a question
// card, the comment line as code evidence.
func (m *cardMaker) commentCard(ctx context.Context, c *Candidate, cm Comment) (cards.Card, error) {
	ev, err := evidence.CodeSpan(ctx, m.db, m.ws, cm.SnapshotID, cm.Path, cm.Line, cm.Line, cm.Symbol)
	if err != nil {
		return cards.Card{}, err
	}
	claim := m.lang.Pick("Comment: ", "주석: ") + quoted(cut(commentText(ev.Quote), 100))
	if !evidence.Verify(claim, ev.Quote).OK {
		return cards.Card{}, errNoClaim
	}
	if err := evidence.Save(ctx, m.db, &ev); err != nil {
		return cards.Card{}, err
	}
	q := map[string]string{"WARN": "이 코드를 바꾸면 안 되는 이유는?", "TODO": "이 할 일은 아직 남아 있나?", "FIXME": "이 문제는 고쳐졌나?",
		"HACK": "이 임시 처리를 둔 이유와 정식 해법은?", "XXX": "이 주석이 가리키는 문제는?"}[cm.Tag]
	why := "코드 주석(" + cm.Tag + ")"
	if m.lang != outlang.KO {
		q = map[string]string{"WARN": "Why must this code not be changed?", "TODO": "Is this to-do still open?", "FIXME": "Has this problem been fixed?",
			"HACK": "Why is this workaround here, and what is the proper fix?", "XXX": "What problem does this comment point at?"}[cm.Tag]
		why = "Code comment (" + cm.Tag + ")"
	}
	return m.question(ctx, c, q+" — "+c.Title, why, claim, ev.ID)
}

// backRules links each strong document rule to the policy card stating its
// value: the document line as evidence that explains the card (DESIGN §12.1
// "문서 규칙 코드 대조"), and keeps it in the candidate's document check.
// Cards a person touched (reviewed, archived) are left alone; a link or a
// match already there is not added again.
func (m *cardMaker) backRules(ctx context.Context, res *Result) error {
	list := make([]*Candidate, 0, len(m.ruleHits))
	for c := range m.ruleHits {
		list = append(list, c)
	}
	sort.Slice(list, func(a, b int) bool { return list[a].Key < list[b].Key })
	for _, c := range list {
		if c.CardID != "" {
			ok, err := untouched(ctx, m.db, c.CardID)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			for _, d := range m.ruleHits[c] {
				linked, err := m.linkRule(ctx, c.CardID, d)
				if err != nil {
					return err
				}
				if linked {
					res.Cards.RuleLinks++
				}
			}
		}
		if !m.fresh[c] { // a card made this run stored its matches already
			if err := addDocMatches(ctx, m.db, c.ID, m.ruleHits[c]); err != nil {
				return err
			}
		}
	}
	return nil
}

// untouched: an extracted card no person reviewed, detached evidence from or archived.
func untouched(ctx context.Context, db *sql.DB, cardID string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cards c WHERE c.id = ? AND c.status = 'unreviewed' AND c.archived_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM reviews r WHERE (r.target_kind = 'card' AND r.target_id = c.id)
			OR (r.target_kind = 'claim' AND r.target_id IN (SELECT id FROM claims WHERE card_id = c.id)))
		AND NOT EXISTS (SELECT 1 FROM claim_evidence_detached d WHERE d.undone_at IS NULL AND d.claim_id IN (SELECT id FROM claims WHERE card_id = c.id))`, cardID).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("card %s state: %w", cardID, err)
	}
	return n == 1, nil
}

// retitleCards gives an earlier card the title of its candidate when the
// workspace's output language changed, or an earlier run titled a rule of
// several places after one of them: only an untouched extracted card whose
// title is still one of the candidate's former titles. A card a person
// reviewed or renamed, or narration retitled, keeps its title; the claims
// stay as they were made.
func retitleCards(ctx context.Context, db *sql.DB, list []*Candidate) error {
	for _, c := range list {
		if c.CardID == "" || !slices.ContainsFunc(c.formerTitles, func(t string) bool { return t != c.Title }) {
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
		if title == c.Title || !slices.Contains(c.formerTitles, title) || origin != "extracted" {
			continue
		}
		ok, err := untouched(ctx, db, c.CardID)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if _, err := cards.Update(ctx, db, c.CardID, cards.Patch{Title: &c.Title}); err != nil {
			return fmt.Errorf("retitle card %s: %w", c.CardID, err)
		}
	}
	return nil
}

// plainSummaries gives each untouched extracted policy card the rule in plain
// words (PlainEn, or the Korean template sentence PlainKo) as its summary, the
// line the lists and the card head show before the code title. A reviewed
// card keeps its summary; a Korean card no template fits takes back only the
// English sentence an earlier run wrote.
func plainSummaries(ctx context.Context, db *sql.DB, list []*Candidate, consts map[string]string, l outlang.Lang) error {
	seen := map[string]bool{} // consts: every candidate's constants, a card's or not (oss.constant.ts)
	for _, c := range list {
		if c.CardID == "" || seen[c.CardID] {
			continue
		}
		seen[c.CardID] = true
		plain := PlainEnWith(c, consts)
		if l != outlang.EN { // 틀 문장(한국어); 틀이 안 맞으면 비워 두고 AI 제목(L2)이나 코드 제목을 쓴다
			plain = PlainKoWith(c, consts)
		}
		var summary, origin string
		err := db.QueryRowContext(ctx, `SELECT summary, origin FROM cards WHERE id = ?`, c.CardID).Scan(&summary, &origin)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("card %s summary: %w", c.CardID, err)
		}
		want := summary
		switch {
		case origin != "extracted":
			continue
		case l != outlang.EN:
			want = plain // 한국어: 틀 문장, 틀이 안 맞게 되면 비운다(앞서 쓴 영어·틀 문장은 이 함수만 쓴다)
		case plain != "":
			want = plain // the code changed: the sentence follows (a reviewed card keeps its own, below)
		}
		if want == summary {
			continue
		}
		ok, err := untouched(ctx, db, c.CardID)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := cards.SetSummary(ctx, db, c.CardID, want); err != nil {
			return err
		}
	}
	return nil
}

// linkRule saves the rule's document line and links it to the card, unless
// the same line already explains the card.
func (m *cardMaker) linkRule(ctx context.Context, cardID string, d DocHit) (bool, error) {
	ev, err := docEvidence(ctx, m.db, m.doc, m.ws, d.hit, d.hit.text)
	if err != nil {
		return false, err
	}
	var n int
	if err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM links l JOIN evidence e ON e.id = l.evidence_id
		WHERE l.workspace_id = ? AND l.to_kind = 'card' AND l.to_id = ? AND l.rel = 'explains' AND e.quote = ? AND e.locator_json = ?`,
		m.ws, cardID, ev.Quote, mustJSON(ev.Locator)).Scan(&n); err != nil {
		return false, fmt.Errorf("rule link: %w", err)
	}
	if n > 0 {
		return false, nil
	}
	if err := evidence.Save(ctx, m.db, &ev); err != nil {
		return false, err
	}
	_, err = cards.AddLink(ctx, m.db, cards.Link{WorkspaceID: m.ws, FromKind: "evidence", FromID: ev.ID, ToKind: "card", ToID: cardID,
		Rel: "explains", Method: "string_match", EvidenceID: ev.ID})
	return err == nil, err
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// addDocMatches adds the rule hits not there yet to the stored document
// check of a candidate (its card, if any, was made by an earlier run).
func addDocMatches(ctx context.Context, db *sql.DB, candID string, hits []DocHit) error {
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT docs_json FROM policy_candidates WHERE id = ?`, candID).Scan(&raw); err != nil {
		return fmt.Errorf("candidate docs: %w", err)
	}
	var d DocMatches
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return fmt.Errorf("candidate docs: %w", err)
	}
	d.Matches, d.Conflicts = nonNilHits(d.Matches), nonNilHits(d.Conflicts)
	n := len(d.Matches)
	for _, h := range hits {
		dup := false
		for _, o := range d.Matches {
			dup = dup || o.Kind == h.Kind && o.Where == h.Where && o.Line == h.Line
		}
		if !dup {
			d.Matches = append(d.Matches, h)
		}
	}
	if len(d.Matches) == n {
		return nil
	}
	out, err := json.Marshal(d)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `UPDATE policy_candidates SET docs_json = ? WHERE id = ?`, string(out), candID)
	return err
}

func nonNilHits(l []DocHit) []DocHit {
	if l == nil {
		return []DocHit{}
	}
	return l
}

// docRuleCard: a rule sentence the code does not state with its topic ("구현 확인 안 됨").
func (m *cardMaker) docRuleCard(ctx context.Context, c *Candidate, r docRule) (cards.Card, error) {
	claim := "문서에 " + quoted(r.phrase) + " 라고 적혀 있다"
	if m.lang != outlang.KO {
		claim = "The document says " + quoted(r.phrase)
	}
	var ids []string
	for _, h := range append([]hit{r.h}, r.also...) {
		ev, err := docEvidence(ctx, m.db, m.doc, m.ws, h, h.text)
		if err != nil {
			return cards.Card{}, err
		}
		if !evidence.Verify(claim, ev.Quote).OK {
			continue // a place where the sentence reads differently does not back the claim
		}
		if err := evidence.Save(ctx, m.db, &ev); err != nil {
			return cards.Card{}, err
		}
		ids = append(ids, ev.ID)
	}
	if len(ids) == 0 {
		return cards.Card{}, errNoClaim
	}
	question := m.lang.Pick("Not confirmed in code: is this document rule in the code? — ", "구현 확인 안 됨: 이 문서 규칙이 코드에 있나? — ")
	return m.question(ctx, c, question+clip(r.phrase, 60), ruleWhy(r, m.lang), claim, ids...)
}

// ruleWhy says how far the code match got (weak: value and topic in one file).
func ruleWhy(r docRule, l outlang.Lang) string {
	if l != outlang.KO {
		keys := "the topic words (" + strings.Join(r.keys[:min(len(r.keys), 4)], ", ") + ")"
		switch {
		case len(r.keys) == 0:
			return "no topic word found in the sentence, so it was not checked against the code"
		case r.match.grade == RuleWeak:
			return keys + " and the value (" + r.number + ") are in one code file but not together in one function"
		}
		return keys + " and the value (" + r.number + ") do not appear together in one code file"
	}
	keys := "주제어(" + strings.Join(r.keys[:min(len(r.keys), 4)], "·") + ")"
	switch {
	case len(r.keys) == 0:
		return "문장에서 주제어를 찾지 못해 코드와 대조하지 못함"
	case r.match.grade == RuleWeak:
		return keys + "와 값(" + r.number + ")이 같은 파일에는 있으나 같은 함수에서 함께 나오지 않음"
	}
	return keys + "와 값(" + r.number + ")이 코드의 같은 파일에서 함께 나오지 않음"
}

func (m *cardMaker) question(ctx context.Context, c *Candidate, question, why, claim string, evIDs ...string) (cards.Card, error) {
	body, err := json.Marshal(map[string]any{"question": question, "why": why, "suggestedPeople": []string{}, "blockedClaims": []string{}, "candidateId": c.ID})
	if err != nil {
		return cards.Card{}, err
	}
	created, err := cards.Create(ctx, m.db, cards.NewCard{WorkspaceID: m.ws, Kind: "question", Title: clip(question, 120), Origin: "extracted",
		CandidateID: c.ID, Body: body, Claims: []cards.NewClaim{{Text: claim, EvidenceIDs: evIDs}}})
	return created.Card, err
}

// cut keeps the first n runes (no ellipsis, so the text stays a substring).
func cut(t string, n int) string {
	if utf8.RuneCountInString(t) <= n {
		return t
	}
	return string([]rune(t)[:n])
}
