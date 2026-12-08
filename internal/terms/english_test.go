package terms

import (
	"slices"
	"testing"
)

func conceptKeys(cs []Concept) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Key)
	}
	return out
}

func termsOf(cs []Concept, key string) []string {
	for _, c := range cs {
		if c.Key == key {
			return c.Terms
		}
	}
	return nil
}

// Everyday English verbs do not become concepts; plurals also find the
// singular code name; "minimum … length" finds minLength.
func TestEnglishQuestionWords(t *testing.T) {
	x := New(nil, nil)
	got := x.Concepts("How does checkout work and what happens when the payment fails?")
	for _, w := range []string{"work", "happens"} {
		if slices.Contains(conceptKeys(got), w) {
			t.Errorf("%q is a concept: %v", w, conceptKeys(got))
		}
	}
	got = x.Concepts("What if I change the minimum order amount when a customer places orders?")
	if terms := termsOf(got, "orders"); !slices.Contains(terms, "order") {
		t.Errorf("orders terms %v, want order", terms)
	}
	if terms := termsOf(got, "minimum"); !slices.Contains(terms, "minamount") || !slices.Contains(terms, "min_order") {
		t.Errorf("minimum terms %v, want minamount and min_order", terms)
	}
	for w, want := range map[string]string{"policies": "policy", "status": "", "address": "", "boxes": "box", "items": "item", "cars": ""} {
		if got := singular(w); got != want {
			t.Errorf("singular(%q) = %q, want %q", w, got, want)
		}
	}
}
