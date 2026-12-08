package narrate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/llm"
)

// l2Fake is a policy answer with one good sentence per fabrication kind.
const l2Fake = `{"target":"T1","title":"할인 금액 계산 규칙","claims":[
 {"text":"총액이 15000 미만이면 1500 원을 낸다.","evidenceIds":["E1"]},
 {"text":"총액이 15000 미만이면 정액 1500 이다.","evidenceIds":["E7"]},
 {"text":"총액이 20000 미만이면 1500 원을 낸다.","evidenceIds":["E1"]},
 {"text":"` + "`calcRebate`" + ` 가 할인 금액을 계산한다.","evidenceIds":["E1"]},
 {"text":"` + "`DISCOUNT_RATE`" + ` 는 0.3 이다.","evidenceIds":["E2"]},
 {"text":"PR #77 에서 정률이 정해졌다.","evidenceIds":["E1"]},
 {"text":"` + "`calcDiscount`" + ` 는 ` + "`DISCOUNT_RATE`" + ` 를 곱한다 (E1).","evidenceIds":["E1"]}],
 "unknowns":[{"question":"정률을 바꾼 이유는?","why":"근거에 이유가 없음"}]}`

func narratedTexts(t *testing.T, card cards.Card, extracted int) []string {
	t.Helper()
	var out []string
	for _, c := range card.Claims[extracted:] {
		out = append(out, c.Text)
	}
	return out
}

