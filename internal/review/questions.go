package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
)

// questionBody is the body of a question card (design §4.3).
type questionBody struct {
	Question        string   `json:"question"`
	Why             string   `json:"why"`
	SuggestedPeople []string `json:"suggestedPeople"`
	BlockedClaims   []string `json:"blockedClaims"`
	Answer          string   `json:"answer"`
}

// questionItems: open questions for senior colleagues — question cards
// without an answer (not confirmed / rejected / archived) and claims a
// person sent as a question (status asked). Priority: the question that
// blocks the most claims first, then the one waiting longest, then id.
func questionItems(ctx context.Context, db evidence.DB) ([]Item, error) {
	fromCards, err := questionCards(ctx, db)
	if err != nil {
		return nil, err
	}
	asked, err := askedClaims(ctx, db)
	if err != nil {
		return nil, err
	}
	items := append(fromCards, asked...)
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i].Question, items[j].Question
		if a.Blocked != b.Blocked {
			return a.Blocked > b.Blocked
		}
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt < b.CreatedAt
		}
		return itemKey(items[i]) < itemKey(items[j])
	})
	return items, nil
}

func itemKey(it Item) string {
	if it.Claim != nil {
		return it.Claim.ID
	}
	return it.Card.ID
}

func questionCards(ctx context.Context, db evidence.DB) ([]Item, error) {
	ids, err := cardIDs(ctx, db, `kind = 'question' AND archived_at IS NULL AND status NOT IN (?, ?)`, cards.Confirmed, cards.Rejected)
	if err != nil {
		return nil, err
	}
	items := []Item{}
	for _, cardID := range ids {
		card, err := cards.Get(ctx, db, cardID)
		if err != nil {
			return nil, err
		}
		var body questionBody
		if err := json.Unmarshal(card.Body, &body); err != nil {
			return nil, fmt.Errorf("question card %s body: %w", cardID, err)
		}
		if strings.TrimSpace(body.Answer) != "" {
			continue
		}
		q := Question{From: "card", Question: QuestionTitle(or(body.Question, card.Title)), Why: body.Why, SuggestedPeople: nonNil(body.SuggestedPeople),
			Locations: []Location{}, Blocked: len(body.BlockedClaims), CreatedAt: card.CreatedAt}
		for _, claimID := range body.BlockedClaims {
			cl, err := cards.GetClaim(ctx, db, claimID)
			if errors.Is(err, cards.ErrNotFound) {
				continue // the blocked claim was deleted since; the question still stands
			}
			if err != nil {
				return nil, err
			}
			q.Locations = appendLocations(q.Locations, cl.Evidence)
		}
		items = append(items, Item{Tab: TabQuestions, Card: refOf(card), Question: &q})
	}
	return items, nil
}

// askedClaims: claims whose status is asked, as questions. Why carries the
// card and the note of the asking review.
func askedClaims(ctx context.Context, db evidence.DB) ([]Item, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+claimRowColumns+`, COALESCE(r.note,''), COALESCE(r.at,'') FROM claims cl JOIN cards c ON c.id = cl.card_id
		LEFT JOIN reviews r ON r.id = (SELECT x.id FROM reviews x WHERE x.target_kind = 'claim' AND x.target_id = cl.id AND x.verdict = 'asked' ORDER BY x.id DESC LIMIT 1)
		WHERE cl.status = ? AND c.archived_at IS NULL`, cards.Asked)
	if err != nil {
		return nil, fmt.Errorf("asked claims: %w", err)
	}
	type asked struct {
		row      claimRow
		note, at string
	}
	var list []asked
	for rows.Next() {
		var a asked
		if a.row, err = scanClaimRow(rows, &a.note, &a.at); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	items := []Item{}
	for _, a := range list {
		cl, err := cards.GetClaim(ctx, db, a.row.claim.ID)
		if err != nil {
			return nil, err
		}
		why := i18n.T("review.q.asked", a.row.card.Title)
		if a.note != "" {
			why += i18n.T("review.q.note", a.note)
		}
		people, err := suggestedPeople(ctx, db, a.row.card.ID)
		if err != nil {
			return nil, err
		}
		claim := a.row.claim
		q := Question{From: "asked", Question: claim.Text, Why: why, SuggestedPeople: people,
			Locations: appendLocations([]Location{}, cl.Evidence), Blocked: 1, CreatedAt: a.at}
		items = append(items, Item{Tab: TabQuestions, Card: a.row.card, Claim: &claim, Question: &q})
	}
	return items, nil
}

