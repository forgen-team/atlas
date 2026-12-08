package cards

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
)

func TestTransitionTable(t *testing.T) {
	statuses := []string{Unreviewed, Confirmed, Rejected, Asked, NeedsRecheck, Orphaned}
	allowed := map[string]map[string]bool{
		Unreviewed:   {Confirmed: true, Rejected: true, Asked: true, Orphaned: true},
		Asked:        {Confirmed: true, Rejected: true, Orphaned: true},
		Confirmed:    {NeedsRecheck: true, Orphaned: true},
		NeedsRecheck: {Confirmed: true, Rejected: true, Orphaned: true},
		Rejected:     {Orphaned: true},
		Orphaned:     {},
	}
	for _, from := range statuses {
		for _, to := range statuses {
			err := Transition(from, to)
			if allowed[from][to] != (err == nil) {
				t.Errorf("%s → %s: err=%v, want allowed=%v", from, to, err, allowed[from][to])
			}
			var bad ErrTransition
			if err != nil && !errors.As(err, &bad) {
				t.Errorf("%s → %s: error %T, want ErrTransition", from, to, err)
			}
		}
	}
	if Transition("bogus", Confirmed) == nil || Transition(Unreviewed, "bogus") == nil {
		t.Error("unknown statuses must fail")
	}
}

func TestCardStatus(t *testing.T) {
	cases := []struct {
		claims []string
		want   string
	}{
		{nil, Unreviewed},
		{[]string{Confirmed, Confirmed}, Confirmed},
		{[]string{Confirmed, Rejected}, Confirmed},
		{[]string{Rejected, Rejected}, Rejected},
		{[]string{Confirmed, Unreviewed}, Unreviewed},
		{[]string{Unreviewed, NeedsRecheck, Orphaned}, NeedsRecheck},
		{[]string{Confirmed, Orphaned}, Orphaned},
		{[]string{Confirmed, Asked}, Asked},
		{[]string{AutoConfirmed, AutoConfirmed}, Unreviewed}, // the machine's check is not a person's
		{[]string{Confirmed, AutoConfirmed}, Confirmed},
		{[]string{AutoConfirmed, Unreviewed}, Unreviewed},
	}
	for _, c := range cases {
		if got := cardStatus(c.claims); got != c.want {
			t.Errorf("%v → %s, want %s", c.claims, got, c.want)
		}
	}
}