// S15: a fake output with a wrong evidence id, a number, an identifier and a
// PR number that are not in the evidence, and lines past the end of the file
// keeps only the verified sentences; the rest become nothing or questions.
func TestL2FiltersFabrications(t *testing.T) {
	db := openDB(t)
	cardID, _, _ := seed(t, db)
	f := newFake(t, func(int, string, string) string { return items(l2Fake) })
	c := client(t, db, f, nil)
	res := runPoints(t, db, c, llm.L2)
	pr := res.Points[0]
	if pr.Done != 1 || pr.Kept != 2 || pr.Dropped != 5 || pr.Unknowns != 3 || pr.Calls != 1 || f.count() != 1 {
		t.Fatalf("result %+v hits %d", pr, f.count())
	}
	card, err := cards.Get(ctx, db, cardID)
	if err != nil {
		t.Fatal(err)
	}
	got := narratedTexts(t, card, 2)
	want := []string{"총액이 15000 미만이면 1500 원을 낸다.", "`calcDiscount` 는 `DISCOUNT_RATE` 를 곱한다."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("narrated claims %q", got)
	}
	if card.Title != "할인 금액 계산 규칙" || card.Origin != "extracted" || card.Claims[2].Grade != evidence.GradeCode {
		t.Fatalf("card %q origin %s grade %s", card.Title, card.Origin, card.Claims[2].Grade)
	}
	var body struct{ Narrated map[string]string }
	if err := json.Unmarshal(card.Body, &body); err != nil || body.Narrated["originalTitle"] != "calcDiscount: total < 15000" {
		t.Fatalf("body %s", card.Body)
	}
	// E7 (no such id) and E2 (lines out of range) → questions, plus the model's own.
	if n := count(t, db, `SELECT COUNT(*) FROM cards WHERE kind = 'question' AND origin = 'narrated'`); n != 3 {
		t.Fatalf("question cards %d", n)
	}
	var log string
	if err := db.QueryRow(`SELECT verify_log_json FROM llm_outputs`).Scan(&log); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`"reason":"literal_missing"`, `"reason":"line_range"`, `"reason":"unknown_id"`, `"missing":["77"]`, `"target":"` + cardID} {
		if !strings.Contains(log, s) {
			t.Errorf("verify log lacks %s: %s", s, log)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM egress_log`); n != 1 {
		t.Fatalf("egress_log %d", n)
	}
}

// The same input with the same model is not sent again; a narrated claim
// deleted from the card is put back from the stored result without a call.
func TestIdempotentAndReapply(t *testing.T) {
	db := openDB(t)
	cardID, _, _ := seed(t, db)
	f := newFake(t, func(int, string, string) string { return items(l2Fake) })
	c := client(t, db, f, nil)
	runPoints(t, db, c, llm.L2)
	res := runPoints(t, db, c, llm.L2)
	if f.count() != 1 || res.Points[0].Skipped != 1 || res.Points[0].Calls != 0 {
		t.Fatalf("second run: hits %d %+v", f.count(), res.Points[0])
	}
	card, _ := cards.Get(ctx, db, cardID)
	if err := cards.DeleteClaim(ctx, db, card.Claims[3].ID); err != nil {
		t.Fatal(err)
	}
	res = runPoints(t, db, c, llm.L2)
	card, _ = cards.Get(ctx, db, cardID)
	if f.count() != 1 || res.Points[0].Reapplied != 1 || len(card.Claims) != 4 {
		t.Fatalf("reapply: hits %d %+v claims %d", f.count(), res.Points[0], len(card.Claims))
	}
}

// A changed input (here: the model) narrates again, and reviewed claims keep
// their state: a confirmed narrated sentence stays, an unreviewed one that is
// no longer produced goes, extracted claims are untouched.
func TestKeepsReviewState(t *testing.T) {
	db := openDB(t)
	cardID, _, _ := seed(t, db)
	second := `{"target":"T1","title":"할인 금액 계산 규칙","claims":[
	 {"text":"총액이 15000 미만이면 1500 원을 낸다.","evidenceIds":["E1"]},
	 {"text":"` + "`calcDiscount`" + ` 는 반올림한다.","evidenceIds":["E1"]}]}`
	f := newFake(t, func(n int, _, _ string) string {
		if n == 1 {
			return items(l2Fake)
		}
		return items(second)
	})
	c := client(t, db, f, nil)
	runPoints(t, db, c, llm.L2)
	card, _ := cards.Get(ctx, db, cardID)
	confirmed, extracted, dropped := card.Claims[2], card.Claims[0], card.Claims[3]
	for _, id := range []string{confirmed.ID, extracted.ID} {
		if _, err := cards.Review(ctx, db, id, cards.VerdictConfirmed, ""); err != nil {
			t.Fatal(err)
		}
	}
	c = client(t, db, f, func(s *egress.Settings) {
		s.Points[llm.L2] = egress.PointSetting{Enabled: true, Model: "claude-sonnet-5-5-test"}
	})
	runPoints(t, db, c, llm.L2)
	if f.count() != 2 {
		t.Fatalf("hits %d", f.count())
	}
	card, _ = cards.Get(ctx, db, cardID)
	byID := map[string]cards.Claim{}
	for _, cl := range card.Claims {
		byID[cl.ID] = cl
	}
	if cl, ok := byID[confirmed.ID]; !ok || cl.Status != cards.Confirmed {
		t.Fatalf("confirmed narrated claim lost: %+v", cl)
	}
	if cl := byID[extracted.ID]; cl.Status != cards.Confirmed {
		t.Fatalf("extracted claim state %s", cl.Status)
	}
	if _, ok := byID[dropped.ID]; ok {
		t.Fatal("stale unreviewed narrated claim kept")
	}
	if len(card.Claims) != 4 || card.Claims[3].Text != "`calcDiscount` 는 반올림한다." {
		t.Fatalf("claims %q", narratedTexts(t, card, 0))
	}
}

// A sentence a person fixed (고쳐서 승인) survives narrating again: the
// model producing the original sentence again matches the fixed claim, so
// the fix stays and no copy of the original is added.
func TestKeepsFixedSentence(t *testing.T) {
	db := openDB(t)
	cardID, _, _ := seed(t, db)
	const original = "총액이 15000 미만이면 1500 원을 낸다."
	second := `{"target":"T1","title":"할인 금액 계산 규칙","claims":[{"text":"` + original + `","evidenceIds":["E1"]}]}`
	f := newFake(t, func(n int, _, _ string) string {
		if n == 1 {
			return items(l2Fake)
		}
		return items(second)
	})
	runPoints(t, db, client(t, db, f, nil), llm.L2)
	card, _ := cards.Get(ctx, db, cardID)
	var target cards.Claim
	for _, cl := range card.Claims {
		if cl.Text == original {
			target = cl
		}
	}
	const fixed = "총액이 15000 미만이면 1500 원을 낸다(정액)."
	if _, err := cards.ReviewFixed(ctx, db, target.ID, cards.VerdictConfirmed, "", fixed); err != nil {
		t.Fatal(err)
	}
	c := client(t, db, f, func(s *egress.Settings) {
		s.Points[llm.L2] = egress.PointSetting{Enabled: true, Model: "claude-sonnet-5-5-test"}
	})
	runPoints(t, db, c, llm.L2)
	if f.count() != 2 {
		t.Fatalf("hits %d", f.count())
	}
	card, _ = cards.Get(ctx, db, cardID)
	var kept bool
	for _, cl := range card.Claims {
		if cl.Text == original {
			t.Fatalf("original sentence came back as claim %s", cl.ID)
		}
		if cl.ID == target.ID {
			kept = cl.Text == fixed && cl.Status == cards.Confirmed && cl.OriginalText == original
		}
	}
	if !kept {
		t.Fatalf("fixed claim lost: %q", narratedTexts(t, card, 0))
	}
}

// An answer that breaks the schema is asked again once; twice broken fails
// only that target (stored as failed), the run goes on.
func TestSchemaRetry(t *testing.T) {
	db := openDB(t)
	seed(t, db)
	f := newFake(t, func(n int, _, user string) string {
		if n == 1 {
			if strings.Contains(user, "did not match the schema") {
				t.Error("first request already carries the retry note")
			}
			return "죄송합니다, JSON 이 아닙니다"
		}
		if !strings.Contains(user, "did not match the schema") {
			t.Error("retry lacks the note")
		}
		return items(l2Fake)
	})
	c := client(t, db, f, nil)
	if res := runPoints(t, db, c, llm.L2); f.count() != 2 || res.Points[0].Done != 1 || res.Points[0].Calls != 2 {
		t.Fatalf("retry: hits %d %+v", f.count(), res.Points[0])
	}

	db2 := openDB(t)
	seed(t, db2)
	bad := newFake(t, func(int, string, string) string { return `{"items":[{"target":"T9"}]}` })
	res := runPoints(t, db2, client(t, db2, bad, nil), llm.L2)
	if bad.count() != 2 || res.Points[0].Failed != 1 || res.Points[0].Done != 0 {
		t.Fatalf("broken twice: hits %d %+v", bad.count(), res.Points[0])
	}
	if n := count(t, db2, `SELECT COUNT(*) FROM narrate_outputs WHERE state = 'failed' AND error LIKE '%missing%'`); n != 1 {
		t.Fatalf("failed rows %d", n)
	}
}

// Provider none (the default) sends nothing.
func TestDisabledSendsNothing(t *testing.T) {
	db := openDB(t)
	seed(t, db)
	res, err := Run(ctx, db, &egress.Client{DB: db}, ws, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range res.Points {
		if !p.Disabled || p.Calls != 0 {
			t.Fatalf("%+v", p)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM llm_calls`); n != 0 {
		t.Fatalf("calls %d", n)
	}
}

func TestParsePoints(t *testing.T) {
	if ps, err := ParsePoints([]string{"l4", "L2"}); err != nil || len(ps) != 2 || ps[0] != llm.L2 {
		t.Fatalf("%v %v", ps, err)
	}
	if _, err := ParsePoints([]string{"L6"}); err == nil {
		t.Fatal("L6 is not narrated")
	}
}
