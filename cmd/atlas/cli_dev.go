package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("dev", "usage.dev", func(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
		if len(args) == 2 && args[0] == "seed-cards" {
			return seedCards(ctx, m, args[1], out)
		}
		return errUsage
	})
}

// reConstant finds `const NAME = 123` lines (TS/JS, optional export, type and trailing comment).
var reConstant = regexp.MustCompile(`^\s*(?:export\s+)?const\s+([A-Z][A-Z0-9_]{2,})\s*(?::[^=]+)?=\s*(\d{2,})\s*;?\s*(?://.*)?$`)

// constant is one constant line in the snapshot.
type constant struct {
	path, name, value string
	line              int
}

// seeder makes the dev cards of one workspace from one snapshot.
type seeder struct {
	ctx      context.Context
	db       *sql.DB
	ws, snap string
	out      io.Writer
	made     int
}

// seedCards runs `atlas dev seed-cards <ws>`: cards for the card / review
// screens backed by real code_span evidence of the latest git snapshot —
// confirmed-then-changed (needs_recheck with a diff), asked, conflicting
// (code vs a document), inferred, unknown (→ question card), plain
// unreviewed — and links between them.
func seedCards(ctx context.Context, m *workspace.Manager, ref string, out io.Writer) error {
	ws, err := m.Open(ctx, ref)
	if err != nil {
		return err
	}
	snap, err := latestGitSnapshot(ctx, ws.DB())
	if err != nil {
		return err
	}
	consts, err := findConstants(ctx, ws.DB(), snap, 5)
	if err != nil {
		return err
	}
	if len(consts) < 3 {
		return i18n.Errorf("dev.few_constants", len(consts))
	}
	s := &seeder{ctx: ctx, db: ws.DB(), ws: ws.ID, snap: snap, out: out}
	if err := s.run(consts); err != nil {
		return err
	}
	fmt.Fprint(out, i18n.T("dev.made", s.made, snap))
	return nil
}

func latestGitSnapshot(ctx context.Context, db *sql.DB) (string, error) {
	var snap string
	err := db.QueryRowContext(ctx, `SELECT s.id FROM snapshots s JOIN sources src ON src.id = s.source_id
		WHERE src.kind = 'git' AND s.status = 'done' ORDER BY s.taken_at DESC LIMIT 1`).Scan(&snap)
	if errors.Is(err, sql.ErrNoRows) {
		return "", i18n.Errorf("dev.no_snapshot")
	}
	return snap, err
}

// findConstants returns up to limit constants, one per file, outside tests, in path order.
func findConstants(ctx context.Context, db *sql.DB, snap string, limit int) ([]constant, error) {
	rows, err := db.QueryContext(ctx, `SELECT f.path, b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.snapshot_id = ? AND f.excluded_reason IS NULL AND (f.path LIKE '%.ts' OR f.path LIKE '%.js') ORDER BY f.path`, snap)
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	defer rows.Close()
	var out []constant
	for rows.Next() && len(out) < limit {
		var path, content string
		if err := rows.Scan(&path, &content); err != nil {
			return nil, err
		}
		if filerole.IsTest(path) {
			continue
		}
		for i, line := range strings.Split(content, "\n") {
			if m := reConstant.FindStringSubmatch(line); m != nil {
				out = append(out, constant{path: path, name: m[1], value: m[2], line: i + 1})
				break
			}
		}
	}
	return out, rows.Err()
}

