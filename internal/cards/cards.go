// Package cards stores knowledge cards and their claims (design §4.1): CRUD
// in transactions, claim grading from evidence (§4.4, through
// internal/evidence), the review state machine and reviews (§4.5), links
// (§4.6) and re-anchoring after new snapshots (§4.5).
package cards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
)

// Card kinds and origins (cards.kind / cards.origin). The cards.kind CHECK in
// migrations/workspace/001_init.sql still lists person and risk (migrations only
// add); nothing creates those kinds, so they are not accepted here.
var (
	Kinds   = []string{"system", "policy", "decision", "term", "tacit", "question"}
	Origins = []string{"extracted", "narrated", "human"}
)

// ErrNotFound is returned when a card or claim does not exist; ErrInvalid
// wraps rejected input (unknown verdict, kind, …).
var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid input")
)

// Card is a cards row; Claims is filled by Get.
type Card struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	// Summary: the business-word sentence that stands for the title (atlas.md §9-5), "" until the narration writes one.
	Summary       string          `json:"summary,omitempty"`
	AreaID        string          `json:"areaId,omitempty"`
	Body          json.RawMessage `json:"body"`
	Grade         string          `json:"grade"`
	Status        string          `json:"status"`
	Conflict      bool            `json:"conflict"`
	Origin        string          `json:"origin"`
	CandidateID   string          `json:"candidateId,omitempty"`
	SnapshotGroup string          `json:"snapshotGroup"`
	CreatedAt     string          `json:"createdAt"`
	UpdatedAt     string          `json:"updatedAt"`
	Claims        []Claim         `json:"claims,omitempty"`
}

// Claim is a claims row with its evidence and literal checks (Get only).
type Claim struct {
	ID     string `json:"id"`
	CardID string `json:"cardId"`
	Ord    int    `json:"ord"`
	Text   string `json:"text"`
	Grade  string `json:"grade"`
	Status string `json:"status"`
	// Form: fact | quote | test | rule | term (ClassifyForm).
	Form     string `json:"form"`
	Unseen   string `json:"unseen,omitempty"`
	Conflict bool   `json:"conflict"`
	// OriginalText: the sentence before a person fixed it (고쳐서 승인), "" when not fixed.
	OriginalText string `json:"originalText,omitempty"`
	// Undoable: the last verdict on the claim can be taken back (verdict undo).
	Undoable bool            `json:"undoable"`
	Evidence []ClaimEvidence `json:"evidence,omitempty"`
}

// ClaimEvidence is one evidence of a claim with its claim_evidence.verify_json.
type ClaimEvidence struct {
	Evidence evidence.Evidence     `json:"evidence"`
	Verify   evidence.Verification `json:"verify"`
}

// NewCard is the input of Create.
type NewCard struct {
	WorkspaceID string
	Kind        string
	Title       string
	AreaID      string
	Body        json.RawMessage // nil → {}
	Origin      string
	CandidateID string
	// SnapshotGroup: empty → CurrentSnapshotGroup.
	SnapshotGroup string
	Claims        []NewClaim
}

// NewClaim is one claim to store: its sentence and the ids of saved
// evidence. Form "" → ClassifyForm of the card kind and sentence.
type NewClaim struct {
	Text        string
	EvidenceIDs []string
	Unseen      string
	Form        string
}

// Created is the result of Create: the card (with claims) and the question
// cards made from claims whose grade was unknown (not stored as claims).
type Created struct {
	Card      Card   `json:"card"`
	Questions []Card `json:"questions"`
}

