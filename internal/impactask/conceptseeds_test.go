package impactask

import (
	"fmt"
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/terms"
)

// codeTerms keep the ASCII terms of a concept long enough to name code,
// normalized; Korean words and short terms are left out.
func TestCodeTerms(t *testing.T) {
	got := codeTerms(terms.Concept{Key: "거절", Terms: []string{"AE_DECLINE_X", "decline", "sms", "거절"}})
	if want := []string{"aedeclinex", "decline"}; !slices.Equal(got, want) {
		t.Errorf("codeTerms = %v, want %v", got, want)
	}
	if got := codeTerms(terms.Concept{Key: "보낼", Terms: []string{"보낼"}}); len(got) != 0 {
		t.Errorf("a concept with no code terms gave %v", got)
	}
}

// uncovered leaves out concepts without code terms and the concepts a
// column target stands for (by key or by a code term).
func TestUncovered(t *testing.T) {
	concepts := []terms.Concept{
		{Key: "주문", Terms: []string{"order", "주문"}},
		{Key: "고객", Terms: []string{"customer", "고객"}},
		{Key: "거절", Terms: []string{"decline", "거절"}},
		{Key: "통화", Terms: []string{"currency"}},
		{Key: "보낼", Terms: []string{"보낼"}},
	}
	targets := []Target{
		{Key: impact.ColumnTarget("", "고객")},
		{Key: impact.ColumnTarget("payments", "currency_code")},
		{Key: "shop:src/order/routes.ts#orderRoute"},
	}
	got := uncovered(concepts, targets)
	var keys []string
	for k := range got {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"거절", "주문"}; !slices.Equal(keys, want) {
		t.Errorf("uncovered = %v, want %v", keys, want)
	}
}

// ownName drops the file and a method's class.
func TestOwnName(t *testing.T) {
	for in, want := range map[string]string{
		"src/a.ts#DeclineService.checkNumbers": "checkNumbers",
		"src/a.ts#findDeclines":                "findDeclines",
	} {
		if got := ownName(in); got != want {
			t.Errorf("ownName(%q) = %q, want %q", in, got, want)
		}
	}
}

// reach follows calls forward conceptDepth deep and keeps, in the order
// reached, the symbols whose own name spells a concept the start does not;
// a start that spells every concept walks nothing (and takes no symbol from
// the others), and visit caps the walk.
func TestReach(t *testing.T) {
	calls := map[int64][]int64{1: {2, 3}, 2: {4}, 4: {5}, 5: {6}, 6: {7}, 10: {11, 3}}
	names := map[int64]string{2: "loadOrder", 3: "findDeclines", 4: "isRejected", 5: "declineCode", 6: "checkDecline", 7: "lastDecline", 11: "declineReason"}
	callees := func(id int64) ([]int64, error) { return calls[id], nil }
	named := func(id int64) (string, error) {
		n, ok := names[id]
		if !ok {
			return "", fmt.Errorf("no symbol %d", id)
		}
		return n, nil
	}
	want := map[string][]string{"거절": {"decline"}}
	starts := []conceptStart{{id: 10, want: map[string][]string{}}, {id: 1, want: want}}
	got, err := reach(starts, callees, named, 100)
	if err != nil {
		t.Fatal(err)
	}
	// 4 (isRejected) does not spell "decline"; 7 is five calls away
	if w := []int64{3, 5, 6}; !slices.Equal(got, w) {
		t.Errorf("reach = %v, want %v", got, w)
	}
	got, err = reach([]conceptStart{{id: 1, want: want}}, callees, named, 3)
	if err != nil {
		t.Fatal(err)
	}
	if w := []int64{3}; !slices.Equal(got, w) {
		t.Errorf("reach with visit 3 = %v, want %v", got, w)
	}
}
