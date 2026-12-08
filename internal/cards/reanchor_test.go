package cards

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
)

const path = "src/session.ts"

const v1 = `// 세션 설정
export const SESSION_TIMEOUT_MIN = 30

export function calcDiscount(amount: number): number {
  const rate = 0.3
  return Math.min(amount * rate, 50000)
}
`

var v1Syms = []sym{{path, "SESSION_TIMEOUT_MIN", 2, 2}, {path, "calcDiscount", 4, 7}}

// fixture: snapshot v1, evidence on the constant and on the function, one
// confirmed claim on each, plus an unreviewed claim on the constant.
type fixture struct {
	db                         *sql.DB
	source                     string
	timeoutEv, discountEv         evidence.Evidence
	timeoutClaim, discountClaim   string
	timeoutDraft, discountNoIdent string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	db := openDB(t)
	f := fixture{db: db, source: addSource(t, db, "git", "app")}
	snap := putSnapshot(t, db, f.source, "c1", map[string]string{path: v1}, v1Syms)
	f.timeoutEv = codeEvidence(t, db, snap, path, 2, 2, path+"#SESSION_TIMEOUT_MIN")
	f.discountEv = codeEvidence(t, db, snap, path, 4, 7, path+"#calcDiscount")
	c := createCard(t, db, "policy", "세션 만료",
		NewClaim{Text: "세션은 30분 후 만료된다(`SESSION_TIMEOUT_MIN`).", EvidenceIDs: []string{f.timeoutEv.ID}},
		NewClaim{Text: "세션 만료 시간은 30분이다.", EvidenceIDs: []string{f.timeoutEv.ID}})
	d := createCard(t, db, "policy", "할인",
		NewClaim{Text: "`calcDiscount` 는 할인 상한을 5만 원으로 둔다.", EvidenceIDs: []string{f.discountEv.ID}},
		NewClaim{Text: "할인 상한은 5만 원이다.", EvidenceIDs: []string{f.discountEv.ID}})
	f.timeoutClaim, f.timeoutDraft = c.Card.Claims[0].ID, c.Card.Claims[1].ID
	f.discountClaim, f.discountNoIdent = d.Card.Claims[0].ID, d.Card.Claims[1].ID
	for _, cl := range []string{f.timeoutClaim, f.discountClaim, f.discountNoIdent} {
		review(t, db, cl, VerdictConfirmed)
	}
	for _, cl := range c.Card.Claims {
		if cl.Grade != evidence.GradeCode {
			t.Fatalf("claim %q grade %s, want code", cl.Text, cl.Grade)
		}
	}
	return f
}