func TestCreateGradesAndQuestions(t *testing.T) {
	db := openDB(t)
	src := addSource(t, db, "git", "app")
	snap := putSnapshot(t, db, src, "c1", map[string]string{path: v1}, v1Syms)
	code := codeEvidence(t, db, snap, path, 2, 2, path+"#SESSION_TIMEOUT_MIN")
	human := evidence.Evidence{WorkspaceID: ws, Kind: evidence.KindHuman, Quote: "김 팀장: 30분이 맞다", Anchor: evidence.Anchor{ContentVersion: "2026-11-25"}, DerivedFrom: "human"}
	if err := evidence.Save(ctx, db, &human); err != nil {
		t.Fatal(err)
	}
	out := createCard(t, db, "policy", "세션 만료 정책",
		NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{code.ID}},
		NewClaim{Text: "팀장이 30분을 정했다.", EvidenceIDs: []string{human.ID}},
		NewClaim{Text: "만료 전에 경고를 띄운다.", EvidenceIDs: nil})
	card := out.Card
	if len(card.Claims) != 2 || card.Grade != evidence.GradeInferred || card.Status != Unreviewed || card.Conflict {
		t.Fatalf("card: %d claims grade %s status %s conflict %v", len(card.Claims), card.Grade, card.Status, card.Conflict)
	}
	if card.Claims[0].Grade != evidence.GradeCode || card.Claims[1].Grade != evidence.GradeInferred {
		t.Errorf("claim grades %s %s", card.Claims[0].Grade, card.Claims[1].Grade)
	}
	v := card.Claims[0].Evidence[0].Verify
	if !v.OK || len(v.Matched) != 1 || v.Matched[0] != "30분" {
		t.Errorf("verify_json %+v", v)
	}
	if len(out.Questions) != 1 || out.Questions[0].Kind != "question" || out.Questions[0].Grade != evidence.GradeUnknown {
		t.Fatalf("questions %+v", out.Questions)
	}
	var body map[string]any
	if err := json.Unmarshal(out.Questions[0].Body, &body); err != nil || body["question"] != "만료 전에 경고를 띄운다." {
		t.Errorf("question body %s %v", out.Questions[0].Body, err)
	}

	// Rejecting the weak claim lifts the card to its remaining claim's grade.
	review(t, db, card.Claims[1].ID, VerdictRejected)
	if c, err := Get(ctx, db, card.ID); err != nil || c.Grade != evidence.GradeCode || c.Status != Unreviewed {
		t.Errorf("after reject: %s/%s %v", c.Grade, c.Status, err)
	}
	if _, err := Create(ctx, db, NewCard{WorkspaceID: ws, Kind: "policy", Title: "x", Origin: "extracted",
		Claims: []NewClaim{{Text: "x", EvidenceIDs: []string{"missing"}}}}); !errors.Is(err, evidence.ErrNotFound) {
		t.Errorf("unknown evidence id: %v", err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM cards WHERE title = 'x'`); n != 0 {
		t.Errorf("failed create left %d cards", n)
	}
}

func countRows(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestConflictCard(t *testing.T) {
	db := openDB(t)
	git := addSource(t, db, "git", "app")
	snap := putSnapshot(t, db, git, "c1", map[string]string{path: "export const SESSION_TIMEOUT_MIN = 60\n"}, nil)
	code := codeEvidence(t, db, snap, path, 1, 1, "")
	wiki := addSource(t, db, "confluence", "wiki")
	itemID := id.New()
	mustExec(t, db, `INSERT INTO raw_items (id, source_id, kind, external_id, version, body, body_hash) VALUES (?, ?, 'page', 'P1', '1', ?, 'h')`,
		itemID, wiki, "세션은 30분 후 만료됩니다.")
	doc, err := evidence.ItemQuote(ctx, db, ws, itemID, evidence.KindDocSection, "세션은 30분 후 만료됩니다.")
	if err != nil {
		t.Fatal(err)
	}
	if err := evidence.Save(ctx, db, &doc); err != nil {
		t.Fatal(err)
	}
	card := createCard(t, db, "policy", "세션 만료", NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{doc.ID, code.ID}}).Card
	if !card.Conflict || !card.Claims[0].Conflict || card.Grade != evidence.GradeInferred {
		t.Errorf("doc 30분 vs code 60: conflict %v/%v grade %s", card.Conflict, card.Claims[0].Conflict, card.Grade)
	}
	if v := card.Claims[0].Evidence[1].Verify; v.OK || v.Missing[0] != "30분" || v.OtherNumbers[0] != "60" {
		t.Errorf("code verify %+v", v)
	}
}

func TestListUpdateDelete(t *testing.T) {
	db := openDB(t)
	human := evidence.Evidence{WorkspaceID: ws, Kind: evidence.KindHuman, Quote: "들음", Anchor: evidence.Anchor{ContentVersion: "d"}}
	if err := evidence.Save(ctx, db, &human); err != nil {
		t.Fatal(err)
	}
	a := createCard(t, db, "policy", "결제 할인 상한", NewClaim{Text: "상한이 있다.", EvidenceIDs: []string{human.ID}}).Card
	b := createCard(t, db, "term", "청구 용어", NewClaim{Text: "청구는 claim 이다.", EvidenceIDs: []string{human.ID}}).Card
	list := func(f Filter) []string {
		t.Helper()
		cs, err := List(ctx, db, f)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, c := range cs {
			ids = append(ids, c.ID)
		}
		return ids
	}
	if got := list(Filter{Kind: "term"}); len(got) != 1 || got[0] != b.ID {
		t.Errorf("kind filter %v", got)
	}
	if got := list(Filter{Q: "결제"}); len(got) != 1 || got[0] != a.ID {
		t.Errorf("2-char search %v", got)
	}
	if got := list(Filter{Q: "할인"}); len(got) != 1 || got[0] != a.ID {
		t.Errorf("fts search %v", got)
	}
	if got := list(Filter{Q: "claim 이다"}); len(got) != 1 || got[0] != b.ID {
		t.Errorf("claim text search %v", got)
	}
	title := "외래 결제 할인"
	if _, err := Update(ctx, db, a.ID, Patch{Title: &title, Body: json.RawMessage(`{"rule":{}}`)}); err != nil {
		t.Fatal(err)
	}
	if got := list(Filter{Q: "외래 결제"}); len(got) != 1 || got[0] != a.ID {
		t.Errorf("search after title update %v", got)
	}
	review(t, db, a.Claims[0].ID, VerdictConfirmed)
	if got := list(Filter{Status: Confirmed}); len(got) != 1 || got[0] != a.ID {
		t.Errorf("status filter %v", got)
	}
	updated, q, err := AddClaim(ctx, db, a.ID, NewClaim{Text: "근거 없는 말"})
	if err != nil || q == nil || len(updated.Claims) != 1 {
		t.Fatalf("AddClaim without evidence: claims %d question %v err %v", len(updated.Claims), q, err)
	}
	if err := DeleteClaim(ctx, db, b.Claims[0].ID); err != nil {
		t.Fatal(err)
	}
	if c, err := Get(ctx, db, b.ID); err != nil || len(c.Claims) != 0 || c.Grade != evidence.GradeUnknown {
		t.Errorf("after DeleteClaim: %d claims grade %s %v", len(c.Claims), c.Grade, err)
	}
	if err := Delete(ctx, db, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := Get(ctx, db, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted card: %v", err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM claim_evidence`); n != 0 {
		t.Errorf("claim_evidence rows left: %d", n)
	}
	if got := list(Filter{Q: "외래 결제"}); len(got) != 0 {
		t.Errorf("deleted card still found %v", got)
	}
}

