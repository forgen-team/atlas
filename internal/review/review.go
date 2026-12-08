// Package review builds the review queue of the 확인함 screen (design §3 S7,
// §4.5): claims whose evidence changed (needs_recheck, with the latest
// recheck event's before/after diff), claims whose evidence conflicts,
// questions for senior colleagues (question cards and claims sent as
// questions) and the top unreviewed claims. It only reads; verdicts go
// through cards.Review.
package review

import (
	"context"
	"fmt"
	"sort"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
)

// Tabs of the queue (GET …/review-queue?tab=).
const (
	TabRecheck    = "recheck"
	TabConflicts  = "conflicts"
	TabQuestions  = "questions"
	TabUnreviewed = "unreviewed"
)

// Tabs lists the tabs in screen order.
var Tabs = []string{TabRecheck, TabConflicts, TabQuestions, TabUnreviewed}

// UnreviewedLimit is how many unreviewed claims the unreviewed tab shows ("상위").
const UnreviewedLimit = 50

// CardRef is the card an item belongs to.
type CardRef struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Grade     string `json:"grade"`
	Status    string `json:"status"`
	UpdatedAt string `json:"updatedAt"`
}

// ClaimRef is the claim an item is about.
type ClaimRef struct {
	ID     string `json:"id"`
	Ord    int    `json:"ord"`
	Text   string `json:"text"`
	Grade  string `json:"grade"`
	Status string `json:"status"`
}

// Recheck is the latest recheck event of a needs_recheck claim.
type Recheck struct {
	EventID   int64  `json:"eventId"`
	Reason    string `json:"reason"`
	BeforeRef string `json:"beforeRef,omitempty"`
	AfterRef  string `json:"afterRef,omitempty"`
	// Diff is cards.LineDiff of the before/after quotes ("  ", "- ", "+ " line prefixes).
	Diff      string `json:"diff,omitempty"`
	CreatedAt string `json:"createdAt"`
}

// Location is where a person can open an evidence: a label, and a URL when the source has one.
type Location struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	URL   string `json:"url,omitempty"`
}

// ConflictSide is one evidence of a conflicting claim with what its quote says.
type ConflictSide struct {
	Location     Location `json:"location"`
	Quote        string   `json:"quote"`
	Matched      []string `json:"matched"`
	Missing      []string `json:"missing"`
	OtherNumbers []string `json:"otherNumbers,omitempty"`
}

// Question is a question for a senior colleague.
type Question struct {
	// From: "card" (a question card) or "asked" (a claim sent as a question).
	From            string     `json:"from"`
	Question        string     `json:"question"`
	Why             string     `json:"why"`
	SuggestedPeople []string   `json:"suggestedPeople"`
	Locations       []Location `json:"locations"`
	Blocked         int        `json:"blocked"`
	CreatedAt       string     `json:"createdAt"`
}

// Item is one row of a tab.
type Item struct {
	Tab       string         `json:"tab"`
	Card      CardRef        `json:"card"`
	Claim     *ClaimRef      `json:"claim,omitempty"`
	Recheck   *Recheck       `json:"recheck,omitempty"`
	Conflicts []ConflictSide `json:"conflicts,omitempty"`
	Question  *Question      `json:"question,omitempty"`
	// Explain: business-word title, what differs, why, which verdict (recheck · conflicts · unreviewed).
	Explain *Explanation `json:"explain,omitempty"`
}

// Queue returns the items of one tab, highest priority first.
func Queue(ctx context.Context, db evidence.DB, tab string) ([]Item, error) {
	var items []Item
	var err error
	switch tab {
	case TabRecheck:
		items, err = recheckItems(ctx, db)
	case TabConflicts:
		items, err = conflictItems(ctx, db)
	case TabQuestions:
		return questionItems(ctx, db)
	case TabUnreviewed:
		items, _, err = unreviewedItems(ctx, db, UnreviewedLimit)
	default:
		return nil, fmt.Errorf("%w: unknown tab %q", cards.ErrInvalid, tab)
	}
	for i := range items {
		ex := Explain(items[i])
		items[i].Explain = &ex
	}
	return items, err
}

// claimRow is a claim joined with its card.
type claimRow struct {
	card  CardRef
	claim ClaimRef
}

const claimRowColumns = `c.id, c.kind, c.title, c.grade, c.status, c.updated_at, cl.id, cl.ord, cl.text, cl.grade, cl.status`

