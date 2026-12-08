package ask

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
)

// A made-up checkout app whose README and CI settings share the question's
// everyday words ("work", "order", "payment") with the code.
var checkoutFiles = fstest.MapFS{
	"src/checkout/pay-order.ts": {Data: []byte(`import { chargeCard } from './card'

export async function payOrder(orderId: string, card: Card) {
  const payment = await chargeCard(card)
  if (payment.declined) {
    throw new PaymentDeclinedError(orderId)
  }
  return payment
}
`)},
	"src/checkout/minimum.ts": {Data: []byte(`export const orderRules = {
  minPaymentAmount: 100,
}

export function createOrder(existingOrder: string[], amount: number) {
  if (existingOrder.length > 0) {
    throw new Error('order exists')
  }
  if (amount < orderRules.minPaymentAmount) {
    throw new Error('payment amount too small')
  }
}
`)},
	"README.md": {Data: []byte(`# checkout

How the order payment flow works: a customer pays an order with a card.
If the card is declined the order stays open. This sample works offline.
`)},
	".github/workflows/ci.yml": {Data: []byte(`name: order payment checks
on: [push]
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      # works for the order and payment card tests
      - run: npm test
`)},
}

// The README and the CI file match "how does order payment work … card
// declined" only through everyday words; the pack leaves them out and keeps
// the code. Asked about the CI itself, the CI file stays.
func TestPackLeavesOutProseAndCI(t *testing.T) {
	d, _ := repoWorkspace(t, checkoutFiles)
	paths := func(q string) []string {
		p, err := BuildPack(ctx, d, ws, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, it := range p.Items {
			out = append(out, it.Evidence.Locator.Path)
		}
		return out
	}
	got := paths("How does order payment work and what happens when the card is declined?")
	joined := strings.Join(got, " ")
	if strings.Contains(joined, "README.md") || strings.Contains(joined, ".github/") {
		t.Errorf("prose or CI settings in the pack: %v", got)
	}
	if !strings.Contains(joined, "src/checkout/pay-order.ts") {
		t.Errorf("the code is missing: %v", got)
	}
	if ci := paths("Which CI workflow checks order payment?"); !strings.Contains(strings.Join(ci, " "), ".github/workflows/ci.yml") {
		t.Errorf("asked about CI, the workflow is missing: %v", ci)
	}
}

// A card whose title and claim share only one word with the question is not
// offered even when its quoted code holds the other words; a card about the
// question is.
func TestCardsMatchedOnlyByTheirCodeAreLeftOut(t *testing.T) {
	d, snap := repoWorkspace(t, checkoutFiles)
	span := func(start, end int) string {
		ev, err := evidence.CodeSpan(ctx, d, ws, snap, "src/checkout/minimum.ts", start, end, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := evidence.Save(ctx, d, &ev); err != nil {
			t.Fatal(err)
		}
		return ev.ID
	}
	for _, c := range []cards.NewCard{
		{WorkspaceID: ws, Kind: "policy", Title: "createOrder: existingOrder.length > 0 → denied", Origin: "human",
			Claims: []cards.NewClaim{{Text: "When `existingOrder.length > 0`, denies: 'order exists'", EvidenceIDs: []string{span(5, 11)}}}},
		{WorkspaceID: ws, Kind: "policy", Title: "createOrder: payment amount below the minimum → denied", Origin: "human",
			Claims: []cards.NewClaim{{Text: "An order whose payment amount is under `minPaymentAmount` is denied.", EvidenceIDs: []string{span(9, 11)}}}},
	} {
		if _, err := cards.Create(ctx, d, c); err != nil {
			t.Fatal(err)
		}
	}
	s := searcher{db: d, ws: ws, concepts: Concepts("What if I change the minimum payment amount of an order?", nil)}
	list, err := s.cards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, it := range list {
		titles = append(titles, it.CardTitle)
	}
	joined := strings.Join(titles, " | ")
	if strings.Contains(joined, "existingOrder.length") {
		t.Errorf("a card matched only by its code is offered: %v", titles)
	}
	if !strings.Contains(joined, "below the minimum") {
		t.Errorf("the card about the question is missing: %v", titles)
	}
}
