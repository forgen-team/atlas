package terms

import (
	"context"
	"slices"
	"testing"
)

// TestLoadCandidateCardIsGloss: a term card the extractor proposed from
// co-occurrence alone (용어 후보: 부도 ↔ appointments, unreviewed) is a guess
// like a document gloss, not a curated word: its concept comes from a gloss,
// not a card. A confirmed card (or one a person wrote) stays a card.
func TestLoadCandidateCardIsGloss(t *testing.T) {
	db := romanFixture(t, map[string]string{"src/a.ts": "export const a = 1\n"}, 0)
	for _, c := range []struct{ id, title, body, status, origin string }{
		{"C1", "용어 후보: 부도 ↔ appointments", `{"cooccurrence":28,"term":{"label":"부도","codeIdentifiers":["appointments"]}}`, "unreviewed", "extracted"},
		{"C2", "용어 후보: 수금 ↔ payment", `{"cooccurrence":40,"term":{"label":"수금","codeIdentifiers":["payment"]}}`, "confirmed", "extracted"},
		{"C3", "도장", `{"label":"도장","codeIdentifiers":["decoction"]}`, "unreviewed", "human"},
		{"C4", "용어 후보: 베드 ↔ rooms", `{"cooccurrence":30,"term":{"label":"베드","codeIdentifiers":["rooms"]}}`, "unreviewed", "extracted"},
	} {
		if _, err := db.Exec(`INSERT INTO cards (id, workspace_id, kind, title, body_json, grade, status, origin, snapshot_group, created_at, updated_at)
			VALUES (?, 'W', 'term', ?, ?, 'inferred', ?, ?, 'N', '2026-01-02', '2026-01-02')`, c.id, c.title, c.body, c.status, c.origin); err != nil {
			t.Fatal(err)
		}
	}
	x, err := Load(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"부도": FromGloss, "수금": FromCard, "도장": FromCard, "베드": FromDict}
	for _, c := range x.Concepts("부도 수금 도장 베드") {
		if c.Key == "부도" && !slices.Contains(c.Terms, "appointments") || c.Key == "베드" && !slices.Contains(c.Terms, "rooms") {
			t.Errorf("%s: a guessed card still gives its code names: %v", c.Key, c.Terms)
		}
		w, ok := want[c.Key]
		if !ok {
			continue
		}
		delete(want, c.Key)
		if !slices.Contains(c.From, w) || w == FromGloss && slices.Contains(c.From, FromCard) {
			t.Errorf("%s: From %v, want %s", c.Key, c.From, w)
		}
	}
	if len(want) > 0 {
		t.Errorf("concepts missing: %v", want)
	}
}

// TestConceptsVerbOfUnknownNoun: an unknown noun used as a verb (차감돼,
// 차감되면, 발행하면) is the noun; a known one already was (저장돼 → 저장);
// a plain verb keeps its form (생기고), a one-rune stem is not cut.
func TestConceptsVerbOfUnknownNoun(t *testing.T) {
	x := New(nil, nil)
	got := map[string]bool{}
	for _, c := range x.Concepts("수리 볼 때마다 어떻게 차감돼? 차감되면 영수증 발행하면 생기고 변한") {
		got[c.Key] = true
	}
	for _, w := range []string{"차감", "발행", "생기고", "변한"} {
		if !got[w] {
			t.Errorf("missing %s in %v", w, got)
		}
	}
	for _, w := range []string{"차감돼", "차감되면", "발행하면"} {
		if got[w] {
			t.Errorf("%s kept its verb ending: %v", w, got)
		}
	}
}
