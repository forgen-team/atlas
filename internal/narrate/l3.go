package narrate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/verify"
)

// L3 결정 이유: the link chain of a PR L1 marked as holding a decision (the
// PR, its comments, linked issues and their comments, the merge commit,
// Slack threads and documents naming the issue keys) → one decision card
// (origin narrated): what was decided, why only when the chain says so.
func init() {
	register(&spec{
		point: llm.L3, bundle: 1,
		task: `Task: sum up the decision from the original texts of a link chain (PR, comments, issues, commits, Slack, documents).
- what: what was decided, in one sentence.
- why: one sentence, only when the original text gives the reason. Otherwise leave it null and add the question {why_question} to unknowns.
- alternatives: only when the original text names other options that were considered.
- claims: other facts about the decision (when, where it applies, who reviewed it).
Schema: {"items":[{"target":"T1","what":{"text":"…","evidenceIds":["E1"]},"why":{"text":"…","evidenceIds":["E2"]},"alternatives":[{"text":"…","evidenceIds":["E3"]}],"claims":[{"text":"…","evidenceIds":["E1"]}],"unknowns":[{"question":"…","why":"…"}]}]}`,
		frags: []string{"why_question", `"Why was it changed this way?"`, `"왜 이렇게 바꿨나?"`},
		count: `SELECT COUNT(*) FROM raw_items r JOIN narrate_flags f ON f.item_id = r.id WHERE r.kind = 'pr' AND f.has_decision = 1`,
		load:  loadL3,
		valid: func(it item) error {
			if it.What == nil || it.What.Text == "" {
				return errors.New("what is required")
			}
			return nil
		},
		check: checkL3,
		write: writeDecision,
	})
}

func checkL3(ctx context.Context, db *sql.DB, u *unit, it item, p *verify.Pack) (outcome, []verify.TargetLog, error) {
	c := newChecker(ctx, db, u, p)
	var err error
	if c.o.What, err = c.one("what", it.What); err != nil {
		return outcome{}, nil, err
	}
	if c.o.Why, err = c.one("why", it.Why); err != nil {
		return outcome{}, nil, err
	}
	if c.o.Alternatives, err = c.list("alternatives", it.Alternatives); err != nil {
		return outcome{}, nil, err
	}
	if c.o.Claims, err = c.list("claims", it.Claims); err != nil {
		return outcome{}, nil, err
	}
	c.unknowns(it.Unknowns)
	return *c.o, c.logs, nil
}

func loadL3(ctx context.Context, db *sql.DB, limit int) ([]*unit, error) {
	if limit <= 0 {
		limit = -1
	}
	rows, err := db.QueryContext(ctx, `SELECT r.id, r.external_id, COALESCE(r.created_at,'') FROM raw_items r JOIN narrate_flags f ON f.item_id = r.id
		WHERE r.kind = 'pr' AND f.has_decision = 1 ORDER BY COALESCE(r.updated_at, r.created_at, '') DESC, r.id LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("L3 targets: %w", err)
	}
	var out []*unit
	for rows.Next() {
		u := &unit{}
		var ext string
		if err := rows.Scan(&u.target, &ext, &u.when); err != nil {
			rows.Close()
			return nil, err
		}
		u.label = "PR #" + ext + " 의 연결 체인"
		out = append(out, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, u := range out {
		if u.evidence, err = chain(ctx, db, u.target); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// writeDecision creates the decision card of a PR, or updates the one the
// last run made (claims synced, reviewed ones kept).
func writeDecision(ctx context.Context, r *runner, u *unit, o outcome) (written, error) {
	if o.What == nil {
		return written{}, errors.New("decision without a verified what")
	}
	body, err := decisionBody(u, o)
	if err != nil {
		return written{}, err
	}
	claims := append([]verify.Kept{*o.What}, o.Alternatives...)
	if o.Why != nil {
		claims = append(claims, *o.Why)
	}
	claims = append(claims, o.Claims...)
	title := clip(o.What.Text, 120)
	cardID := ""
	if u.prev != nil && u.prev.CardID != "" {
		if ok, err := rowExists(ctx, r.db, `SELECT 1 FROM cards WHERE id = ?`, u.prev.CardID); err != nil {
			return written{}, err
		} else if ok {
			cardID = u.prev.CardID
		}
	}
	if cardID == "" {
		created, err := cards.Create(ctx, r.db, cards.NewCard{WorkspaceID: r.ws, Kind: "decision", Title: title, Body: body, Origin: "narrated"})
		if err != nil {
			return written{}, err
		}
		cardID = created.Card.ID
	} else if _, err := cards.Update(ctx, r.db, cardID, cards.Patch{Title: &title, Body: body}); err != nil {
		return written{}, err
	}
	return syncAll(ctx, r, u, cardID, claims, o.Unknowns)
}

// decisionBody is the §4.3 decision body: what, why (only when verified),
// alternatives, when (the PR date), chain (the evidence the sentences cite).
func decisionBody(u *unit, o outcome) (json.RawMessage, error) {
	why, alts, chainIDs := "", []string{}, []string{}
	if o.Why != nil {
		why = o.Why.Text
	}
	for _, a := range o.Alternatives {
		alts = append(alts, a.Text)
	}
	seen := map[string]bool{}
	for _, k := range o.kept() {
		for _, eid := range k.EvidenceIDs {
			if eid != "" && !seen[eid] {
				seen[eid] = true
				chainIDs = append(chainIDs, eid)
			}
		}
	}
	return json.Marshal(map[string]any{"decision": map[string]any{"what": o.What.Text, "why": why, "alternatives": alts,
		"when": u.when, "chain": chainIDs}, "prItemId": u.target})
}