func scanClaimRow(row interface{ Scan(...any) error }, extra ...any) (claimRow, error) {
	var r claimRow
	dest := []any{&r.card.ID, &r.card.Kind, &r.card.Title, &r.card.Grade, &r.card.Status, &r.card.UpdatedAt,
		&r.claim.ID, &r.claim.Ord, &r.claim.Text, &r.claim.Grade, &r.claim.Status}
	err := row.Scan(append(dest, extra...)...)
	return r, err
}

// recheckReasonRank orders recheck reasons: a changed code span first (the
// confirmed rule itself may have changed), then a changed document, a
// dropped grade, a lost evidence row, anything else.
var recheckReasonRank = map[string]int{
	cards.ReasonSpanChanged: 0, cards.ReasonDocChanged: 1, cards.ReasonGradeDropped: 2, cards.ReasonEvidenceOrphaned: 3,
}

func reasonRank(reason string) int {
	if r, ok := recheckReasonRank[reason]; ok {
		return r
	}
	return len(recheckReasonRank)
}

// recheckItems: needs_recheck claims with their latest recheck event
// (unresolved first). Priority: reason rank (recheckReasonRank), then the
// newest event, then card kind (kindRank), then claim order.
func recheckItems(ctx context.Context, db evidence.DB) ([]Item, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+claimRowColumns+`, COALESCE(e.id,0), COALESCE(e.reason,''), COALESCE(e.before_ref,''),
		COALESCE(e.after_ref,''), COALESCE(e.diff,''), COALESCE(e.created_at,'')
		FROM claims cl JOIN cards c ON c.id = cl.card_id
		LEFT JOIN recheck_events e ON e.id = (SELECT x.id FROM recheck_events x WHERE x.claim_id = cl.id ORDER BY x.resolved_at IS NULL DESC, x.id DESC LIMIT 1)
		WHERE cl.status = ? AND c.archived_at IS NULL`, cards.NeedsRecheck)
	if err != nil {
		return nil, fmt.Errorf("recheck queue: %w", err)
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		var ev Recheck
		r, err := scanClaimRow(rows, &ev.EventID, &ev.Reason, &ev.BeforeRef, &ev.AfterRef, &ev.Diff, &ev.CreatedAt)
		if err != nil {
			return nil, err
		}
		item := Item{Tab: TabRecheck, Card: r.card, Claim: &r.claim}
		if ev.EventID != 0 {
			item.Recheck = &ev
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if ra, rb := reasonRank(eventReason(a)), reasonRank(eventReason(b)); ra != rb {
			return ra < rb
		}
		if ta, tb := eventTime(a), eventTime(b); ta != tb {
			return ta > tb
		}
		return byKindThenOrd(a, b)
	})
	return items, nil
}

func eventReason(it Item) string {
	if it.Recheck == nil {
		return ""
	}
	return it.Recheck.Reason
}

func eventTime(it Item) string {
	if it.Recheck == nil {
		return ""
	}
	return it.Recheck.CreatedAt
}

// kindRank orders card kinds for review: rules people act on first.
var kindRank = map[string]int{"policy": 0, "decision": 1, "term": 2, "system": 3, "tacit": 4, "question": 5}

func byKindThenOrd(a, b Item) bool {
	if ka, kb := kindRank[a.Card.Kind], kindRank[b.Card.Kind]; ka != kb {
		return ka < kb
	}
	if a.Card.ID != b.Card.ID {
		return a.Card.UpdatedAt > b.Card.UpdatedAt || a.Card.UpdatedAt == b.Card.UpdatedAt && a.Card.ID < b.Card.ID
	}
	return a.Claim.Ord < b.Claim.Ord
}

