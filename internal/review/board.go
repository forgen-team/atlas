package review

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
)

// 맞는지 볼 것 (atlas.md §9): the review queue as sections of cards a person
// judges, in order — 근거 어긋남, 근거 바뀜, 새 규칙, 용어 짝. A card is in
// one section only (the first that applies). Sentences the machine checked
// (cards.AutoConfirmed: fact · quote · test) are out of the queue and only
// counted (Auto).
const (
	SecConflict = "conflict" // 근거 어긋남: a claim whose evidence disagrees
	SecChanged  = "changed"  // 근거 바뀜: a confirmed (or auto-confirmed) claim whose evidence changed
	SecRule     = "rule"     // 새 규칙: unreviewed claims of a non-term card
	SecTerm     = "term"     // 용어 짝: unreviewed claims of a term card
)

// Sections lists the sections in screen order.
var Sections = []string{SecConflict, SecChanged, SecRule, SecTerm}

// SectionTitle and SectionDesc are the section names and their one line
// (atlas.md §9-2) in Korean.
//
// Deprecated: they do not follow the server language; use SectionTitleOf and
// SectionDescOf.
var (
	SectionTitle = map[string]string{SecConflict: "근거 어긋남", SecChanged: "근거 바뀜", SecRule: "새 규칙", SecTerm: "용어 짝"}
	SectionDesc  = map[string]string{
		SecConflict: "같은 규칙인데 근거끼리 말이 달라요",
		SecChanged:  "사람이 확인한 규칙의 근거 코드·문서가 바뀌었어요",
		SecRule:     "코드에서 뽑았고 아직 아무도 안 봤어요",
		SecTerm:     "문서 말과 코드 이름이 같은 뜻인지",
	}
)

// SectionTitleOf is a section's name in the server language ("" for an unknown section).
func SectionTitleOf(sec string) string {
	if _, ok := SectionTitle[sec]; !ok {
		return ""
	}
	return i18n.T("review.sec." + sec)
}

// SectionDescOf is a section's one line in the server language ("" for an unknown section).
func SectionDescOf(sec string) string {
	if _, ok := SectionDesc[sec]; !ok {
		return ""
	}
	return i18n.T("review.sec." + sec + ".desc")
}

// Group keys of the rule section (GET …/review?group=).
const (
	GroupFile = "file"
	GroupArea = "area"
)

// AutoCounts counts the machine-checked sentences by form (자동으로 확인한 문장).
type AutoCounts struct {
	Fact  int `json:"fact"`
	Quote int `json:"quote"`
	Test  int `json:"test"`
	Total int `json:"total"`
}

// Counts is the one count every screen shows (오늘 · 지식 탭 · 섹션 배지 ·
// Witems 셸 카드, atlas.md §9-4): cards per section, each card once, and
// Total = 맞는지 볼 것. Unreviewed (= Rules + Terms) and Questions keep the
// old readers working.
type Counts struct {
	Conflicts  int        `json:"conflicts"`
	Recheck    int        `json:"recheck"`
	Rules      int        `json:"rules"`
	Terms      int        `json:"terms"`
	Unreviewed int        `json:"unreviewed"`
	Questions  int        `json:"questions"`
	Total      int        `json:"total"`
	Auto       AutoCounts `json:"auto"`
	// Unrelated (근거 정리): cards still to judge that carry a non-code
	// evidence sharing one plain word of the claim only (evidence.WordOnly).
	// Such a citation is not a conflict, so it is not in Conflicts; the rule
	// row offers to take it off.
	Unrelated int `json:"unrelated"`
}

// Badge is the 지식 section badge: 근거 어긋남 + 근거 바뀜 (atlas.md §9-4) —
// knowledge people already trust may be wrong.
func (c Counts) Badge() int { return c.Recheck + c.Conflicts }

// Of returns the count of one section.
func (c Counts) Of(section string) int {
	switch section {
	case SecConflict:
		return c.Conflicts
	case SecChanged:
		return c.Recheck
	case SecRule:
		return c.Rules
	case SecTerm:
		return c.Terms
	}
	return 0
}

// sorted is the queue's cards per section, in priority order, with the
// claims each card is in its section for.
type sorted struct {
	order  map[string][]string            // section → card ids
	claims map[string]map[string][]string // section → card id → claim ids
	events map[string]*Recheck            // needs_recheck claim id → its latest recheck event
}

