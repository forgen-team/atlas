package cards

import (
	"errors"
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
)

// 고쳐서 승인: the sentence changes (search, regrade), the original stays in
// claim_edits, undo puts it back; text with another verdict is refused.
func TestReviewFixedAndUndo(t *testing.T) {
	db := openDB(t)
	human := evidence.Evidence{WorkspaceID: ws, Kind: evidence.KindHuman, Quote: "상한액은 5만 원", Anchor: evidence.Anchor{ContentVersion: "d"}}
	if err := evidence.Save(ctx, db, &human); err != nil {
		t.Fatal(err)
	}
	card := createCard(t, db, "policy", "상한", NewClaim{Text: "상한액 이상이면 청구한다.", EvidenceIDs: []string{human.ID}}).Card
	cl := card.Claims[0].ID

	if _, err := ReviewFixed(ctx, db, cl, VerdictRejected, "", "다른 문장"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("text with rejected: %v", err)
	}
	c, err := ReviewFixed(ctx, db, cl, VerdictConfirmed, "", "  상한액 이상이면 초과분은 청구하지 않아요.  ")
	if err != nil {
		t.Fatal(err)
	}
	if c.Text != "상한액 이상이면 초과분은 청구하지 않아요." || c.OriginalText != "상한액 이상이면 청구한다." || c.Status != Confirmed || !c.Undoable {
		t.Fatalf("fixed claim %+v", c)
	}
	if got := searchTitles(t, db, "초과분"); len(got) != 1 {
		t.Errorf("search for the fixed sentence: %v", got)
	}
	edits, err := ClaimEdits(ctx, db, cl)
	if err != nil || len(edits) != 1 || edits[0].Before != "상한액 이상이면 청구한다." || edits[0].UndoneAt != "" {
		t.Fatalf("edits %+v %v", edits, err)
	}

	c = review(t, db, cl, VerdictUndo)
	if c.Text != "상한액 이상이면 청구한다." || c.OriginalText != "" || c.Status != Unreviewed {
		t.Fatalf("after undo %+v", c)
	}
	if got := searchTitles(t, db, "초과분"); len(got) != 0 {
		t.Errorf("fixed sentence still indexed: %v", got)
	}
	if edits, _ = ClaimEdits(ctx, db, cl); len(edits) != 1 || edits[0].UndoneAt == "" {
		t.Fatalf("edit not marked undone: %+v", edits)
	}

	// Same sentence → a plain confirm, no edit row.
	if c, err = ReviewFixed(ctx, db, cl, VerdictConfirmed, "", "상한액 이상이면 청구한다."); err != nil || c.OriginalText != "" {
		t.Fatalf("same text: %+v %v", c, err)
	}
	if edits, _ = ClaimEdits(ctx, db, cl); len(edits) != 1 {
		t.Fatalf("same text made an edit: %+v", edits)
	}
}

func searchTitles(t *testing.T, db evidence.DB, q string) []string {
	t.Helper()
	list, err := List(ctx, db, Filter{Q: q})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range list {
		out = append(out, c.Title)
	}
	return out
}
