package eval

import (
	"testing"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/evidence"
)

// A sentence naming the cited issue's key passes the re-check, as it passed
// the answer-time verifier (which searches the quote plus the locator's
// issue key / PR number). Seen in a real run: 21 of 324 citations failed
// only because "PM-11955" was not in the quoted body.
func TestCheckClaimUsesTheVerifierSearchText(t *testing.T) {
	db := draftDB(t)
	addRaw(t, db, raw{id: "i9", src: "jira", kind: "issue", ext: "PAY-9", title: "환불", body: "환불은 7일 안에만 된다.", updated: "2026-10-01"})
	ev := evidence.Evidence{Kind: "issue", Quote: "환불은 7일 안에만 된다.",
		Locator: evidence.Locator{IssueKey: "PAY-9", ItemID: "i9"}}
	items := []ask.Item{{Ref: "E1", Evidence: ev}}

	got, err := checkClaim(ctx, db, "PAY-9 에 따르면 환불은 7일 안에만 된다.", items)
	if err != nil || len(got) != 1 || !got[0] {
		t.Fatalf("issue key in the sentence: %v %v", got, err)
	}
	got, err = checkClaim(ctx, db, "PAY-10 에 따르면 환불은 7일 안에만 된다.", items)
	if err != nil || got[0] {
		t.Fatalf("a key the evidence does not name must still fail: %v %v", got, err)
	}
}
