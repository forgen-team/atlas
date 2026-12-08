package review

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
)

// JudgeItem is one 판단 행 (atlas.md §9-3): a head (tag · business-word
// title · area · repo), up to two evidence quotes, one why line and the
// actions — so the judgement ends in the row. Its verdicts apply to every
// claim of ClaimIDs (the card's claims in this section).
type JudgeItem struct {
	Section  string   `json:"section"`
	Card     CardRef  `json:"card"`
	ClaimIDs []string `json:"claimIds"`
	// Tag: 근거 어긋남 · 근거 바뀜 (a new rule and a term pair have none).
	Tag string `json:"tag,omitempty"`
	// Title in business words (Headline); TitleFrom: summary | message | title.
	Title     string `json:"title"`
	TitleFrom string `json:"titleFrom"`
	Area      string `json:"area,omitempty"`
	Repo      string `json:"repo,omitempty"`
	// File: "repo · path" of the first code evidence (the rule section's file group).
	File string `json:"file,omitempty"`
	// Kind of a conflict: word_only | value_missing | value_differs | stale_doc.
	Kind     string          `json:"kind,omitempty"`
	Evidence []JudgeEvidence `json:"evidence"`
	WhyLabel string          `json:"whyLabel,omitempty"` // 왜 봐야 하나 · 사용자에게는 · 무엇이 바뀌었나
	Why      string          `json:"why"`
	// Rules: how many claims of the card the verdict covers (shown when > 1).
	Rules   int           `json:"rules"`
	Actions []JudgeAction `json:"actions,omitempty"`
	// Href opens the card (app path).
	Href string `json:"href"`

	fileKey, areaKey string
}

func (it JudgeItem) groupKey(by string) string {
	if by == GroupArea {
		return it.areaKey
	}
	return it.fileKey
}

// JudgeEvidence is one quote of a judge row: its kind word, the original
// line, what it lacks (a conflict's other side, "‘8’ 없음") and where it is.
type JudgeEvidence struct {
	EvidenceID string `json:"evidenceId,omitempty"`
	Label      string `json:"label"` // 코드 · 문서 · PR · 티켓 · 커밋 · 대화 · 이전 · 지금
	Quote      string `json:"quote"`
	Code       bool   `json:"code"`
	Missing    string `json:"missing,omitempty"`
	Where      string `json:"where"`
	URL        string `json:"url,omitempty"`
}

// JudgeAction is one button (Primary: the recommended one, Menu: in ⋯).
// Verdict is sent for every claim of the row (POST …/claims/{id}/review),
// Detach takes the evidence off (POST …/claims/{id}/evidence/{evId}/detach),
// Href opens the card, none of them = collapse the row here (나중에). Done
// is the collapsed line ("문서 근거를 뗐어요").
type JudgeAction struct {
	ID      string         `json:"id"`
	Label   string         `json:"label"`
	Primary bool           `json:"primary,omitempty"`
	Menu    bool           `json:"menu,omitempty"`
	Verdict string         `json:"verdict,omitempty"`
	Note    string         `json:"note,omitempty"`
	Detach  []DetachTarget `json:"detach,omitempty"`
	Href    string         `json:"href,omitempty"`
	Done    string         `json:"done,omitempty"`
}

// DetachTarget is one claim's evidence to take off.
type DetachTarget struct {
	ClaimID    string `json:"claimId"`
	EvidenceID string `json:"evidenceId"`
}

// Conflict kinds (conflict.kind, atlas.md §9-5): the server decides the
// recommended action and the why line from them.
const (
	ConflictWordOnly     = "word_only"     // the other side matches one word only
	ConflictValueMissing = "value_missing" // the other side lacks the number / expression
	ConflictValueDiffers = "value_differs" // the other side states another value
	ConflictStaleDoc     = "stale_doc"     // the other side is in a deprecated folder
)

// judger builds judge items, loading each card once.
type judger struct {
	db        evidence.DB
	readOnly  bool
	cards     map[string]cards.Card
	areas     map[string]string // area id → name
	compArea  map[string]string // component id → area id
	loaded    bool
	cache     map[string][]JudgeItem
	fileCount map[string]int
	events    map[string]*Recheck // claim id → latest recheck event
}

