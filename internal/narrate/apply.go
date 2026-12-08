package narrate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/verify"
)

// syncClaims makes the card's narrated claims match want while keeping
// review state (DESIGN §4.5): a previous narrated claim with the same
// sentence stays as it is — a sentence a person fixed (고쳐서 승인) also
// matches its original, so narrating again keeps the fixed sentence and adds
// no copy of the original; one no longer produced is deleted only while
// unreviewed (confirmed, rejected, asked … stay). Extracted claims are never
// touched. It returns the narrated claim ids now on the card and the
// question cards made for claims the card graded unknown.
func syncClaims(ctx context.Context, db *sql.DB, cardID string, prev []string, want []verify.Kept) (ids, questions []string, err error) {
	have, stale, err := previousClaims(ctx, db, prev)
	if err != nil {
		return nil, nil, err
	}
	matched := map[string]bool{} // claim id
	for _, k := range want {
		if c, ok := have[k.Text]; ok {
			if !matched[c.ID] {
				ids = append(ids, c.ID)
				matched[c.ID] = true
			}
			continue
		}
		cid, q, err := addClaim(ctx, db, cardID, k)
		if err != nil {
			return nil, nil, err
		}
		if cid != "" {
			ids = append(ids, cid)
		}
		if q != "" {
			questions = append(questions, q)
		}
	}
	for _, text := range sortedKeys(have) {
		if c := have[text]; !matched[c.ID] {
			matched[c.ID] = true
			stale = append(stale, c)
		}
	}
	kept, err := dropStale(ctx, db, stale)
	return append(ids, kept...), questions, err
}

// previousClaims maps each previous narrated claim by its sentence and, when
// a person fixed it, by its original sentence too. A second claim with the
// same sentence is returned as stale.
func previousClaims(ctx context.Context, db *sql.DB, prev []string) (map[string]cards.Claim, []cards.Claim, error) {
	have := map[string]cards.Claim{}
	var stale []cards.Claim
	for _, cid := range prev {
		c, err := cards.GetClaim(ctx, db, cid)
		if errors.Is(err, cards.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if _, dup := have[c.Text]; dup {
			stale = append(stale, c)
			continue
		}
		have[c.Text] = c
		if _, dup := have[c.OriginalText]; c.OriginalText != "" && !dup {
			have[c.OriginalText] = c
		}
	}
	return have, stale, nil
}

// dropStale deletes the unreviewed claims and returns the ids of the others.
func dropStale(ctx context.Context, db *sql.DB, stale []cards.Claim) ([]string, error) {
	var kept []string
	for _, c := range stale {
		if c.Status != cards.Unreviewed {
			kept = append(kept, c.ID)
			continue
		}
		if err := cards.DeleteClaim(ctx, db, c.ID); err != nil {
			return nil, err
		}
	}
	return kept, nil
}

// addClaim adds one checked sentence and returns the new claim id, or the
// question card id when the card graded it unknown.
func addClaim(ctx context.Context, db *sql.DB, cardID string, k verify.Kept) (claimID, questionID string, err error) {
	card, q, err := cards.AddClaim(ctx, db, cardID, cards.NewClaim{Text: k.Text, EvidenceIDs: k.EvidenceIDs})
	if err != nil {
		return "", "", err
	}
	if q != nil {
		return "", q.ID, nil
	}
	for i := len(card.Claims) - 1; i >= 0; i-- {
		if card.Claims[i].Text == k.Text {
			return card.Claims[i].ID, "", nil
		}
	}
	return "", "", fmt.Errorf("claim %q not found on card %s after adding", k.Text, cardID)
}

// syncQuestions keeps one narrated question card per unknown: previous ones
// with the same question stay, the rest are deleted while unreviewed.
func syncQuestions(ctx context.Context, db *sql.DB, ws string, prev []string, unknowns []verify.Unknown) ([]string, error) {
	have := map[string]string{} // question → card id
	status := map[string]string{}
	for _, qid := range prev {
		c, err := cards.Get(ctx, db, qid)
		if errors.Is(err, cards.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		have[c.Title], status[c.ID] = c.ID, c.Status
	}
	var out []string
	for _, u := range unknowns {
		if u.Question == "" {
			continue
		}
		if qid, ok := have[u.Question]; ok {
			out = append(out, qid)
			delete(have, u.Question)
			continue
		}
		c, err := cards.ToQuestion(ctx, db, ws, "narrated", u.Question, nonEmpty(u.Why, "근거 묶음 안에 답이 없음"))
		if err != nil {
			return nil, err
		}
		out = append(out, c.ID)
	}
	for _, q := range sortedKeys(have) {
		qid := have[q]
		if status[qid] != cards.Unreviewed {
			out = append(out, qid)
			continue
		}
		if err := cards.Delete(ctx, db, qid); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func nonEmpty(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// setBody returns the card body with key set to value (other keys kept).
func setBody(body json.RawMessage, key string, value any) (json.RawMessage, error) {
	m := map[string]any{}
	if len(body) > 0 {
		if err := json.Unmarshal(body, &m); err != nil {
			return nil, fmt.Errorf("card body: %w", err)
		}
	}
	m[key] = value
	return json.Marshal(m)
}

// bodyMap decodes a card body (empty → empty map).
func bodyMap(body json.RawMessage) (map[string]any, error) {
	m := map[string]any{}
	if len(body) == 0 {
		return m, nil
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("card body: %w", err)
	}
	return m, nil
}

// str reads a string at a path of nested JSON objects.
func str(m map[string]any, path ...string) string {
	var cur any = m
	for _, k := range path {
		obj, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = obj[k]
	}
	s, _ := cur.(string)
	return s
}

// materialize saves the not yet stored evidence a kept sentence cites (L3
// chain items) and fills its ids; an identical stored row is reused.
func materialize(ctx context.Context, db *sql.DB, ws string, p *verify.Pack, o *outcome) error {
	saved := map[string]string{}
	for _, k := range o.kept() {
		for i, ref := range k.Refs {
			if i < len(k.EvidenceIDs) && k.EvidenceIDs[i] != "" {
				continue
			}
			if eid, ok := saved[ref]; ok {
				k.EvidenceIDs[i] = eid
				continue
			}
			it, ok := p.Lookup(ref)
			if !ok {
				return fmt.Errorf("pack has no %s", ref)
			}
			ev := it.Evidence
			ev.WorkspaceID = ws
			if err := saveOrReuse(ctx, db, &ev); err != nil {
				return err
			}
			saved[ref], k.EvidenceIDs[i] = ev.ID, ev.ID
		}
	}
	return nil
}

func saveOrReuse(ctx context.Context, db *sql.DB, ev *evidence.Evidence) error {
	err := db.QueryRowContext(ctx, `SELECT id FROM evidence WHERE kind = ? AND quote = ? AND content_version = ?
		AND COALESCE(json_extract(locator_json, '$.itemId'), '') = ? AND COALESCE(json_extract(locator_json, '$.commit'), '') = ? LIMIT 1`,
		ev.Kind, ev.Quote, ev.Anchor.ContentVersion, ev.Locator.ItemID, ev.Locator.Commit).Scan(&ev.ID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("find evidence: %w", err)
	}
	return evidence.Save(ctx, db, ev)
}
