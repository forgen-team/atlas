package flow

import "testing"

func TestOrderGroup(t *testing.T) {
	tb := func(name string, write bool) FeatureTable { return FeatureTable{Name: name, Write: write} }
	byID := map[string]Feature{
		"order":  {ID: "order", Tables: []FeatureTable{tb("주문", true)}},
		"pay":    {ID: "pay", Tables: []FeatureTable{tb("주문", false), tb("결제", true)}},
		"notice": {ID: "notice", Tables: []FeatureTable{tb("공지", true)}},
		"refund": {ID: "refund", Tables: []FeatureTable{tb("결제", false)}},
	}
	// the work order stays; unknown and repeated ids drop out
	got := OrderGroup([]string{"order", "pay", "notice", "refund", "gone", "pay"}, byID)
	want := []GroupStep{
		{ID: "order"}, // hands 주문 on to pay
		{ID: "pay", After: "order", Table: "주문"},
		{ID: "notice", Weak: true},
		{ID: "refund", After: "pay", Table: "결제"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("step %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// A step that only reads what a later step writes has no evidence for its place.
func TestOrderGroupBackwardsIsWeak(t *testing.T) {
	tb := func(name string, write bool) FeatureTable { return FeatureTable{Name: name, Write: write} }
	byID := map[string]Feature{
		"pay":   {ID: "pay", Tables: []FeatureTable{tb("주문", false)}},
		"order": {ID: "order", Tables: []FeatureTable{tb("주문", true)}},
	}
	got := OrderGroup([]string{"pay", "order"}, byID)
	if !got[0].Weak || !got[1].Weak {
		t.Fatalf("got %+v", got)
	}
}