func TestReviewFlow(t *testing.T) {
	db := openDB(t)
	src := addSource(t, db, "git", "app")
	snap := putSnapshot(t, db, src, "c1", map[string]string{path: v1}, v1Syms)
	ev := codeEvidence(t, db, snap, path, 2, 2, "")
	cl := createCard(t, db, "policy", "세션", NewClaim{Text: "만료는 30분.", EvidenceIDs: []string{ev.ID}}).Card.Claims[0]

	if c := review(t, db, cl.ID, VerdictUnsure); c.Status != Unreviewed {
		t.Errorf("unsure changed status to %s", c.Status)
	}
	review(t, db, cl.ID, VerdictAsked)
	review(t, db, cl.ID, VerdictConfirmed)
	_, err := Review(ctx, db, cl.ID, VerdictAsked, "")
	var bad ErrTransition
	if !errors.As(err, &bad) || bad.From != Confirmed || bad.To != Asked {
		t.Errorf("confirmed → asked: %v", err)
	}
	if _, err := Review(ctx, db, cl.ID, "maybe", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad verdict: %v", err)
	}
	if _, err := Review(ctx, db, "nope", VerdictConfirmed, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing claim: %v", err)
	}
	rs, err := Reviews(ctx, db, "claim", cl.ID)
	if err != nil || len(rs) != 3 {
		t.Fatalf("reviews %d %v", len(rs), err)
	}
	if rs[2].Verdict != VerdictConfirmed || rs[2].SnapshotGroup != snap {
		t.Errorf("review record %+v, want snapshot group %s", rs[2], snap)
	}
}

func TestLinks(t *testing.T) {
	db := openDB(t)
	lid, err := AddLink(ctx, db, Link{WorkspaceID: ws, FromKind: "card", FromID: "C1", ToKind: "symbol", ToID: "src/a.ts#f", Rel: "implements", Method: "static"})
	if err != nil || lid == 0 {
		t.Fatalf("AddLink %d %v", lid, err)
	}
	if _, err := AddLink(ctx, db, Link{WorkspaceID: ws, FromKind: "card", FromID: "C1", ToKind: "card", ToID: "C2", Rel: "likes", Method: "static"}); err == nil {
		t.Error("unknown rel must fail")
	}
	for _, node := range [][2]string{{"card", "C1"}, {"symbol", "src/a.ts#f"}} {
		ls, err := Links(ctx, db, node[0], node[1])
		if err != nil || len(ls) != 1 || ls[0].Rel != "implements" {
			t.Errorf("links of %v: %+v %v", node, ls, err)
		}
	}
}

// statusChanges records card status changes seen by OnStatusChange hooks (export's stale flag uses the same hook).
var statusChanges []string

func init() {
	OnStatusChange(func(_ context.Context, _ *sql.Tx, cardID, from, to string) error {
		statusChanges = append(statusChanges, from+"→"+to)
		return nil
	})
}