// Create stores a card and its claims in one transaction. Each claim is
// checked against its evidence; a claim with no usable evidence (grade
// unknown) becomes a question card instead (design §4.4).
func Create(ctx context.Context, db *sql.DB, in NewCard) (Created, error) {
	if err := validateCard(in); err != nil {
		return Created{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Created{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if in.SnapshotGroup == "" {
		if in.SnapshotGroup, err = CurrentSnapshotGroup(ctx, tx); err != nil {
			return Created{}, err
		}
	}
	cardID, err := insertCard(ctx, tx, in)
	if err != nil {
		return Created{}, err
	}
	out := Created{Questions: []Card{}}
	for _, c := range in.Claims {
		q, err := addClaim(ctx, tx, cardID, in, c)
		if err != nil {
			return Created{}, err
		}
		if q != nil {
			out.Questions = append(out.Questions, *q)
		}
	}
	if err := refreshCard(ctx, tx, cardID); err != nil {
		return Created{}, err
	}
	if err := ftsInsert(ctx, tx, cardID); err != nil {
		return Created{}, err
	}
	if err := tx.Commit(); err != nil {
		return Created{}, err
	}
	out.Card, err = Get(ctx, db, cardID)
	return out, err
}

func validateCard(in NewCard) error {
	if !oneOf(in.Kind, Kinds) {
		return fmt.Errorf("unknown card kind %q", in.Kind)
	}
	if !oneOf(in.Origin, Origins) {
		return fmt.Errorf("unknown card origin %q", in.Origin)
	}
	if in.Title == "" || in.WorkspaceID == "" {
		return errors.New("card needs a workspace and a title")
	}
	if len(in.Body) > 0 && !json.Valid(in.Body) {
		return errors.New("card body is not valid JSON")
	}
	return nil
}

func oneOf(s string, list []string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func insertCard(ctx context.Context, tx *sql.Tx, in NewCard) (string, error) {
	body := in.Body
	if len(body) == 0 {
		body = json.RawMessage(`{}`)
	}
	cardID, now := id.New(), id.Now()
	_, err := tx.ExecContext(ctx, `INSERT INTO cards (id, workspace_id, kind, title, area_id, body_json, grade, status, conflict, origin,
		candidate_id, snapshot_group, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?)`,
		cardID, in.WorkspaceID, in.Kind, in.Title, nullable(in.AreaID), string(body), evidence.GradeUnknown, Unreviewed,
		in.Origin, nullable(in.CandidateID), in.SnapshotGroup, now, now)
	if err != nil {
		return "", fmt.Errorf("insert card: %w", err)
	}
	return cardID, nil
}

// addClaim stores c on the card, or (grade unknown) makes a question card and returns it.
func addClaim(ctx context.Context, tx *sql.Tx, cardID string, card NewCard, c NewClaim) (*Card, error) {
	evs, err := loadEvidence(ctx, tx, card.WorkspaceID, c.EvidenceIDs)
	if err != nil {
		return nil, err
	}
	grade, _, checks := gradeFor(c.Text, evs)
	if grade == evidence.GradeUnknown {
		q, err := toQuestion(ctx, tx, card, c.Text, "근거 없는 주장: "+card.Title)
		return &q, err
	}
	var ord int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(ord), -1) + 1 FROM claims WHERE card_id = ?`, cardID).Scan(&ord); err != nil {
		return nil, err
	}
	form := c.Form
	if form == "" {
		form = ClassifyForm(card.Kind, c.Text)
	}
	status := Unreviewed
	if autoConfirms(form, evs, checks) {
		status = AutoConfirmed
	}
	claimID := id.New()
	if _, err := tx.ExecContext(ctx, `INSERT INTO claims (id, card_id, ord, text, grade, status, unseen, form) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		claimID, cardID, ord, c.Text, grade, status, nullable(c.Unseen), form); err != nil {
		return nil, fmt.Errorf("insert claim: %w", err)
	}
	for i, ev := range evs {
		raw, err := json.Marshal(checks[i])
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO claim_evidence (claim_id, evidence_id, verify_json) VALUES (?, ?, ?)`,
			claimID, ev.ID, string(raw)); err != nil {
			return nil, fmt.Errorf("insert claim evidence: %w", err)
		}
	}
	return nil, nil
}

func loadEvidence(ctx context.Context, tx *sql.Tx, workspaceID string, ids []string) ([]evidence.Evidence, error) {
	out := make([]evidence.Evidence, 0, len(ids))
	seen := map[string]bool{}
	for _, eid := range ids {
		if seen[eid] {
			continue
		}
		seen[eid] = true
		ev, err := evidence.Get(ctx, tx, eid)
		if err != nil {
			return nil, err
		}
		if ev.WorkspaceID != workspaceID {
			return nil, fmt.Errorf("evidence %s belongs to another workspace", eid)
		}
		out = append(out, ev)
	}
	return out, nil
}

// gradeFor checks text against each evidence quote and grades the claim.
func gradeFor(text string, evs []evidence.Evidence) (grade string, conflict bool, checks []evidence.Verification) {
	items := make([]evidence.Checked, len(evs))
	checks = make([]evidence.Verification, len(evs))
	for i, ev := range evs {
		checks[i] = evidence.Verify(text, ev.Quote)
		items[i] = evidence.Checked{Kind: ev.Kind, State: ev.State, Verify: checks[i], Quote: ev.Quote}
	}
	grade, conflict = evidence.GradeClaim(items)
	return grade, conflict, checks
}

// ToQuestion stores a question card for a claim that has no verified
// evidence (design §4.3 question body: question, why, suggestedPeople,
// blockedClaims).
func ToQuestion(ctx context.Context, db *sql.DB, workspaceID, origin, question, why string) (Card, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Card{}, err
	}
	defer func() { _ = tx.Rollback() }()
	group, err := CurrentSnapshotGroup(ctx, tx)
	if err != nil {
		return Card{}, err
	}
	q, err := toQuestion(ctx, tx, NewCard{WorkspaceID: workspaceID, Origin: origin, SnapshotGroup: group}, question, why)
	if err != nil {
		return Card{}, err
	}
	return q, tx.Commit()
}

func toQuestion(ctx context.Context, tx *sql.Tx, from NewCard, question, why string) (Card, error) {
	body, err := json.Marshal(map[string]any{"question": question, "why": why, "suggestedPeople": []string{}, "blockedClaims": []string{}})
	if err != nil {
		return Card{}, err
	}
	in := NewCard{WorkspaceID: from.WorkspaceID, Kind: "question", Title: question, AreaID: from.AreaID, Body: body,
		Origin: from.Origin, SnapshotGroup: from.SnapshotGroup}
	if err := validateCard(in); err != nil {
		return Card{}, err
	}
	qid, err := insertCard(ctx, tx, in)
	if err != nil {
		return Card{}, err
	}
	if err := ftsInsert(ctx, tx, qid); err != nil {
		return Card{}, err
	}
	return getCard(ctx, tx, qid)
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
