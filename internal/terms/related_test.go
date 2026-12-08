package terms

import (
	"slices"
	"testing"
)

// ⌘K finds a feature by the words a question is bridged with (oss-r7 N14·N18):
// Korean words for its English words, and the dictionary's other English
// words of what it is about — never a verb, which every feature does.
func TestRelated(t *testing.T) {
	got := New(nil, nil).Related([]string{"payments", "order"}, []string{"Register", "Shipping"})
	for _, want := range []string{"결제", "billing", "checkout", "주문", "회원가입", "가입", "배송"} {
		if !slices.Contains(got, want) {
			t.Errorf("Related misses %q: %v", want, got)
		}
	}
	for _, not := range []string{"create", "sort", "payments", "delivery"} {
		if slices.Contains(got, not) {
			t.Errorf("Related has %q (a verb, a given word or an English word of a non-subject): %v", not, got)
		}
	}
	cards := New(map[string][]string{"출고": {"shipment"}}, nil)
	if got := cards.Related(nil, []string{"Shipments"}); !slices.Contains(got, "출고") {
		t.Errorf("term card word: %v", got)
	}
	if !cards.Knows("shipments") || New(nil, nil).Knows("drawer") {
		t.Error("Knows: a card's or the dictionary's word (or its plural) only")
	}
}