func newJudger(db evidence.DB, readOnly bool) *judger {
	return &judger{db: db, readOnly: readOnly, cards: map[string]cards.Card{}, cache: map[string][]JudgeItem{}, fileCount: map[string]int{}}
}

func (j *judger) card(ctx context.Context, id string) (cards.Card, error) {
	if c, ok := j.cards[id]; ok {
		return c, nil
	}
	c, err := cards.Get(ctx, j.db, id)
	if err == nil {
		j.cards[id] = c
	}
	return c, err
}

func (j *judger) loadAreas(ctx context.Context) error {
	if j.loaded {
		return nil
	}
	j.loaded = true
	j.areas, j.compArea = map[string]string{}, map[string]string{}
	rows, err := j.db.QueryContext(ctx, `SELECT id, name FROM areas`)
	if err != nil {
		return fmt.Errorf("areas: %w", err)
	}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return err
		}
		j.areas[id] = name
	}
	rows.Close()
	rows, err = j.db.QueryContext(ctx, `SELECT id, COALESCE(area_id,'') FROM components WHERE area_id IS NOT NULL`)
	if err != nil {
		return fmt.Errorf("component areas: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, area string
		if err := rows.Scan(&id, &area); err != nil {
			return err
		}
		j.compArea[id] = area
	}
	return rows.Err()
}

// areaOf: the card's own area, else its component's.
func (j *judger) areaOf(c cards.Card) (id, name string) {
	id = c.AreaID
	if id == "" {
		id = j.compArea[bodyOf(c).Component.ID]
	}
	return id, j.areas[id]
}

