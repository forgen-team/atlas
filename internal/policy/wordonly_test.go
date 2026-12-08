package policy

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
)

// A document line that shares the rule's Korean word but none of its code
// or value (실데이터: PR 의 '카테고리 `3300`' vs MEMO_PIN_LIMIT = 3) is not a
// conflict: no value claim, no conflict flag, kept in docs.wordOnly only.
func TestWordOnlyDocLineIsNoConflict(t *testing.T) {
	db := openDB(t)
	app := addSource(t, db, "app")
	putSnapshot(t, db, app, "c1", map[string]string{"src/memo/pin.ts": "// 카테고리 고정 상한\nexport const MEMO_PIN_LIMIT = 3\n"},
		[]sym{{"src/memo/pin.ts", "MEMO_PIN_LIMIT", 2, 2}})
	specs := addSource(t, db, "specs")
	putSnapshot(t, db, specs, "d1", map[string]string{"docs/fees.md": "# 포장비\n분류 대상(카테고리 `3300`·`290` 접두)이 작성요령과 맞는지 본다\n"}, nil)
	res := run(t, db)
	pin := candidateBy(t, db, "#MEMO_PIN_LIMIT")
	if len(pin.Docs.Conflicts) != 0 || len(pin.Docs.WordOnly) != 1 || pin.Docs.WordOnly[0].Probe != "카테고리" {
		t.Fatalf("word-only line should not conflict: %+v", pin.Docs)
	}
	if res.Docs.Conflicts != 0 || res.Docs.WordOnly != 1 {
		t.Errorf("run docs %+v", res.Docs)
	}
	c := card(t, db, pin.CardID)
	if c.Conflict {
		t.Errorf("card should not be a conflict: %+v", c.Claims)
	}
	for _, cl := range c.Claims {
		if strings.Contains(cl.Text, "관련 값") {
			t.Errorf("no value claim for a word-only line: %q", cl.Text)
		}
	}
}

func saveEv(t *testing.T, db *sql.DB, kind, quote string) string {
	t.Helper()
	ev := evidence.Evidence{WorkspaceID: ws, Kind: kind, Quote: quote, Locator: evidence.Locator{Repo: "app", Path: "src/memo/pin.ts", StartLine: 2, EndLine: 2},
		Anchor: evidence.Anchor{ContentVersion: "1"}}
	if err := evidence.Save(ctx, db, &ev); err != nil {
		t.Fatal(err)
	}
	return ev.ID
}

// Cards an earlier run made with a word-only value claim lose that claim on
// the next run (untouched cards only); a card a person judged stays as it is.
func TestRunDropsEarlierWordOnlyClaims(t *testing.T) {
	db := openDB(t)
	mk := func() cards.Card {
		code := saveEv(t, db, evidence.KindCodeSpan, "export const MEMO_PIN_LIMIT = 3")
		pr := saveEv(t, db, evidence.KindPR, "분류 대상(카테고리 `3300`·`290`·`930` 접두)이 맞는지 봐 주세요.")
		c, err := cards.Create(ctx, db, cards.NewCard{WorkspaceID: ws, Kind: "policy", Title: "pinToRelease: pinned.length < MEMO_PIN_LIMIT → 반환", Origin: "extracted",
			Claims: []cards.NewClaim{{Text: "`MEMO_PIN_LIMIT` 는 3 이다", EvidenceIDs: []string{code}},
				{Text: "'카테고리' 관련 값: `MEMO_PIN_LIMIT` 의 3", EvidenceIDs: []string{code, pr}}}})
		if err != nil {
			t.Fatal(err)
		}
		// A word-only line is not a conflict (evidence.GradeClaim); the claim still goes.
		if c.Card.Conflict {
			t.Fatalf("a word-only line must not make a conflict: %+v", c.Card)
		}
		return c.Card
	}
	plain, judged := mk(), mk()
	if _, err := cards.Review(ctx, db, judged.Claims[0].ID, cards.Confirmed, ""); err != nil {
		t.Fatal(err)
	}
	res := run(t, db)
	if res.Cards.WordOnly != 1 {
		t.Errorf("dropped %d word-only claims, want 1", res.Cards.WordOnly)
	}
	if c := card(t, db, plain.ID); c.Conflict || len(c.Claims) != 1 || strings.Contains(c.Claims[0].Text, "관련 값") {
		t.Errorf("untouched card should lose the word-only claim: conflict %v claims %+v", c.Conflict, c.Claims)
	}
	if c := card(t, db, judged.ID); len(c.Claims) != 2 {
		t.Errorf("a judged card stays: claims %d", len(c.Claims))
	}
}
