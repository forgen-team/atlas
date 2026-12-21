package impact

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/outlang"
)

// TestSharedNote: the prompt names the ref of each shared function in the
// pack with its other callers; none, no line.
func TestSharedNote(t *testing.T) {
	u := Node{ID: "s9", Source: "be", Path: "src/chart.ts", Symbol: "src/chart.ts#putUnpaidAmount", Via: &Via{Kind: "call", Certainty: "static"}}
	g := Graph{Seeds: []Node{{ID: "s1", Source: "be", Path: "src/receipts.ts"}}, SharedUses: []SharedUse{{Node: u, Callers: 12, Reached: 10}}}
	p := pack(g, outlang.KO)
	line := sharedNote(p, g.SharedUses, outlang.KO)
	if !strings.Contains(line, "E2 (다른 12곳)") {
		t.Errorf("line = %q", line)
	}
	if got := sharedNote(pack(Graph{}, outlang.KO), nil, outlang.KO); got != "" {
		t.Errorf("no shared uses: %q", got)
	}
}
