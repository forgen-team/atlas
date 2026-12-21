package ask

import (
	"slices"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
)

// TestNamedFirst: the places saying more of the question's words (in the
// event, the path or the functions they hand on to) come first; the rest
// keep their order; limit places at most.
func TestNamedFirst(t *testing.T) {
	s := searcher{concepts: []Concept{{Terms: []string{"수리", "medical", "record"}}}}
	got := s.namedFirst([]flow.Place{
		{Path: "src/a/appointment.ts", Via: "appointment-updated"},
		{Path: "src/b/patient.ts", Via: "patient-updated"},
		{Path: "src/r/create.ts", Via: "create-history", Through: []flow.Hop{{Label: "수리이력생성", Path: "src/r/history.ts"}}},
		{Path: "src/s/medical-records/track.ts", Via: "create-record-history"},
	}, 3)
	var paths []string
	for _, p := range got {
		paths = append(paths, p.Path)
	}
	want := []string{"src/s/medical-records/track.ts", "src/r/create.ts", "src/a/appointment.ts"}
	if !slices.Equal(paths, want) {
		t.Errorf("got %v, want %v", paths, want)
	}
}
