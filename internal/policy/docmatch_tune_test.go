package policy

import (
	"fmt"
	"os"
	"testing"

	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// TestTuneDocRuleGrades prints every document rule with its code match
// (DESIGN §12.1 "문서 규칙 코드 대조") — read-only on the copy.
//
//	ATLAS_TUNE_DB=<workspace .db copy> go test -run TestTuneDocRuleGrades -v -timeout 30m ./internal/policy
func TestTuneDocRuleGrades(t *testing.T) {
	path := os.Getenv("ATLAS_TUNE_DB")
	if path == "" {
		t.Skip("set ATLAS_TUNE_DB to a workspace database copy")
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	snaps, err := latestSnapshots(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	res := Result{Signals: map[string]int{}, Noise: map[string]int{}}
	sc, err := scanAll(ctx, db, snaps, &res)
	if err != nil {
		t.Fatal(err)
	}
	_, rules, err := sc.readDocs(ctx, db, newCorpus(db, snaps), Options{})
	if err != nil {
		t.Fatal(err)
	}
	words, posts := 0, 0
	for _, st := range sc.texts {
		words += len(st.post)
		for _, p := range st.post {
			posts += len(p)
		}
	}
	t.Logf("text index: words %d · postings %d", words, posts)
	ix := newCodeIndex(sc.signals)
	t.Logf("code files with signals %d", len(ix.fileOf))
	grades := map[string]int{}
	for i, r := range rules {
		grades[r.match.grade]++
		at := "- " + r.match.at
		if r.match.sig >= 0 {
			s := sc.signals[r.match.sig]
			at = r.match.at + " " + fmt.Sprintf("%s %s:%d %s [%s] %q", s.Kind, s.Path, s.Start, s.Symbol, clip(s.Text, 60), s.Note+s.Message)
		}
		var keys []string
		for _, k := range r.keys {
			keys = append(keys, fmt.Sprintf("%s/%d", k, ix.df(k)))
		}
		t.Logf("%2d %-6s %s%s | keys=%v hit=%v | %s |\n     %s\n     [%s]", i, r.match.grade, r.number, r.unit, keys, r.match.keys, at,
			clip(r.phrase, 140), r.h.heading)
	}
	t.Logf("rules %d · grades %v", len(rules), grades)
}