// conflictItems: claims of non-archived cards whose evidence conflicts
// (design §4.4 conflict flag) and that no person has judged yet (unreviewed
// or needs_recheck — a confirmed / rejected / asked claim is handled, an
// asked one shows under questions). Priority: the stronger claim grade
// first (code evidence contradicting a document is the most urgent), then
// card kind, then the most recently updated card, then claim order.
func conflictItems(ctx context.Context, db evidence.DB) ([]Item, error) {
	ids, err := cardIDs(ctx, db, `conflict = 1 AND archived_at IS NULL`)
	if err != nil {
		return nil, err
	}
	items := []Item{}
	for _, cardID := range ids {
		card, err := cards.Get(ctx, db, cardID)
		if err != nil {
			return nil, err
		}
		for _, cl := range card.Claims {
			if !cl.Conflict || cl.Status != cards.Unreviewed && cl.Status != cards.NeedsRecheck {
				continue
			}
			sides := make([]ConflictSide, 0, len(cl.Evidence))
			for _, ce := range cl.Evidence {
				sides = append(sides, ConflictSide{Location: LocationOf(ce.Evidence), Quote: ce.Evidence.Quote,
					Matched: ce.Verify.Matched, Missing: ce.Verify.Missing, OtherNumbers: ce.Verify.OtherNumbers})
			}
			items = append(items, Item{Tab: TabConflicts, Card: refOf(card), Claim: claimRef(cl), Conflicts: sides})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if ga, gb := evidence.GradeRank(a.Claim.Grade), evidence.GradeRank(b.Claim.Grade); ga != gb {
			return ga > gb
		}
		return byKindThenOrd(a, b)
	})
	return items, nil
}

// unreviewedItems: unreviewed claims of non-question cards, top limit (0 =
// count only) and the total. Priority: card kind (kindRank), then the
// weakest grade first (추정 → 문서 → 코드: the claims that most need a
// person's judgement), then the most recently updated card, then claim order.
func unreviewedItems(ctx context.Context, db evidence.DB, limit int) ([]Item, int, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+claimRowColumns+` FROM claims cl JOIN cards c ON c.id = cl.card_id
		WHERE cl.status = ? AND c.kind != 'question' AND c.archived_at IS NULL`, cards.Unreviewed)
	if err != nil {
		return nil, 0, fmt.Errorf("unreviewed queue: %w", err)
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		r, err := scanClaimRow(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, Item{Tab: TabUnreviewed, Card: r.card, Claim: &r.claim})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	score, err := candidateScores(ctx, db)
	if err != nil {
		return nil, 0, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if ka, kb := kindRank[a.Card.Kind], kindRank[b.Card.Kind]; ka != kb {
			return ka < kb
		}
		if ga, gb := evidence.GradeRank(a.Claim.Grade), evidence.GradeRank(b.Claim.Grade); ga != gb {
			return ga < gb
		}
		// the strongest rules first, a card's claims together (B4 2차 판정: 앞 20개가 점수 낮은 한 카드의 주장 반복)
		if sa, sb := score[a.Card.ID], score[b.Card.ID]; a.Card.ID != b.Card.ID && sa != sb {
			if sa.score != sb.score {
				return sa.score > sb.score
			}
			return sa.key < sb.key // ties as the card list and `atlas policy --list` order them
		}
		return byKindThenOrd(a, b)
	})
	total := len(items)
	if len(items) > limit {
		items = items[:limit]
	}
	return items, total, nil
}

// candidateScores: card id → score and key of the policy candidate it was made from.
func candidateScores(ctx context.Context, db evidence.DB) (map[string]cardRank, error) {
	rows, err := db.QueryContext(ctx, `SELECT c.id, p.score, p.cand_key FROM cards c JOIN policy_candidates p ON p.id = c.candidate_id`)
	if err != nil {
		return nil, fmt.Errorf("candidate scores: %w", err)
	}
	defer rows.Close()
	out := map[string]cardRank{}
	for rows.Next() {
		var id string
		var r cardRank
		if err := rows.Scan(&id, &r.score, &r.key); err != nil {
			return nil, err
		}
		out[id] = r
	}
	return out, rows.Err()
}

// cardRank: the order of a policy card (score DESC, then candidate key).
type cardRank struct {
	score float64
	key   string
}

func cardIDs(ctx context.Context, db evidence.DB, where string, args ...any) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM cards WHERE `+where+` ORDER BY updated_at DESC, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list cards: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var cardID string
		if err := rows.Scan(&cardID); err != nil {
			return nil, err
		}
		out = append(out, cardID)
	}
	return out, rows.Err()
}

func refOf(c cards.Card) CardRef {
	return CardRef{ID: c.ID, Kind: c.Kind, Title: c.Title, Grade: c.Grade, Status: c.Status, UpdatedAt: c.UpdatedAt}
}

func claimRef(c cards.Claim) *ClaimRef {
	return &ClaimRef{ID: c.ID, Ord: c.Ord, Text: c.Text, Grade: c.Grade, Status: c.Status}
}