func (s *seeder) run(c []constant) error {
	recheck, err := s.recheckCard(c[0])
	if err != nil {
		return err
	}
	asked, err := s.askedCard(c[1])
	if err != nil {
		return err
	}
	term, err := s.card("term", c[2].name, "", cards.NewClaim{Text: i18n.T("dev.claim.constant", c[2].name, c[2].value), EvidenceIDs: s.code(c[2], 0)})
	if err != nil {
		return err
	}
	if err := s.conflictCard(c[0]); err != nil {
		return err
	}
	decision, err := s.decisionCard(c[0])
	if err != nil {
		return err
	}
	question, err := s.questionCard(c[0], recheck.Claims[0].ID, asked.Claims[0].ID)
	if err != nil {
		return err
	}
	for _, k := range c[3:] {
		if _, err := s.card("policy", i18n.T("dev.title.base", k.name), "", cards.NewClaim{Text: i18n.T("dev.claim.value", k.name, k.value), EvidenceIDs: s.code(k, 2)}); err != nil {
			return err
		}
	}
	return s.links(cards.Link{FromID: term.ID, ToID: recheck.ID, Rel: "term_of"}, cards.Link{FromID: decision.ID, ToID: recheck.ID, Rel: "explains"},
		cards.Link{FromID: question.ID, ToID: asked.ID, Rel: "asks_about"})
}

// code saves code_span evidence around the constant (± around lines) and returns its id
// (nil when it cannot be built — the claim then becomes a question card).
func (s *seeder) code(c constant, around int) []string {
	start, end := max(1, c.line-around), c.line+around
	symbol := ""
	if sym, err := evidence.SymbolAt(s.ctx, s.db, s.snap, c.path, c.line); err == nil {
		symbol = sym.SymbolPath
	}
	ev, err := evidence.CodeSpan(s.ctx, s.db, s.ws, s.snap, c.path, start, end, symbol)
	if err != nil {
		ev, err = evidence.CodeSpan(s.ctx, s.db, s.ws, s.snap, c.path, c.line, c.line, symbol)
	}
	if err == nil {
		err = evidence.Save(s.ctx, s.db, &ev)
	}
	if err != nil {
		fmt.Fprint(s.out, i18n.T("dev.no_evidence", c.path, c.line, err))
		return nil
	}
	return []string{ev.ID}
}

func (s *seeder) card(kind, title, body string, claims ...cards.NewClaim) (cards.Card, error) {
	in := cards.NewCard{WorkspaceID: s.ws, Kind: kind, Title: title, Origin: "extracted", Claims: claims}
	if body != "" {
		in.Body = json.RawMessage(body)
	}
	created, err := cards.Create(s.ctx, s.db, in)
	s.made += 1 + len(created.Questions)
	return created.Card, err
}