func (s *sorted) add(section, cardID, claimID string) {
	if s.claims[section][cardID] == nil {
		s.order[section] = append(s.order[section], cardID)
	}
	s.claims[section][cardID] = append(s.claims[section][cardID], claimID)
}

// sortCards puts every card to judge into its section: a card with a
// conflict is 근거 어긋남 only, then 근거 바뀜, then 새 규칙 / 용어 짝.
func sortCards(ctx context.Context, db evidence.DB) (*sorted, []Item, error) {
	s := &sorted{order: map[string][]string{}, claims: map[string]map[string][]string{}, events: map[string]*Recheck{}}
	for _, sec := range Sections {
		s.claims[sec] = map[string][]string{}
	}
	taken := map[string]bool{}
	conflicts, err := conflictItems(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	for _, it := range conflicts {
		s.add(SecConflict, it.Card.ID, it.Claim.ID)
		taken[it.Card.ID] = true
	}
	rechecks, err := recheckItems(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	for _, it := range rechecks {
		s.events[it.Claim.ID] = it.Recheck
		if !taken[it.Card.ID] {
			s.add(SecChanged, it.Card.ID, it.Claim.ID)
		}
	}
	for id := range s.claims[SecChanged] {
		taken[id] = true
	}
	unreviewed, _, err := unreviewedItems(ctx, db, 1<<30)
	if err != nil {
		return nil, nil, err
	}
	for _, it := range unreviewed {
		if taken[it.Card.ID] {
			continue
		}
		sec := SecRule
		if it.Card.Kind == "term" {
			sec = SecTerm
		}
		s.add(sec, it.Card.ID, it.Claim.ID)
	}
	return s, conflicts, nil
}

// CountAll counts the queue (one function for every screen) and the
// machine-checked sentences, with the 근거 정리 count (Unrelated).
func CountAll(ctx context.Context, db evidence.DB) (Counts, error) {
	c, err := Count(ctx, db)
	if err != nil {
		return Counts{}, err
	}
	if c.Unrelated, err = unrelatedCards(ctx, db); err != nil {
		return Counts{}, err
	}
	return c, nil
}

// Count is CountAll without Unrelated (left 0), which reads every
// verification of the cards still to judge. The Witems home calls today-cards
// on each visit, for every workspace, and shows no 근거 정리 count.
func Count(ctx context.Context, db evidence.DB) (Counts, error) {
	s, _, err := sortCards(ctx, db)
	if err != nil {
		return Counts{}, err
	}
	c := Counts{Conflicts: len(s.order[SecConflict]), Recheck: len(s.order[SecChanged]),
		Rules: len(s.order[SecRule]), Terms: len(s.order[SecTerm])}
	c.Unreviewed = c.Rules + c.Terms
	c.Total = c.Conflicts + c.Recheck + c.Rules + c.Terms
	questions, err := questionItems(ctx, db)
	if err != nil {
		return Counts{}, err
	}
	c.Questions = len(questions)
	if c.Auto, err = autoCounts(ctx, db); err != nil {
		return Counts{}, err
	}
	return c, nil
}

// unrelatedCards counts the non-archived cards with a claim still to judge
// (unreviewed or needs_recheck) whose non-code evidence shares one plain word
// only — the 근거 정리 count. It runs on every today-cards call, so it reads
// the verifications first and an evidence row (kind and quote, the large
// table) only where the verification can still be word-only, once per card.
func unrelatedCards(ctx context.Context, db evidence.DB) (int, error) {
	rows, err := db.QueryContext(ctx, `SELECT cl.card_id, ce.evidence_id, ce.verify_json FROM claims cl
		JOIN cards c ON c.id = cl.card_id
		JOIN claim_evidence ce ON ce.claim_id = cl.id
		WHERE c.archived_at IS NULL AND cl.status IN (?, ?)`, cards.Unreviewed, cards.NeedsRecheck)
	if err != nil {
		return 0, fmt.Errorf("unrelated evidence: %w", err)
	}
	type candidate struct{ card, evidence, word string }
	var cands []candidate
	for rows.Next() {
		var card, evID, raw string
		if err := rows.Scan(&card, &evID, &raw); err != nil {
			_ = rows.Close()
			return 0, err
		}
		var v evidence.Verification
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("card %s verify: %w", card, err)
		}
		if word, ok := evidence.SharedWord(v); ok {
			cands = append(cands, candidate{card, evID, word})
		}
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	seen := map[string]bool{}
	for _, c := range cands {
		if seen[c.card] {
			continue
		}
		var kind, quote string
		if err := db.QueryRowContext(ctx, `SELECT kind, quote FROM evidence WHERE id = ?`, c.evidence).Scan(&kind, &quote); err != nil {
			return 0, fmt.Errorf("unrelated evidence %s: %w", c.evidence, err)
		}
		if kind != evidence.KindCodeSpan && !evidence.StatesValue(quote, c.word) {
			seen[c.card] = true
		}
	}
	return len(seen), nil
}

func autoCounts(ctx context.Context, db evidence.DB) (AutoCounts, error) {
	rows, err := db.QueryContext(ctx, `SELECT cl.form, COUNT(*) FROM claims cl JOIN cards c ON c.id = cl.card_id
		WHERE cl.status = ? AND c.archived_at IS NULL GROUP BY cl.form`, cards.AutoConfirmed)
	if err != nil {
		return AutoCounts{}, fmt.Errorf("count auto-confirmed: %w", err)
	}
	defer rows.Close()
	var a AutoCounts
	for rows.Next() {
		var form string
		var n int
		if err := rows.Scan(&form, &n); err != nil {
			return AutoCounts{}, err
		}
		switch form {
		case cards.FormFact:
			a.Fact += n
		case cards.FormQuote:
			a.Quote += n
		case cards.FormTest:
			a.Test += n
		}
		a.Total += n
	}
	return a, rows.Err()
}

// Board is GET …/review: the sections with their groups of judge items.
type Board struct {
	Counts   Counts    `json:"counts"`
	Sections []Section `json:"sections"`
	Auto     []AutoRow `json:"auto"`
}

// Section is one kind of queue item; the rule section is grouped by file or
// business area, the others are one group.
type Section struct {
	Kind   string  `json:"kind"`
	Title  string  `json:"title"`
	Desc   string  `json:"desc"`
	Count  int     `json:"count"`
	Groups []Group `json:"groups"`
}

// Group is a file (repo · path) or a business area of the rule section.
type Group struct {
	Key   string      `json:"key"`
	Label string      `json:"label"`
	Area  string      `json:"area,omitempty"`
	Count int         `json:"count"`
	Items []JudgeItem `json:"items"`
}

// AutoRow is one row of the "무엇을 뺐나" table: kind, an example, how many.
type AutoRow struct {
	Form    string `json:"form"`
	Label   string `json:"label"`
	Example string `json:"example"`
	Count   int    `json:"count"`
}

// autoTable is the table under 맞는지 볼 것 (atlas.md §9-4).
func autoTable(a AutoCounts) []AutoRow {
	return []AutoRow{
		{Form: cards.FormFact, Label: i18n.T("review.auto.fact"), Example: i18n.T("review.auto.fact.example"), Count: a.Fact},
		{Form: cards.FormQuote, Label: i18n.T("review.auto.quote"), Example: i18n.T("review.auto.quote.example"), Count: a.Quote},
		{Form: cards.FormTest, Label: i18n.T("review.auto.test"), Example: i18n.T("review.auto.test.example"), Count: a.Test},
	}
}

// BuildBoard builds 맞는지 볼 것. group is GroupFile (default) or GroupArea;
// readOnly leaves the actions out (판정은 맥 단독판에서).
func BuildBoard(ctx context.Context, db evidence.DB, group string, readOnly bool) (Board, error) {
	if group == "" {
		group = GroupFile
	}
	if group != GroupFile && group != GroupArea {
		return Board{}, fmt.Errorf("%w: unknown group %q", cards.ErrInvalid, group)
	}
	counts, err := CountAll(ctx, db)
	if err != nil {
		return Board{}, err
	}
	s, _, err := sortCards(ctx, db)
	if err != nil {
		return Board{}, err
	}
	j := newJudger(db, readOnly)
	j.events = s.events
	b := Board{Counts: counts, Auto: autoTable(counts.Auto)}
	for _, sec := range Sections {
		items, err := j.items(ctx, sec, s)
		if err != nil {
			return Board{}, err
		}
		out := Section{Kind: sec, Title: SectionTitleOf(sec), Desc: SectionDescOf(sec), Count: len(items)}
		if sec == SecRule {
			out.Groups = groupRules(items, group)
		} else if len(items) > 0 {
			out.Groups = []Group{{Key: sec, Label: SectionTitleOf(sec), Count: len(items), Items: items}}
		} else {
			out.Groups = []Group{}
		}
		b.Sections = append(b.Sections, out)
	}
	return b, nil
}

// Today is what 오늘 shows of 맞는지 볼 것 (결정 15): at most MaxTodayJudges
// judge rows — 근거 어긋남 up to 2, 근거 바뀜 1, 새 규칙 1, the most urgent
// first — how many more rules the shown rule's file has, and the first term pair.
type Today struct {
	Counts    Counts
	Judges    map[string][]JudgeItem // section → rows
	RuleFile  string                 // the shown rule's file ("repo · path")
	RuleMore  int                    // more rules in that file
	FirstTerm string                 // the first term pair's title
}

// MaxTodayJudges is the most judge rows 오늘 shows (결정 15).
const MaxTodayJudges = 3

// TodayJudges builds Today.
func TodayJudges(ctx context.Context, db evidence.DB, readOnly bool) (Today, error) {
	counts, err := CountAll(ctx, db)
	if err != nil {
		return Today{}, err
	}
	s, _, err := sortCards(ctx, db)
	if err != nil {
		return Today{}, err
	}
	j := newJudger(db, readOnly)
	j.events = s.events
	out := Today{Counts: counts, Judges: map[string][]JudgeItem{}}
	quota := map[string]int{SecConflict: 2, SecChanged: 1, SecRule: 1}
	n := 0
	for _, sec := range []string{SecConflict, SecChanged, SecRule} {
		ids := s.order[sec]
		if sec == SecRule {
			ids = firstFileOrder(ctx, j, s)
		}
		for _, cardID := range ids[:min(len(ids), quota[sec])] {
			if n == MaxTodayJudges {
				break
			}
			it, err := j.item(ctx, sec, cardID, s.claims[sec][cardID])
			if err != nil {
				return Today{}, err
			}
			out.Judges[sec] = append(out.Judges[sec], it)
			n++
			if sec == SecRule {
				out.RuleFile, out.RuleMore = it.File, j.fileCount[it.fileKey]-1
			}
		}
	}
	if ids := s.order[SecTerm]; len(ids) > 0 {
		it, err := j.item(ctx, SecTerm, ids[0], s.claims[SecTerm][ids[0]])
		if err != nil {
			return Today{}, err
		}
		out.FirstTerm = it.Title
	}
	return out, nil
}

// firstFileOrder: the rule cards of the biggest file first (the same order as the board's first group).
func firstFileOrder(ctx context.Context, j *judger, s *sorted) []string {
	items, err := j.items(ctx, SecRule, s)
	if err != nil || len(items) == 0 {
		return s.order[SecRule]
	}
	groups := groupRules(items, GroupFile)
	var out []string
	for _, g := range groups {
		for _, it := range g.Items {
			out = append(out, it.Card.ID)
		}
	}
	return out
}

// groupRules groups rule items by file (the first code evidence) or area,
// in the order of their strongest rule (items come strongest first:
// unreviewedItems). Bigger groups first put a file of 8 DTO length checks
// above the rules (B4 2차 판정), so size no longer leads.
func groupRules(items []JudgeItem, by string) []Group {
	idx := map[string]int{}
	groups := []Group{}
	for _, it := range items {
		key := it.groupKey(by)
		i, ok := idx[key]
		if !ok {
			i = len(groups)
			idx[key] = i
			g := Group{Key: key, Label: it.File, Area: it.Area}
			if by == GroupArea {
				g.Label = or(it.Area, i18n.T("review.group.no_area"))
				g.Area = ""
			} else if g.Label == "" {
				g.Label = i18n.T("review.group.no_code")
			}
			groups = append(groups, g)
		}
		groups[i].Items = append(groups[i].Items, it)
		groups[i].Count++
	}
	return groups
}

// cardBody is what the judge rows read from a card's body_json.
type cardBody struct {
	Component struct {
		ID string `json:"id"`
	} `json:"component"`
	Cooccurrence int `json:"cooccurrence"`
	Term         struct {
		Label string   `json:"label"`
		Code  []string `json:"codeIdentifiers"`
	} `json:"term"`
	Narrated struct {
		Title string `json:"title"`
	} `json:"narrated"`
}

func bodyOf(c cards.Card) cardBody {
	var b cardBody
	_ = json.Unmarshal(c.Body, &b) // a body without these fields reads as empty
	return b
}