// suggestedPeople reads body.suggestedPeople of a card when it has one.
func suggestedPeople(ctx context.Context, db evidence.DB, cardID string) ([]string, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT body_json FROM cards WHERE id = ?`, cardID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var body struct {
		SuggestedPeople []string `json:"suggestedPeople"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		return nil, fmt.Errorf("card %s body: %w", cardID, err)
	}
	return nonNil(body.SuggestedPeople), nil
}

func appendLocations(out []Location, evs []cards.ClaimEvidence) []Location {
	seen := map[string]bool{}
	for _, l := range out {
		seen[l.Label] = true
	}
	for _, ce := range evs {
		l := LocationOf(ce.Evidence)
		if !seen[l.Label] {
			seen[l.Label] = true
			out = append(out, l)
		}
	}
	return out
}

// LocationOf names where an evidence is: "repo/path:12-14@abc1234" for code,
// the issue key / PR number / document heading / channel otherwise.
func LocationOf(ev evidence.Evidence) Location {
	l := ev.Locator
	loc := Location{Kind: ev.Kind, URL: l.URL}
	switch {
	case ev.Kind == evidence.KindCodeSpan:
		loc.Label = fmt.Sprintf("%s/%s:%d-%d", l.Repo, l.Path, l.StartLine, l.EndLine)
		if c := l.Commit; c != "" {
			loc.Label += "@" + c[:min(7, len(c))]
		}
	case l.IssueKey != "":
		loc.Label = l.IssueKey
	case l.PRNumber > 0:
		loc.Label = fmt.Sprintf("PR #%d", l.PRNumber)
	case l.Heading != "":
		loc.Label = or(l.DocID, i18n.T("review.q.doc")) + " › " + l.Heading
	case l.DocID != "":
		loc.Label = l.DocID
	case l.Channel != "":
		loc.Label = "#" + l.Channel
	case l.URL != "":
		loc.Label = l.URL
	default:
		loc.Label = ev.Kind + " " + ev.ID
	}
	return loc
}

// QuestionsMarkdown renders the open questions as a list to paste into a
// message to senior colleagues: question, why, evidence locations, people to ask.
func QuestionsMarkdown(items []Item) string {
	var b strings.Builder
	b.WriteString(i18n.T("review.q.md.title", len(items)))
	if len(items) == 0 {
		b.WriteString(i18n.T("review.q.md.none"))
		return b.String()
	}
	for i, it := range items {
		q := it.Question
		fmt.Fprintf(&b, "\n%d. **%s**\n", i+1, oneLine(q.Question))
		if q.Why != "" {
			b.WriteString(i18n.T("review.q.md.why", oneLine(q.Why)))
		}
		b.WriteString(i18n.T("review.q.md.where", locationsMarkdown(q.Locations)))
		people := i18n.T("review.q.md.nopeople")
		if len(q.SuggestedPeople) > 0 {
			people = strings.Join(q.SuggestedPeople, ", ")
		}
		b.WriteString(i18n.T("review.q.md.people", people))
	}
	return b.String()
}

func locationsMarkdown(list []Location) string {
	if len(list) == 0 {
		return i18n.T("review.q.md.noloc")
	}
	parts := make([]string, len(list))
	for i, l := range list {
		parts[i] = "`" + strings.ReplaceAll(l.Label, "`", "'") + "`"
		if l.URL != "" {
			parts[i] = "[" + parts[i] + "](" + l.URL + ")"
		}
	}
	return strings.Join(parts, ", ")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func or(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