func TestUndoVerdict(t *testing.T) {
	db := openDB(t)
	human := evidence.Evidence{WorkspaceID: ws, Kind: evidence.KindHuman, Quote: "들음", Anchor: evidence.Anchor{ContentVersion: "d"}}
	if err := evidence.Save(ctx, db, &human); err != nil {
		t.Fatal(err)
	}
	card := createCard(t, db, "policy", "되돌리기", NewClaim{Text: "상한이 있다.", EvidenceIDs: []string{human.ID}}).Card
	cl := card.Claims[0].ID

	if _, err := Review(ctx, db, cl, VerdictUndo, ""); !errors.Is(err, ErrNoUndo) {
		t.Errorf("undo with no verdict: %v", err)
	}
	statusChanges = nil
	if c := review(t, db, cl, VerdictConfirmed); !c.Undoable {
		t.Error("a fresh verdict must be undoable")
	}
	c := review(t, db, cl, VerdictUndo)
	if c.Status != Unreviewed || c.Undoable {
		t.Errorf("after undo: %s undoable=%v", c.Status, c.Undoable)
	}
	if want := []string{"unreviewed→confirmed", "confirmed→unreviewed"}; !equal(statusChanges, want) {
		t.Errorf("status hooks %v, want %v (export stale follows undo too)", statusChanges, want)
	}
	if _, err := Review(ctx, db, cl, VerdictUndo, ""); !errors.Is(err, ErrNoUndo) {
		t.Errorf("an undo is not undone: %v", err)
	}
	rs, err := Reviews(ctx, db, "claim", cl)
	if err != nil || len(rs) != 2 || rs[1].Verdict != VerdictUndo || rs[1].FromStatus != Confirmed || rs[0].FromStatus != Unreviewed {
		t.Errorf("reviews %+v %v", rs, err)
	}

	// Only the last verdict: asked → confirmed, undo goes back to asked.
	review(t, db, cl, VerdictAsked)
	review(t, db, cl, VerdictConfirmed)
	if c := review(t, db, cl, VerdictUndo); c.Status != Asked {
		t.Errorf("undo after asked → confirmed: %s, want asked", c.Status)
	}
	// unsure changes nothing, so undo skips it and takes back the verdict before it.
	review(t, db, cl, VerdictRejected)
	review(t, db, cl, VerdictUnsure)
	if c := review(t, db, cl, VerdictUndo); c.Status != Asked {
		t.Errorf("undo after rejected + unsure: %s, want asked", c.Status)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The policy list leads with the strongest rules (candidate score), not the
// last run's cards; a card with no candidate comes after (B4 2차 판정).
// SetSummary leaves the card's place in the recency order alone.
func TestListByScoreAndSetSummary(t *testing.T) {
	db := openDB(t)
	human := evidence.Evidence{WorkspaceID: ws, Kind: evidence.KindHuman, Quote: "들음", Anchor: evidence.Anchor{ContentVersion: "d"}}
	if err := evidence.Save(ctx, db, &human); err != nil {
		t.Fatal(err)
	}
	mk := func(title string, score float64) string {
		c := createCard(t, db, "policy", title, NewClaim{Text: title + " 규칙", EvidenceIDs: []string{human.ID}}).Card
		if score > 0 {
			cand := id.New()
			mustExec(t, db, `INSERT INTO policy_candidates (id, workspace_id, snapshot_group, signals_json, score, input_hash, state, cand_key, card_id)
				VALUES (?, ?, 'g', '[]', ?, 'h', 'live', ?, ?)`, cand, ws, score, cand, c.ID)
			mustExec(t, db, `UPDATE cards SET candidate_id = ? WHERE id = ?`, cand, c.ID)
		}
		time.Sleep(2 * time.Millisecond)
		return c.ID
	}
	strong, manual, weak := mk("strong", 9), mk("manual", 0), mk("weak", 1)
	ids := func(f Filter) []string {
		cs, err := List(ctx, db, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range cs {
			out = append(out, c.ID)
		}
		return out
	}
	if got := ids(Filter{Kind: "policy", ByScore: true}); strings.Join(got, ",") != strings.Join([]string{strong, weak, manual}, ",") {
		t.Errorf("by score: %v, want strong, weak, manual", got)
	}
	if got := ids(Filter{Kind: "policy"}); got[0] != weak {
		t.Errorf("default stays most recent first: %v", got)
	}
	if err := SetSummary(ctx, db, strong, " Delete role: refused if id is ROOT_ROLE_ID (1) "); err != nil {
		t.Fatal(err)
	}
	c, err := Get(ctx, db, strong)
	if err != nil {
		t.Fatal(err)
	}
	if c.Summary != "Delete role: refused if id is ROOT_ROLE_ID (1)" {
		t.Errorf("summary %q", c.Summary)
	}
	if got := ids(Filter{Kind: "policy"}); got[0] != weak {
		t.Errorf("a summary does not move the card up: %v", got)
	}
	if err := SetSummary(ctx, db, "nope", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown card: %v", err)
	}
}
