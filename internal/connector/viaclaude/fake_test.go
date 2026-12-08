package viaclaude

import "testing"

// useFake swaps the real claude caller for a test double.
func useFake(t *testing.T, f Caller) {
	t.Helper()
	old := newCaller
	newCaller = func() Caller { return f }
	t.Cleanup(func() { newCaller = old })
}