func (f fixture) reanchor(t *testing.T, commit, content string, syms []sym) ReanchorResult {
	t.Helper()
	snap := putSnapshot(t, f.db, f.source, commit, map[string]string{path: content}, syms)
	res, err := ReanchorCode(ctx, f.db, snap)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestReanchorLineShiftKeepsStatus(t *testing.T) {
	f := newFixture(t)
	res := f.reanchor(t, "c2", "import x from 'x'\n\n"+v1, []sym{{path, "SESSION_TIMEOUT_MIN", 4, 4}, {path, "calcDiscount", 6, 9}})
	if res.Moved != 2 || res.NeedsRecheck != 0 || res.Changed != 0 {
		t.Fatalf("result %+v, want 2 moved, no recheck", res)
	}
	ev := getEvidence(t, f.db, f.timeoutEv.ID)
	if ev.State != evidence.StateMoved || ev.Locator.StartLine != 4 || ev.Locator.Commit != "c2" || ev.Anchor.ContentVersion != "c2" {
		t.Errorf("timeout evidence %+v", ev)
	}
	if ev := getEvidence(t, f.db, f.discountEv.ID); ev.Locator.StartLine != 6 || ev.Locator.EndLine != 9 {
		t.Errorf("discount evidence lines %d-%d, want 6-9", ev.Locator.StartLine, ev.Locator.EndLine)
	}
	for _, id := range []string{f.timeoutClaim, f.discountClaim} {
		if c := claim(t, f.db, id); c.Status != Confirmed || c.Grade != evidence.GradeCode {
			t.Errorf("claim %s: %s/%s, want confirmed/code", c.Text, c.Status, c.Grade)
		}
	}
	// The same snapshot again: nothing left to move.
	if res := f.reanchorSame(t); res.Checked != 0 {
		t.Errorf("second run checked %d", res.Checked)
	}
}

func (f fixture) reanchorSame(t *testing.T) ReanchorResult {
	t.Helper()
	var snap string
	if err := f.db.QueryRow(`SELECT id FROM snapshots ORDER BY taken_at DESC LIMIT 1`).Scan(&snap); err != nil {
		t.Fatal(err)
	}
	res, err := ReanchorCode(ctx, f.db, snap)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestReanchorValueChangeNeedsRecheck(t *testing.T) {
	f := newFixture(t)
	res := f.reanchor(t, "c2", strings.Replace(v1, "= 30", "= 60", 1), v1Syms)
	if res.Changed != 1 || res.NeedsRecheck != 1 || res.Reextract != 1 {
		t.Fatalf("result %+v, want 1 changed, 1 recheck, 1 reextract", res)
	}
	c := claim(t, f.db, f.timeoutClaim)
	if c.Status != NeedsRecheck || c.Grade != evidence.GradeInferred {
		t.Errorf("confirmed claim: %s/%s, want needs_recheck/inferred", c.Status, c.Grade)
	}
	evs := events(t, f.db, f.timeoutClaim)
	if len(evs) != 1 || evs[0].reason != ReasonSpanChanged || !strings.HasSuffix(evs[0].before, "@c1") || !strings.HasSuffix(evs[0].after, "@c2") ||
		!strings.Contains(evs[0].diff, "- export const SESSION_TIMEOUT_MIN = 30") || !strings.Contains(evs[0].diff, "+ export const SESSION_TIMEOUT_MIN = 60") {
		t.Errorf("recheck events %+v", evs)
	}
	if d := claim(t, f.db, f.timeoutDraft); d.Status != Unreviewed || len(events(t, f.db, f.timeoutDraft)) != 1 || events(t, f.db, f.timeoutDraft)[0].reason != ReasonReextract {
		t.Errorf("unreviewed claim must stay unreviewed and be marked for re-extraction: %s %+v", d.Status, events(t, f.db, f.timeoutDraft))
	}
	if ev := getEvidence(t, f.db, f.timeoutEv.ID); ev.State != evidence.StateChanged || !strings.Contains(ev.Quote, "60") {
		t.Errorf("evidence %s %q", ev.State, ev.Quote)
	}
	card, err := Get(ctx, f.db, c.CardID)
	if err != nil || card.Status != NeedsRecheck {
		t.Fatalf("card status %s err %v", card.Status, err)
	}
	// Reviewing again resolves the event.
	review(t, f.db, f.timeoutClaim, VerdictRejected)
	var open int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM recheck_events WHERE claim_id = ? AND resolved_at IS NULL`, f.timeoutClaim).Scan(&open); err != nil || open != 0 {
		t.Errorf("open events %d err %v", open, err)
	}
	if c := claim(t, f.db, f.discountClaim); c.Status != Confirmed {
		t.Errorf("untouched claim %s", c.Status)
	}
}

func TestReanchorSymbolDeletedOrphans(t *testing.T) {
	f := newFixture(t)
	res := f.reanchor(t, "c2", "// 세션 설정\nexport const SESSION_TIMEOUT_MIN = 30\n", []sym{{path, "SESSION_TIMEOUT_MIN", 2, 2}})
	if res.Orphaned != 1 || res.ClaimsGone != 2 {
		t.Fatalf("result %+v, want 1 orphaned evidence, 2 orphaned claims", res)
	}
	if ev := getEvidence(t, f.db, f.discountEv.ID); ev.State != evidence.StateOrphaned {
		t.Errorf("evidence state %s", ev.State)
	}
	c := claim(t, f.db, f.discountClaim)
	if c.Status != Orphaned || c.Grade != evidence.GradeUnknown {
		t.Errorf("claim %s/%s, want orphaned/unknown", c.Status, c.Grade)
	}
	if evs := events(t, f.db, f.discountClaim); len(evs) != 1 || evs[0].reason != ReasonOrphaned {
		t.Errorf("events %+v", evs)
	}
	if c := claim(t, f.db, f.timeoutClaim); c.Status != Confirmed {
		t.Errorf("timeout claim %s, want confirmed", c.Status)
	}
	// Orphaned evidence is not looked at again.
	if res := f.reanchor(t, "c3", v1, v1Syms); res.Checked != 1 {
		t.Errorf("next run checked %d, want 1", res.Checked)
	}
}

func TestReanchorRenamedFunctionMoves(t *testing.T) {
	f := newFixture(t)
	renamed := "// 세션 설정\nexport const SESSION_TIMEOUT_MIN = 30\n\n// 할인\n" +
		strings.Replace(v1[strings.Index(v1, "export function"):], "calcDiscount", "computeDiscount", 1)
	res := f.reanchor(t, "c2", renamed, []sym{{path, "SESSION_TIMEOUT_MIN", 2, 2}, {path, "computeDiscount", 5, 8}})
	if res.Moved != 1 || res.Orphaned != 0 || res.Changed != 0 {
		t.Fatalf("result %+v, want the function moved by similarity", res)
	}
	ev := getEvidence(t, f.db, f.discountEv.ID)
	if ev.State != evidence.StateMoved || ev.Locator.StartLine != 5 || ev.Locator.EndLine != 8 || ev.Anchor.SymbolPath != path+"#computeDiscount" {
		t.Errorf("evidence %s %d-%d %s", ev.State, ev.Locator.StartLine, ev.Locator.EndLine, ev.Anchor.SymbolPath)
	}
	if c := claim(t, f.db, f.discountNoIdent); c.Status != Confirmed || c.Grade != evidence.GradeCode {
		t.Errorf("claim without the old name: %s/%s, want confirmed/code", c.Status, c.Grade)
	}
	// The claim naming the old function no longer matches its literals.
	if c := claim(t, f.db, f.discountClaim); c.Status != NeedsRecheck || events(t, f.db, f.discountClaim)[0].reason != ReasonGradeDropped {
		t.Errorf("claim naming calcDiscount: %s %+v", c.Status, events(t, f.db, f.discountClaim))
	}
	// The claim that still holds was re-checked by the machine: one resolved
	// rechecked_auto event (규칙 바뀜's 자동 재확인됨), with the status before it.
	if res.AutoRechecked != 1 || res.NeedsRecheck != 1 {
		t.Errorf("result %+v, want 1 auto-rechecked and 1 needs_recheck", res)
	}
	var reason, from string
	var resolved sql.NullString
	if err := f.db.QueryRow(`SELECT reason, from_status, resolved_at FROM recheck_events WHERE claim_id = ?`, f.discountNoIdent).Scan(&reason, &from, &resolved); err != nil ||
		reason != ReasonRecheckedAuto || from != Confirmed || !resolved.Valid {
		t.Errorf("auto recheck event %s %s %v err %v", reason, from, resolved, err)
	}
}

func TestReanchorRecordsStatusBefore(t *testing.T) {
	f := newFixture(t)
	mustExec(t, f.db, `UPDATE claims SET status = ? WHERE id = ?`, AutoConfirmed, f.timeoutClaim)
	f.reanchor(t, "c2", strings.Replace(v1, "= 30", "= 60", 1), v1Syms)
	var from string
	if err := f.db.QueryRow(`SELECT from_status FROM recheck_events WHERE claim_id = ?`, f.timeoutClaim).Scan(&from); err != nil || from != AutoConfirmed {
		t.Fatalf("from_status %q err %v, want auto_confirmed", from, err)
	}
	if c := claim(t, f.db, f.timeoutClaim); c.Status != NeedsRecheck {
		t.Errorf("auto-confirmed claim %s, want needs_recheck", c.Status)
	}
}

func TestReanchorWithoutSymbolValueChange(t *testing.T) {
	db := openDB(t)
	src := addSource(t, db, "git", "app")
	snap := putSnapshot(t, db, src, "c1", map[string]string{path: v1}, nil)
	ev := codeEvidence(t, db, snap, path, 5, 6, "")
	c := createCard(t, db, "policy", "요율", NewClaim{Text: "요율은 0.3 이다.", EvidenceIDs: []string{ev.ID}})
	review(t, db, c.Card.Claims[0].ID, VerdictConfirmed)
	snap2 := putSnapshot(t, db, src, "c2", map[string]string{path: "\n" + strings.Replace(v1, "0.3", "0.2", 1)}, nil)
	res, err := ReanchorCode(ctx, db, snap2)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed != 1 || res.NeedsRecheck != 1 {
		t.Errorf("result %+v: a similar window with a different value is a change", res)
	}
	if ev := getEvidence(t, db, ev.ID); ev.Locator.StartLine != 6 {
		t.Errorf("evidence line %d, want 6", ev.Locator.StartLine)
	}
}

func TestReanchorDocEvidence(t *testing.T) {
	db := openDB(t)
	src := addSource(t, db, "confluence", "wiki")
	itemID := id.New()
	mustExec(t, db, `INSERT INTO raw_items (id, source_id, kind, external_id, version, title, body, body_hash) VALUES (?, ?, 'page', 'P1', '1', '세션', ?, 'h1')`,
		itemID, src, "로그인 세션은 30분 후 만료됩니다.\n다른 내용")
	ev, err := evidence.ItemQuote(ctx, db, ws, itemID, evidence.KindDocSection, "세션은 30분 후 만료됩니다.")
	if err != nil {
		t.Fatal(err)
	}
	if err := evidence.Save(ctx, db, &ev); err != nil {
		t.Fatal(err)
	}
	c := createCard(t, db, "policy", "세션", NewClaim{Text: "세션은 30분 후 만료된다.", EvidenceIDs: []string{ev.ID}})
	if c.Card.Grade != evidence.GradeDoc {
		t.Fatalf("grade %s, want doc", c.Card.Grade)
	}
	claimID := c.Card.Claims[0].ID
	review(t, db, claimID, VerdictConfirmed)

	// New version, quote still there: stays.
	mustExec(t, db, `UPDATE raw_items SET version = '2', body = ? WHERE id = ?`, "머리말\n로그인 세션은  30분 후 만료됩니다.", itemID)
	if res, err := ReanchorItems(ctx, db, src); err != nil || res.Live != 1 || res.NeedsRecheck != 0 {
		t.Fatalf("version 2: %+v %v", res, err)
	}
	// New version without the quote: needs a recheck.
	mustExec(t, db, `UPDATE raw_items SET version = '3', body = ? WHERE id = ?`, "로그인 세션은 60분 후 만료됩니다.", itemID)
	res, err := ReanchorItems(ctx, db, src)
	if err != nil || res.Changed != 1 || res.NeedsRecheck != 1 {
		t.Fatalf("version 3: %+v %v", res, err)
	}
	if cl := claim(t, db, claimID); cl.Status != NeedsRecheck {
		t.Errorf("claim %s", cl.Status)
	}
	if evs := events(t, db, claimID); len(evs) != 1 || evs[0].reason != ReasonDocChanged || evs[0].after != "item:"+itemID+"@3" {
		t.Errorf("events %+v", evs)
	}
	// Item deleted: orphaned.
	mustExec(t, db, `DELETE FROM raw_items WHERE id = ?`, itemID)
	if res, err := ReanchorItems(ctx, db, src); err != nil || res.Orphaned != 1 || res.ClaimsGone != 1 {
		t.Fatalf("deleted: %+v %v", res, err)
	}
}

func TestLineDiff(t *testing.T) {
	got := LineDiff("a\nb\nc", "a\nB\nc\nd")
	want := "  a\n- b\n+ B\n  c\n+ d"
	if got != want {
		t.Errorf("diff\n%s\nwant\n%s", got, want)
	}
}

func TestUndoRecheckVerdict(t *testing.T) {
	f := newFixture(t)
	f.reanchor(t, "c2", strings.Replace(v1, "= 30", "= 60", 1), v1Syms)
	// confirmed → needs_recheck by re-anchoring: the old verdict cannot be undone any more.
	if _, err := Review(ctx, f.db, f.timeoutClaim, VerdictUndo, ""); !errors.Is(err, ErrNoUndo) {
		t.Fatalf("undo after re-anchoring: %v", err)
	}
	open := func() int {
		t.Helper()
		var n int
		if err := f.db.QueryRow(`SELECT COUNT(*) FROM recheck_events WHERE claim_id = ? AND resolved_at IS NULL`, f.timeoutClaim).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	review(t, f.db, f.timeoutClaim, VerdictConfirmed)
	if open() != 0 {
		t.Fatal("confirming must resolve the recheck event")
	}
	c := review(t, f.db, f.timeoutClaim, VerdictUndo)
	if c.Status != NeedsRecheck || open() != 1 {
		t.Errorf("undo of a recheck verdict: %s, %d open events; want needs_recheck and the event reopened", c.Status, open())
	}
}
