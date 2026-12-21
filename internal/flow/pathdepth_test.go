package flow

import "testing"

// A version segment is not depth: POST /v2/receipts is as shallow as
// POST /receipts, shallower than POST /after/receipts.
func TestPathDepth(t *testing.T) {
	for label, want := range map[string]int{
		"POST /v2/receipts":    1,
		"POST /receipts":       1,
		"POST /after/receipts": 2,
		"GET /V10/a/:id":       2,
		"POST /vat/receipts":   2,
		"POST /v/receipts":     2,
	} {
		if got := pathDepth(label); got != want {
			t.Errorf("pathDepth(%q) = %d, want %d", label, got, want)
		}
	}
}