// recheckCard: a confirmed policy whose code then changed (needs_recheck +
// a recheck event with the before/after diff), plus a claim without evidence (→ question card).
func (s *seeder) recheckCard(c constant) (cards.Card, error) {
	claim := cards.NewClaim{Text: i18n.T("dev.claim.value", c.name, c.value), EvidenceIDs: s.code(c, 1)}
	card, err := s.card("policy", i18n.T("dev.title.base", c.name), "", claim, cards.NewClaim{Text: i18n.T("dev.claim.unknown")})
	if err != nil {
		return card, err
	}
	if len(card.Claims) == 0 || len(card.Claims[0].Evidence) == 0 {
		return card, i18n.Errorf("dev.no_code_evidence", c.path, c.line)
	}
	cl := card.Claims[0]
	if _, err := cards.Review(s.ctx, s.db, cl.ID, cards.VerdictConfirmed, i18n.T("dev.note.confirmed")); err != nil {
		return card, err
	}
	ev := cl.Evidence[0].Evidence
	n, err := strconv.Atoi(c.value)
	if err != nil {
		return card, err
	}
	after := strings.Replace(ev.Quote, c.value, strconv.Itoa(n*2), 1)
	ref := fmt.Sprintf("%s:%s:%d-%d@", ev.Locator.Repo, ev.Locator.Path, ev.Locator.StartLine, ev.Locator.EndLine)
	for _, q := range []string{`UPDATE claims SET status = 'needs_recheck' WHERE id = ?`, `UPDATE cards SET status = 'needs_recheck' WHERE id = (SELECT card_id FROM claims WHERE id = ?)`} {
		if _, err := s.db.ExecContext(s.ctx, q, cl.ID); err != nil {
			return card, err
		}
	}
	_, err = s.db.ExecContext(s.ctx, `INSERT INTO recheck_events (claim_id, evidence_id, reason, before_ref, after_ref, diff, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		cl.ID, ev.ID, cards.ReasonSpanChanged, ref+ev.Anchor.ContentVersion, ref+"dev-seed", cards.LineDiff(ev.Quote, after), id.Now())
	return card, err
}

// askedCard: a policy whose claim was sent as a question with a note.
func (s *seeder) askedCard(c constant) (cards.Card, error) {
	people, err := s.people()
	if err != nil {
		return cards.Card{}, err
	}
	body, err := json.Marshal(map[string]any{"suggestedPeople": people})
	if err != nil {
		return cards.Card{}, err
	}
	card, err := s.card("policy", i18n.T("dev.title.prod", c.name), string(body),
		cards.NewClaim{Text: i18n.T("dev.claim.prod", c.name, c.value), EvidenceIDs: s.code(c, 0)})
	if err != nil {
		return card, err
	}
	if len(card.Claims) == 0 {
		return card, i18n.Errorf("dev.no_code_evidence", c.path, c.line)
	}
	_, err = cards.Review(s.ctx, s.db, card.Claims[0].ID, cards.VerdictAsked, i18n.T("dev.note.asked"))
	return card, err
}

// conflictCard: code says the value, a document says another (conflict flag).
func (s *seeder) conflictCard(c constant) error {
	n, err := strconv.Atoi(c.value)
	if err != nil {
		return err
	}
	doc := evidence.Evidence{WorkspaceID: s.ws, Kind: evidence.KindDocSection, Quote: i18n.T("dev.doc.quote", c.name, n+10),
		Locator: evidence.Locator{DocID: i18n.T("dev.doc.id"), Heading: i18n.T("dev.doc.heading")}, Anchor: evidence.Anchor{ContentVersion: "dev-seed"}, DerivedFrom: "text"}
	if err := evidence.Save(s.ctx, s.db, &doc); err != nil {
		return err
	}
	_, err = s.card("policy", i18n.T("dev.title.conflict", c.name), "",
		cards.NewClaim{Text: i18n.T("dev.claim.value", c.name, c.value), EvidenceIDs: append(s.code(c, 0), doc.ID)})
	return err
}

// decisionCard: an inferred claim backed by a metric.
func (s *seeder) decisionCard(c constant) (cards.Card, error) {
	metric := evidence.Evidence{WorkspaceID: s.ws, Kind: evidence.KindMetric, Quote: i18n.T("dev.metric"),
		Locator: evidence.Locator{Path: c.path}, Anchor: evidence.Anchor{ContentVersion: "dev-seed"}, DerivedFrom: "history"}
	if err := evidence.Save(s.ctx, s.db, &metric); err != nil {
		return cards.Card{}, err
	}
	return s.card("decision", i18n.T("dev.title.decision", c.name), "", cards.NewClaim{Text: i18n.T("dev.claim.decision"), EvidenceIDs: []string{metric.ID}})
}

func (s *seeder) questionCard(c constant, blocked ...string) (cards.Card, error) {
	people, err := s.people()
	if err != nil {
		return cards.Card{}, err
	}
	body, err := json.Marshal(map[string]any{"question": i18n.T("dev.question", c.name), "why": i18n.T("dev.question.why"),
		"suggestedPeople": people, "blockedClaims": blocked})
	if err != nil {
		return cards.Card{}, err
	}
	return s.card("question", i18n.T("dev.question", c.name), string(body))
}

// people returns up to two identity names (history analysis fills identities).
func (s *seeder) people() ([]string, error) {
	rows, err := s.db.QueryContext(s.ctx, `SELECT display_name FROM identities ORDER BY confirmed DESC, display_name LIMIT 2`)
	if err != nil {
		return nil, fmt.Errorf("list identities: %w", err)
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (s *seeder) links(list ...cards.Link) error {
	for _, l := range list {
		l.WorkspaceID, l.FromKind, l.ToKind, l.Method = s.ws, "card", "card", "human"
		if _, err := cards.AddLink(s.ctx, s.db, l); err != nil {
			return err
		}
	}
	return nil
}
