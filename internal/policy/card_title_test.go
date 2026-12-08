package policy

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/outlang"
)

// boundSigs: the same Min(1) on two request classes (one rule, one card on
// both pages) and a bound of a third class alone.
func boundSigs() []Signal {
	field := func(path, class, name, value string) Signal {
		s := sig(SigSchema, path, path+"#"+class, name)
		s.Value, s.Parts = value, []string{value}
		return s
	}
	return []Signal{
		field("src/orders/order.dto.ts", "CreateOrderDto", "quantity", "Min(1)"),
		field("src/shipments/shipment.dto.ts", "CreateShipmentDto", "quantity", "Min(1)"),
		field("src/payments/payment.dto.ts", "CreatePaymentDto", "amount", "Min(100)"),
	}
}

// A rule written in several classes is titled by the rule, not by one of
// them: the card shows on every class's page, so "CreateOrderDto: …" would
// sit on the shipment page. A rule of one class keeps its name.
func TestRuleOfSeveralPlacesNamesNoOne(t *testing.T) {
	for _, l := range []outlang.Lang{outlang.EN, outlang.KO} {
		var shared, alone *Candidate
		for _, c := range groupSignals(boundSigs(), l) {
			switch len(c.Signals) {
			case 2:
				shared = c
			case 1:
				alone = c
			}
		}
		if shared == nil || alone == nil {
			t.Fatalf("%s: want one shared and one single candidate", l)
		}
		for _, title := range []string{shared.Title, PlainEn(shared), PlainKo(shared)} {
			for _, other := range []string{"CreateOrderDto", "CreateShipmentDto", "order request", "shipment request", "order 생성", "shipment 생성"} {
				if strings.Contains(title, other) {
					t.Errorf("%s: %q names one of the places (%s)", l, title, other)
				}
			}
		}
		if !strings.Contains(shared.Title, "quantity") || !strings.Contains(shared.Title, "Min(1)") {
			t.Errorf("%s: the title states the rule: %q", l, shared.Title)
		}
		if !strings.HasPrefix(alone.Title, "CreatePaymentDto: ") {
			t.Errorf("%s: a rule of one class keeps its name: %q", l, alone.Title)
		}
		if s := PlainEn(alone); !strings.HasPrefix(s, "Create payment request: ") {
			t.Errorf("%s: a rule of one class keeps its subject: %q", l, s)
		}
	}
}

// A card an earlier run titled after one place takes the rule's title on the
// next run (untouched extracted cards only); a card a person renamed stays.
func TestRetitleCardOfSeveralPlaces(t *testing.T) {
	db := openDB(t)
	var shared *Candidate
	for _, c := range groupSignals(boundSigs(), outlang.EN) {
		if len(c.Signals) == 2 {
			shared = c
		}
	}
	mk := func(title string) string {
		c, err := cards.Create(ctx, db, cards.NewCard{WorkspaceID: ws, Kind: "policy", Title: title, Origin: "extracted"})
		if err != nil {
			t.Fatal(err)
		}
		return c.Card.ID
	}
	earlier, renamed := mk("CreateOrderDto: quantity validates Min(1)"), mk("Order quantity floor")
	other := *shared
	shared.CardID, other.CardID = earlier, renamed
	if err := retitleCards(ctx, db, []*Candidate{shared, &other}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{earlier: shared.Title, renamed: "Order quantity floor"} {
		c, err := cards.Get(ctx, db, id)
		if err != nil {
			t.Fatal(err)
		}
		if c.Title != want || strings.Contains(c.Title, "CreateOrderDto") {
			t.Errorf("card title %q, want %q (no one place's name)", c.Title, want)
		}
	}
}
