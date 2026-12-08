package policy

import (
	"reflect"
	"strings"
	"testing"
)

func TestTextIndexMayContain(t *testing.T) {
	x := newTextIndex()
	if !x.mayContain("무엇이든") {
		t.Fatal("not built yet: unsure")
	}
	x.add("종료된 패키지만\n삭제할 수 있습니다")
	x.add("PENDING_PAYMENT")
	x.build()
	for term, want := range map[string]bool{"패키지만": true, "삭제할 수": true, "패키지만\n삭제": true, "PENDING_PAYMENT": true,
		"pending_payment": false, "재시작": false, "있습니다PENDING": false, "다\x00PEN": true, "": true} {
		if got := x.mayContain(term); got != want {
			t.Errorf("mayContain(%q) = %v, want %v", term, got, want)
		}
	}
	x.exact = false // a text was missing
	if !x.mayContain("재시작") {
		t.Error("an index missing a text is unsure")
	}
	var none *textIndex
	if !none.mayContain("재시작") {
		t.Error("no index: unsure")
	}
}

// The indexed corpus finds exactly what the FTS-only corpus finds — for
// every probe of the run's candidates, their messages, case variants FTS
// matches but no line contains, and terms across a line break or two files.
func TestIndexedSearchSameAsFTS(t *testing.T) {
	db := openDB(t)
	app := seed(t, db)
	putFile(t, db, app, "src/customers/packages.ts", packageRules)
	putFile(t, db, app, "docs/packages.md", "# 패키지\n종료 상태가 아닌 패키지는 재시작할 수 없다\n상태 값은 `TERMINATE` 이다\n")
	putFile(t, db, app, "docs/other.md", "# 기타\n할인 상한은 확인 후 적용\n")
	addItem(t, db, addSource(t, db, "jira"), "issue", "패키지 재시작", "종료 상태가 아닌 패키지는 재시작할 수 없다 (운영 요청)\nterminate 는 소문자")
	run(t, db)

	snaps, err := latestSnapshots(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	res := Result{Signals: map[string]int{}, Noise: map[string]int{}}
	sc, err := scanAll(ctx, db, snaps, &res)
	if err != nil {
		t.Fatal(err)
	}
	indexed := newCorpus(db, snaps)
	if _, _, err := sc.readDocs(ctx, db, indexed, Options{}); err != nil {
		t.Fatal(err)
	}
	if indexed.files == nil || indexed.files.idx == nil || indexed.items.idx == nil {
		t.Fatal("each should index the documents and items it walked")
	}
	plain := &corpus{db: db, snaps: snaps, byFile: indexed.byFile, texts: map[int64]string{}} // FTS only

	terms := []string{"재시작할 수", "TERMINATE", "terminate", "Terminate", "할인 상한", "패키지는 재시작", "재시작할 수 없다\n상태",
		"적용\n# 기타", "없는 말입니다", "PENDING_PAYMENT", "상한"}
	for _, c := range sc.candidates() {
		for _, p := range candidateProbesOut(c) {
			terms = append(terms, p.text)
		}
		for _, s := range c.Signals {
			terms = append(terms, collapse(s.Message))
		}
	}
	found := 0
	for _, term := range terms {
		for _, limit := range []int{1, hitsPerProbe, maxProbeItems + 1} {
			got, err := indexed.search(ctx, term, limit)
			if err != nil {
				t.Fatal(err)
			}
			want, err := plain.search(ctx, term, limit)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("search(%q, %d) = %+v, want %+v", term, limit, got, want)
			}
			found += len(got)
			q := `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
			var gotItems, wantItems []hit
			if err := indexed.searchItems(ctx, q, term, limit, &gotItems); err != nil {
				t.Fatal(err)
			}
			if err := plain.searchItems(ctx, q, term, limit, &wantItems); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotItems, wantItems) {
				t.Errorf("searchItems(%q, %d) = %+v, want %+v", term, limit, gotItems, wantItems)
			}
		}
	}
	if found == 0 {
		t.Fatal("the terms should find something")
	}
}
