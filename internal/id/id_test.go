package id

import "testing"

func TestNewIsSortableAndUnique(t *testing.T) {
	seen := map[string]bool{}
	prev := ""
	for range 1000 {
		v := New()
		if len(v) != 26 {
			t.Fatalf("len(%q) = %d", v, len(v))
		}
		if seen[v] {
			t.Fatalf("duplicate %s", v)
		}
		seen[v] = true
		if v[:10] < prev {
			t.Fatalf("time prefix went backwards: %s < %s", v[:10], prev)
		}
		prev = v[:10]
	}
}
