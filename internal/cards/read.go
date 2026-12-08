package cards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
)

const cardColumns = `id, workspace_id, kind, title, COALESCE(area_id,''), body_json, grade, status, conflict, origin,
	COALESCE(candidate_id,''), snapshot_group, created_at, updated_at, summary`

func scanCard(row interface{ Scan(...any) error }) (Card, error) {
	var c Card
	var body string
	err := row.Scan(&c.ID, &c.WorkspaceID, &c.Kind, &c.Title, &c.AreaID, &body, &c.Grade, &c.Status, &c.Conflict, &c.Origin,
		&c.CandidateID, &c.SnapshotGroup, &c.CreatedAt, &c.UpdatedAt, &c.Summary)
	c.Body = json.RawMessage(body)
	return c, err
}

func getCard(ctx context.Context, db evidence.DB, cardID string) (Card, error) {
	c, err := scanCard(db.QueryRowContext(ctx, `SELECT `+cardColumns+` FROM cards WHERE id = ?`, cardID))
	if errors.Is(err, sql.ErrNoRows) {
		return Card{}, fmt.Errorf("card %s: %w", cardID, ErrNotFound)
	}
	return c, err
}

// Get reads a card with its claims, their evidence and literal checks.
func Get(ctx context.Context, db evidence.DB, cardID string) (Card, error) {
	c, err := getCard(ctx, db, cardID)
	if err != nil {
		return Card{}, err
	}
	if c.Claims, err = claimsOf(ctx, db, cardID); err != nil {
		return c, err
	}
	// The stored flag is set at the last regrade; the claims are checked now
	// (a rule change such as WordOnly applies without a regrade).
	c.Conflict = false
	for _, cl := range c.Claims {
		if cl.Conflict && cl.Status != Rejected {
			c.Conflict = true
		}
	}
	return c, nil
}

// GetClaim reads one claim with its evidence.
func GetClaim(ctx context.Context, db evidence.DB, claimID string) (Claim, error) {
	var cardID string
	err := db.QueryRowContext(ctx, `SELECT card_id FROM claims WHERE id = ?`, claimID).Scan(&cardID)
	if errors.Is(err, sql.ErrNoRows) {
		return Claim{}, fmt.Errorf("claim %s: %w", claimID, ErrNotFound)
	}
	if err != nil {
		return Claim{}, err
	}
	all, err := claimsOf(ctx, db, cardID)
	if err != nil {
		return Claim{}, err
	}
	for _, c := range all {
		if c.ID == claimID {
			return c, nil
		}
	}
	return Claim{}, fmt.Errorf("claim %s: %w", claimID, ErrNotFound)
}

func claimsOf(ctx context.Context, db evidence.DB, cardID string) ([]Claim, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, card_id, ord, text, grade, status, form, COALESCE(unseen,''),
		COALESCE((SELECT e.before_text FROM claim_edits e WHERE e.claim_id = claims.id AND e.undone_at IS NULL ORDER BY e.id LIMIT 1), '')
		FROM claims WHERE card_id = ? ORDER BY ord`, cardID)
	if err != nil {
		return nil, fmt.Errorf("list claims: %w", err)
	}
	var out []Claim
	for rows.Next() {
		var c Claim
		if err := rows.Scan(&c.ID, &c.CardID, &c.Ord, &c.Text, &c.Grade, &c.Status, &c.Form, &c.Unseen, &c.OriginalText); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Evidence, err = claimEvidence(ctx, db, out[i].ID); err != nil {
			return nil, err
		}
		_, out[i].Conflict = evidence.GradeClaim(checked(out[i].Evidence))
		if out[i].Undoable, err = Undoable(ctx, db, out[i].ID, out[i].Status); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func checked(list []ClaimEvidence) []evidence.Checked {
	out := make([]evidence.Checked, len(list))
	for i, ce := range list {
		out[i] = evidence.Checked{Kind: ce.Evidence.Kind, State: ce.Evidence.State, Verify: ce.Verify, Quote: ce.Evidence.Quote}
	}
	return out
}

func claimEvidence(ctx context.Context, db evidence.DB, claimID string) ([]ClaimEvidence, error) {
	rows, err := db.QueryContext(ctx, `SELECT evidence_id, verify_json FROM claim_evidence WHERE claim_id = ? ORDER BY rowid`, claimID)
	if err != nil {
		return nil, fmt.Errorf("claim evidence: %w", err)
	}
	type pair struct{ id, verify string }
	var pairs []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.id, &p.verify); err != nil {
			rows.Close()
			return nil, err
		}
		pairs = append(pairs, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]ClaimEvidence, 0, len(pairs))
	for _, p := range pairs {
		ev, err := evidence.Get(ctx, db, p.id)
		if err != nil {
			return nil, err
		}
		ce := ClaimEvidence{Evidence: ev}
		if err := json.Unmarshal([]byte(p.verify), &ce.Verify); err != nil {
			return nil, fmt.Errorf("claim %s verify_json: %w", claimID, err)
		}
		out = append(out, ce)
	}
	return out, nil
}

// Filter narrows List. Empty fields do not filter.
type Filter struct {
	Kind   string
	Status string
	Q      string // title / claim text; 3+ characters use the trigram index
	Limit  int    // < 1 → 200
	// ByScore: policy candidates' score first (cards with none after), then
	// most recent — the policy list leads with the strongest rules, not the
	// last run's (B4 2차 판정: 높은 점수 카드가 43~61번째).
	ByScore bool
}

// List returns cards (without claims), most recently updated first (ByScore: highest candidate score first).
func List(ctx context.Context, db evidence.DB, f Filter) ([]Card, error) {
	where, args := []string{"archived_at IS NULL"}, []any{}
	if f.Kind != "" {
		where, args = append(where, "kind = ?"), append(args, f.Kind)
	}
	if f.Status != "" {
		where, args = append(where, "status = ?"), append(args, f.Status)
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		if utf8.RuneCountInString(q) >= 3 {
			where = append(where, "rowid IN (SELECT rowid FROM cards_fts WHERE cards_fts MATCH ?)")
			args = append(args, `"`+strings.ReplaceAll(q, `"`, `""`)+`"`)
		} else {
			like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q) + "%"
			where = append(where, `(title LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM claims c WHERE c.card_id = cards.id AND c.text LIKE ? ESCAPE '\'))`)
			args = append(args, like, like)
		}
	}
	limit := f.Limit
	if limit < 1 {
		limit = 200
	}
	order := "updated_at DESC, id DESC"
	if f.ByScore {
		// the same order as `atlas policy --list`: score, then the candidate key (B4 r5: ties differed)
		order = "(SELECT p.score FROM policy_candidates p WHERE p.id = cards.candidate_id) DESC NULLS LAST, " +
			"(SELECT p.cand_key FROM policy_candidates p WHERE p.id = cards.candidate_id), " + order
	}
	rows, err := db.QueryContext(ctx, `SELECT `+cardColumns+` FROM cards WHERE `+strings.Join(where, " AND ")+
		` ORDER BY `+order+` LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("list cards: %w", err)
	}
	defer rows.Close()
	out := []Card{}
	for rows.Next() {
		c, err := scanCard(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