func (j *judger) items(ctx context.Context, sec string, s *sorted) ([]JudgeItem, error) {
	if items, ok := j.cache[sec]; ok {
		return items, nil
	}
	items := []JudgeItem{}
	for _, cardID := range s.order[sec] {
		it, err := j.item(ctx, sec, cardID, s.claims[sec][cardID])
		if err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if sec == SecRule {
		j.fileCount = map[string]int{}
		for _, it := range items {
			j.fileCount[it.fileKey]++
		}
	}
	j.cache[sec] = items
	return items, nil
}

func (j *judger) item(ctx context.Context, sec, cardID string, claimIDs []string) (JudgeItem, error) {
	if err := j.loadAreas(ctx); err != nil {
		return JudgeItem{}, err
	}
	card, err := j.card(ctx, cardID)
	if err != nil {
		return JudgeItem{}, err
	}
	want := map[string]bool{}
	for _, id := range claimIDs {
		want[id] = true
	}
	var claims []cards.Claim
	for _, cl := range card.Claims {
		if want[cl.ID] {
			claims = append(claims, cl)
		}
	}
	sort.SliceStable(claims, func(a, b int) bool { return claims[a].Ord < claims[b].Ord })
	it := JudgeItem{Section: sec, Card: refOf(card), Rules: len(claims), Evidence: []JudgeEvidence{},
		Href: "/knowledge?tab=review&card=" + url.QueryEscape(card.ID)}
	for _, cl := range claims {
		it.ClaimIDs = append(it.ClaimIDs, cl.ID)
	}
	it.Title, it.TitleFrom = Headline(card)
	it.areaKey, it.Area = j.areaOf(card)
	switch sec {
	case SecConflict:
		j.conflictRow(&it, claims)
	case SecChanged:
		j.changedRow(&it, claims)
	case SecTerm:
		termRow(&it, card)
	default:
		ruleRow(&it, card, claims)
	}
	if j.readOnly {
		it.Actions = nil
	}
	return it, nil
}

// conflictRow: the code side and the side that disagrees, what it lacks,
// why (by kind) and [<side> 근거 떼기] [둘 다 맞아요] ⋯.
func (j *judger) conflictRow(it *JudgeItem, claims []cards.Claim) {
	it.Tag, it.WhyLabel = SectionTitleOf(SecConflict), i18n.T("review.why.look")
	if len(claims) == 0 {
		return
	}
	a, b := judgePair(claims[0].Evidence)
	if a != nil {
		it.Evidence = append(it.Evidence, evidenceLine(*a, ""))
		it.Repo = a.Evidence.Locator.Repo
		if a.Evidence.Kind == evidence.KindCodeSpan {
			it.fileKey, it.File = fileOf(a.Evidence)
		}
	}
	if b == nil {
		it.Why = i18n.T("review.conflict.why")
		it.Actions = verdictActions(claims, actBoth(), actCodeWrong(), actAsk(), actOpen(it.Href))
		return
	}
	miss := plainLiterals(b.Verify.Missing, 1)
	missing := ""
	if len(miss) > 0 {
		missing = i18n.T("review.missing", miss[0])
	}
	it.Evidence = append(it.Evidence, evidenceLine(*b, missing))
	it.Kind = conflictKind(*b)
	it.Why = conflictWhyText(it.Kind, *b)
	word := sideWord(b.Evidence)
	detach := JudgeAction{ID: "detach", Label: i18n.T("review.act.detach", word), Done: i18n.T("review.act.detach.done", word)}
	for _, cl := range claims {
		for _, ce := range cl.Evidence {
			if ce.Evidence.ID == b.Evidence.ID {
				detach.Detach = append(detach.Detach, DetachTarget{ClaimID: cl.ID, EvidenceID: ce.Evidence.ID})
			}
		}
	}
	if it.Kind == ConflictValueDiffers {
		ask := actAsk()
		ask.Menu = false
		it.Actions = verdictActions(claims, primary(ask), detach, menu(actBoth()), actCodeWrong(), actOpen(it.Href))
		return
	}
	it.Actions = verdictActions(claims, primary(detach), actBoth(), actCodeWrong(), actAsk(), actOpen(it.Href))
}

// changedRow: before → now of the latest change, why it came back, and [맞아요] [틀려요] ⋯ — 카드 상세·안내와 같은 낱말(G8).
func (j *judger) changedRow(it *JudgeItem, claims []cards.Claim) {
	it.Tag, it.WhyLabel = SectionTitleOf(SecChanged), i18n.T("review.why.look")
	if len(claims) == 0 {
		return
	}
	cl := claims[0]
	var ev *Recheck
	if j.events != nil {
		ev = j.events[cl.ID]
	}
	where, code, url := "", false, ""
	if len(cl.Evidence) > 0 {
		e := cl.Evidence[0].Evidence
		where, code, url = whereOf(e, 0), e.Kind == evidence.KindCodeSpan, e.Locator.URL
		it.Repo = e.Locator.Repo
		if code {
			it.fileKey, it.File = fileOf(e)
		}
	}
	before, after := diffLines(ev)
	if before != "" {
		it.Evidence = append(it.Evidence, JudgeEvidence{Label: i18n.T("review.ev.before"), Quote: clipText(before, 160), Code: code, Where: where, URL: url})
	}
	if after == "" && len(cl.Evidence) > 0 {
		after, _ = pickLine(sideOf(cl.Evidence[0]))
	}
	if after != "" {
		it.Evidence = append(it.Evidence, JudgeEvidence{Label: i18n.T("review.ev.now"), Quote: clipText(after, 160), Code: code, Where: where, URL: url})
	}
	it.Why = i18n.T("review.recheck.ask", recheckWhy(ev))
	confirm := JudgeAction{ID: "confirm", Label: i18n.T("review.act.right"), Verdict: cards.VerdictConfirmed, Done: i18n.T("review.act.still.done")}
	it.Actions = verdictActions(claims, primary(confirm), actReject(), actFix(it.Href), actOpen(it.Href))
}

// ruleRow: the code line of the first rule, how the user sees it, and [맞아요] [틀려요] ⋯.
func ruleRow(it *JudgeItem, card cards.Card, claims []cards.Claim) {
	it.WhyLabel = i18n.T("review.why.user")
	for _, cl := range claims {
		ce := firstCode(cl.Evidence)
		if ce == nil && len(cl.Evidence) > 0 {
			ce = &cl.Evidence[0]
		}
		if ce == nil {
			continue
		}
		it.Evidence = append(it.Evidence, evidenceLine(*ce, ""))
		it.Repo = ce.Evidence.Locator.Repo
		if ce.Evidence.Kind == evidence.KindCodeSpan {
			it.fileKey, it.File = fileOf(ce.Evidence)
		}
		break
	}
	it.Why = userLine(card, it.TitleFrom == titleFromMessage)
	confirm := JudgeAction{ID: "confirm", Label: i18n.T("review.act.right"), Verdict: cards.VerdictConfirmed, Done: i18n.T("review.act.right.done")}
	later := JudgeAction{ID: "later", Label: i18n.T("review.act.later"), Menu: true, Done: i18n.T("review.act.later.done")}
	list := []JudgeAction{confirm, actReject(), actFix(it.Href), actAsk()}
	if d, ok := unrelatedDetach(claims); ok {
		list = append(list, d)
	}
	it.Actions = verdictActions(claims, append(list, later)...)
}

// unrelatedDetach: [문서 근거 떼기] for the non-code evidence that shares one
// plain word of a claim only (evidence.WordOnly — 근거 정리, not a conflict).
func unrelatedDetach(claims []cards.Claim) (JudgeAction, bool) {
	var a JudgeAction
	for _, cl := range claims {
		for _, ce := range cl.Evidence {
			if ce.Evidence.Kind == evidence.KindCodeSpan || !evidence.WordOnly(ce.Verify, ce.Evidence.Quote) {
				continue
			}
			if a.ID == "" {
				w := sideWord(ce.Evidence)
				a = JudgeAction{ID: "detach_unrelated", Label: i18n.T("review.act.unrelated", w), Menu: true, Done: i18n.T("review.act.detach.done", w)}
			}
			a.Detach = append(a.Detach, DetachTarget{ClaimID: cl.ID, EvidenceID: ce.Evidence.ID})
		}
	}
	return a, a.ID != ""
}

// termRow: "캔버스 ↔ UpCanvasPaper", how often they come together, [같은 말이에요] [아니에요].
func termRow(it *JudgeItem, card cards.Card) {
	b := bodyOf(card)
	if b.Term.Label != "" && len(b.Term.Code) > 0 {
		it.Title, it.TitleFrom = b.Term.Label+" ↔ "+b.Term.Code[0], titleFromTitle
	}
	if b.Cooccurrence > 0 {
		it.Why = i18n.T("review.term.cooccur", b.Cooccurrence)
	}
	same := JudgeAction{ID: "confirm", Label: i18n.T("review.act.same"), Verdict: cards.VerdictConfirmed, Done: i18n.T("review.act.same.done")}
	not := JudgeAction{ID: "reject", Label: i18n.T("review.act.notsame"), Verdict: cards.VerdictRejected, Done: i18n.T("review.act.notsame.done")}
	it.Actions = []JudgeAction{same, not}
}

func actBoth() JudgeAction {
	return JudgeAction{ID: "both", Label: i18n.T("review.act.both"), Verdict: cards.VerdictConfirmed, Done: i18n.T("review.act.both.done")}
}
func actReject() JudgeAction {
	return JudgeAction{ID: "reject", Label: i18n.T("review.act.wrong"), Verdict: cards.VerdictRejected, Done: i18n.T("review.act.wrong.done")}
}
func actCodeWrong() JudgeAction {
	return JudgeAction{ID: "code_wrong", Label: i18n.T("review.act.codewrong"), Menu: true, Verdict: cards.VerdictRejected, Note: i18n.T("review.act.codewrong"), Done: i18n.T("review.act.codewrong.done")}
}
func actAsk() JudgeAction {
	return JudgeAction{ID: "ask", Label: i18n.T("review.act.ask"), Menu: true, Verdict: cards.VerdictAsked, Done: i18n.T("review.act.ask.done")}
}
func actFix(href string) JudgeAction {
	return JudgeAction{ID: "fix", Label: i18n.T("review.act.fix"), Menu: true, Href: href}
}
func actOpen(href string) JudgeAction {
	return JudgeAction{ID: "open", Label: i18n.T("review.act.open"), Menu: true, Href: href}
}
func primary(a JudgeAction) JudgeAction { a.Primary, a.Menu = true, false; return a }
func menu(a JudgeAction) JudgeAction    { a.Menu = true; return a }

// verdictActions drops the verdicts some claim cannot take (asked from needs_recheck).
func verdictActions(claims []cards.Claim, list ...JudgeAction) []JudgeAction {
	out := make([]JudgeAction, 0, len(list))
	for _, a := range list {
		ok := true
		if a.Verdict == cards.VerdictAsked {
			for _, cl := range claims {
				if cards.Transition(cl.Status, cards.Asked) != nil {
					ok = false
				}
			}
		}
		if ok {
			out = append(out, a)
		}
	}
	return out
}

// judgePair: the side that holds the claim (code first) and the side that
// disagrees (non-code with something missing first).
func judgePair(list []cards.ClaimEvidence) (*cards.ClaimEvidence, *cards.ClaimEvidence) {
	var a, b *cards.ClaimEvidence
	for i := range list {
		ce := &list[i]
		switch {
		case ce.Evidence.Kind == evidence.KindCodeSpan && ce.Verify.OK && a == nil:
			a = ce
		case !ce.Verify.OK && b == nil:
			b = ce
		}
	}
	if a == nil {
		for i := range list {
			if &list[i] != b {
				a = &list[i]
				break
			}
		}
	}
	return a, b
}

var reStale = regexp.MustCompile(`(?i)(^|[/_.\-])(deprecated?|obsolete|archived?)([/_.\-]|$)|폐기`)

// conflictKind: stale folder first, then one matched word, another value, a missing value.
func conflictKind(b cards.ClaimEvidence) string {
	if isStale(b.Evidence) {
		return ConflictStaleDoc
	}
	if evidence.WordOnly(b.Verify, b.Evidence.Quote) && len(plainLiterals(b.Verify.Matched, 0)) == 1 {
		return ConflictWordOnly
	}
	if len(b.Verify.OtherNumbers) > 0 && numeric(b.Verify.Missing) {
		return ConflictValueDiffers
	}
	return ConflictValueMissing
}

func isStale(e evidence.Evidence) bool {
	return reStale.MatchString(e.Locator.Path) || reStale.MatchString(e.Locator.DocID)
}

var reNumberLit = regexp.MustCompile(`^-?[0-9][0-9_,.]*\D{0,3}$`)

func numeric(list []string) bool {
	for _, l := range bare(list, 0) {
		if reNumberLit.MatchString(l) {
			return true
		}
	}
	return false
}

// conflictWhyText: why it differs and what happens if it stays (atlas.md §9-3).
func conflictWhyText(kind string, b cards.ClaimEvidence) string {
	w := sideWord(b.Evidence)
	switch kind {
	case ConflictStaleDoc:
		return i18n.T("review.why.stale", w)
	case ConflictWordOnly:
		word := ""
		if m := bare(b.Verify.Matched, 1); len(m) > 0 {
			word = "‘" + m[0] + "’ "
		}
		if korean() {
			return i18n.T("review.why.word_only", withTopic(w), word, withSubject(w))
		}
		return i18n.T("review.why.word_only", w, word, w)
	case ConflictValueDiffers:
		return i18n.T("review.why.value_differs", w, strings.Join(quoted(plainLiterals(b.Verify.Missing, 2)), "·"), objectList(plainLiterals(b.Verify.OtherNumbers, 3)))
	}
	return i18n.T("review.why.value_missing", w, objectList(quoted(plainLiterals(b.Verify.Missing, 2))))
}

func quoted(list []string) []string {
	out := make([]string, len(list))
	for i, l := range list {
		out[i] = "‘" + l + "’"
	}
	return out
}

// sideWord names an evidence's source (코드 · 문서 · PR · 티켓 · 커밋 · 대화 · 사람 기록).
func sideWord(e evidence.Evidence) string {
	return sideKindWord(ConflictSide{Location: Location{Kind: e.Kind}})
}

func withTopic(w string) string {
	if w == "PR" {
		return "PR은"
	}
	return topic(w)
}

func withSubject(w string) string {
	if w == "PR" {
		return "PR이"
	}
	return subject(w)
}

func sideOf(ce cards.ClaimEvidence) ConflictSide {
	return ConflictSide{Location: LocationOf(ce.Evidence), Quote: ce.Evidence.Quote, Matched: ce.Verify.Matched, Missing: ce.Verify.Missing}
}

// evidenceLine: the quote line that holds the claim's literal and where it is.
func evidenceLine(ce cards.ClaimEvidence, missing string) JudgeEvidence {
	line, idx := pickLine(sideOf(ce))
	if line == "" {
		line = oneLine(ce.Evidence.Quote)
	}
	return JudgeEvidence{EvidenceID: ce.Evidence.ID, Label: sideWord(ce.Evidence), Quote: clipText(line, 160),
		Code: ce.Evidence.Kind == evidence.KindCodeSpan, Missing: missing, Where: whereOf(ce.Evidence, idx), URL: ce.Evidence.Locator.URL}
}

var rePRDoc = regexp.MustCompile(`^(.+)#(\d+)$`)

// whereOf: "repo · path:line" for code and documents (a deprecated folder
// named "폐기된 문서 › "), "repo PR #n" for a PR, the key for a ticket.
func whereOf(e evidence.Evidence, offset int) string {
	l := e.Locator
	switch {
	case l.Path != "":
		path := l.Path
		if isStale(e) {
			path = i18n.T("review.where.stale") + path
		}
		where := path
		if l.StartLine > 0 {
			where = fmt.Sprintf("%s:%d", path, l.StartLine+offset)
		}
		if l.Repo != "" {
			where = l.Repo + " · " + where
		}
		return where
	case e.Kind == evidence.KindPR || e.Kind == evidence.KindPRComment:
		if m := rePRDoc.FindStringSubmatch(l.DocID); m != nil {
			return m[1] + " PR #" + m[2]
		}
		if l.PRNumber > 0 {
			return fmt.Sprintf("%s PR #%d", l.Repo, l.PRNumber)
		}
	}
	return LocationOf(e).Label
}

func fileOf(e evidence.Evidence) (key, label string) {
	l := e.Locator
	return l.Repo + ":" + l.Path, strings.TrimPrefix(l.Repo+" · "+l.Path, " · ")
}

func firstCode(list []cards.ClaimEvidence) *cards.ClaimEvidence {
	for i := range list {
		if list[i].Evidence.Kind == evidence.KindCodeSpan {
			return &list[i]
		}
	}
	return nil
}

// diffLines: the first removed and added line of a recheck diff.
func diffLines(ev *Recheck) (before, after string) {
	if ev == nil {
		return "", ""
	}
	for _, line := range strings.Split(ev.Diff, "\n") {
		text := strings.TrimSpace(line[min(2, len(line)):])
		if text == "" {
			continue
		}
		switch {
		case before == "" && strings.HasPrefix(line, "- "):
			before = text
		case after == "" && strings.HasPrefix(line, "+ "):
			after = text
		}
	}
	return before, after
}

// Title sources of Headline.
const (
	titleFromSummary = "summary"
	titleFromMessage = "message"
	titleFromTitle   = "title"
)

// Headline is the card's one sentence in business words (atlas.md §9-5):
// cards.summary (a reviewer's line or the rule kind's template sentence),
// else the AI title (L2) when no template fit, else the card's first error /
// notice message (a quote claim), else the title put into words
// (PlainTitle). from tells which.
func Headline(c cards.Card) (title, from string) {
	if s := oneLine(c.Summary); s != "" {
		return s, titleFromSummary
	}
	b := bodyOf(c)
	if c.Kind == "term" && b.Term.Label != "" && len(b.Term.Code) > 0 {
		return b.Term.Label + " ↔ " + b.Term.Code[0], titleFromTitle
	}
	if t := oneLine(b.Narrated.Title); t != "" && t == oneLine(c.Title) {
		return t, titleFromTitle
	}
	if msg, _ := cardMessage(c); msg != "" && !LooksLikeCode(msg) {
		return clipText(msg, plainTitleMax), titleFromMessage
	}
	return PlainTitle(c.Kind, c.Title), titleFromTitle
}

// Sentence is the card as a sentence a person reads and whether it is one:
// the model's sentence (narrated title) when it has no code word, else
// Headline — false when only the code title was left, or its words still
// name code. The title put into words (PlainTitle) is a sentence once no
// code is left in it: Korean rules lack a template sentence more often than
// English ones, and were all folded as code (oss-r7 N13).
func Sentence(c cards.Card) (string, bool) {
	b := bodyOf(c)
	if n := oneLine(b.Narrated.Title); n != "" && !HasCodeWord(n) {
		return n, true
	}
	t, from := Headline(c)
	if from != titleFromTitle {
		return t, true
	}
	if n := oneLine(b.Narrated.Title); n != "" && t == n {
		return t, true
	}
	return t, c.Kind == "policy" && t != oneLine(c.Title) && !LooksLikeCode(t) && !HasCodeWord(t)
}

// codeWord: in a Korean sentence, a Latin word is code — lower-case start,
// 3+ letters (appointments, startDate, redirect_uri). Acronyms (ID, SMS) are words.
var codeWord = regexp.MustCompile(`(^|[^A-Za-z0-9_])[a-z][A-Za-z0-9_]{2,}`)

// codeShape: in an English sentence plain lower-case words are words, so
// only an identifier's shape counts — camelCase (rootUserId), snake_case
// (redirect_uri) or a member (user.name, userIds.includes).
var codeShape = regexp.MustCompile(`[a-z][a-z0-9]*[A-Z]|[A-Za-z0-9]_[A-Za-z0-9]|[A-Za-z_][A-Za-z0-9_]+\.[a-z][A-Za-z0-9_]+`)

var hangul = regexp.MustCompile(`\p{Hangul}`)

// HasCodeWord reports whether s names code (an identifier) rather than only
// words: any Latin word in a Korean sentence, an identifier's shape in an
// English one ("Delete user: refused for the root user" is words, oss-r6 S11).
// A quoted value in a Korean sentence ("'localhost'이면") is a value, not code
// (English keeps its quotes: an apostrophe is not one).
func HasCodeWord(s string) bool {
	if hangul.MatchString(s) {
		return codeWord.MatchString(stripQuoted(s))
	}
	return codeShape.MatchString(s)
}

// messageKinds: the quote claims' prefixes (as the extractor writes them)
// and the key of how the message shows.
var messageKinds = []struct{ prefix, seen string }{
	{"오류 문구: ", "review.seen.error"}, {"안내 문구: ", "review.seen.notice"}, {"응답 문구: ", "review.seen.response"},
	{"Error message: ", "review.seen.error"}, {"Notice message: ", "review.seen.notice"}, {"Response message: ", "review.seen.response"},
}

// cardMessage: the first message a person sees from the card's quote
// claims (rejected ones left out), and how it shows ("오류로").
func cardMessage(c cards.Card) (msg, seen string) {
	for _, k := range messageKinds {
		for _, cl := range c.Claims {
			if cl.Form != cards.FormQuote || cl.Status == cards.Rejected || !strings.HasPrefix(cl.Text, k.prefix) {
				continue
			}
			m := strings.TrimSpace(strings.TrimPrefix(cl.Text, k.prefix))
			m = strings.TrimSpace(strings.Trim(m, "'「」\""))
			m = strings.TrimSpace(reTemplate.ReplaceAllString(m, "…"))
			if m != "" {
				return oneLine(m), i18n.T(k.seen)
			}
		}
	}
	return "", ""
}

// userLine: how the rule shows to the user — the card's message (atlas.md §9-3 `사용자에게는`).
func userLine(c cards.Card, titleIsMessage bool) string {
	msg, seen := cardMessage(c)
	switch {
	case msg == "":
		return i18n.T("review.user.none")
	case titleIsMessage:
		return i18n.T("review.user.this", seen)
	}
	return i18n.T("review.user.quote", clipText(msg, 80), seen)
}
