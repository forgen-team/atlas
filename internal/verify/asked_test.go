package verify

import (
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
)

// TestAskedLiterals: a literal the person wrote counts as found; one nobody
// wrote and no code holds stays missing.
func TestAskedLiterals(t *testing.T) {
	ev := evidence.Evidence{Kind: evidence.KindCodeSpan, Quote: "const receiptKeyList = ['현금', '카드']"}
	claim := "`receiptKeyList` 에 `포인트` 가 없어 `마일리지` 도 빠진다"
	v := Literals(claim, ev)
	if v.OK {
		t.Fatalf("literals all found before asking: %+v", v)
	}
	got := askedLiterals(v, "만약 수금에서 포인트가 들어간다면?")
	if got.OK || len(got.Missing) != 1 || got.Missing[0] != "`마일리지`" {
		t.Errorf("missing = %v, want only 마일리지", got.Missing)
	}
	if got := askedLiterals(Literals("`receiptKeyList` 에 `포인트` 가 없다", ev), "수금에 포인트가 들어간다면"); !got.OK {
		t.Errorf("question word not counted: %+v", got)
	}
	if got := askedLiterals(Literals("`포인트` 가 없다", ev), ""); got.OK {
		t.Errorf("no question, yet found: %+v", got)
	}
}

// TestCheckResolvedNames: a route path atlas joined from the router prefix
// is a name of its handler's evidence only — not of another item, and only
// when atlas resolved it (no Names, still missing).
func TestCheckResolvedNames(t *testing.T) {
	f := setup(t)
	p := NewPack([]evidence.Evidence{f.code, f.pr})
	in := []Sentence{{Text: "`POST /v2/discounts` 는 `calcDiscount` 를 부른다.", EvidenceIDs: []string{"E1"}}}
	names := map[string][]string{"E1": {"POST /v2/discounts"}}
	for _, c := range []struct {
		name  string
		names map[string][]string
		want  string
	}{
		{"resolved for E1", names, StatusKept},
		{"no names", nil, StatusDropped},
		{"resolved for another item", map[string][]string{"E2": {"POST /v2/discounts"}}, StatusDropped},
	} {
		res, err := Check(ctx, f.db, p, in, Options{Names: c.names})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Log[0].Status; got != c.want {
			t.Errorf("%s: status %s want %s (missing %v)", c.name, got, c.want, res.Log[0].Missing)
		}
	}
}

// TestCheckEnclosingSymbol: a span cut out of a long function is that
// function's code: its name counts, a symbol beside the span does not.
func TestCheckEnclosingSymbol(t *testing.T) {
	f := setup(t)
	var fileID int
	if err := f.db.QueryRowContext(ctx, `SELECT id FROM files WHERE snapshot_id = 'snap' AND path = 'src/discount.ts'`).Scan(&fileID); err != nil {
		t.Fatal(err)
	}
	exec(t, f.db, `INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (?, 'class', 'PricingService', 'p', 1, 10, 'h')`, fileID)
	exec(t, f.db, `INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (?, 'function', 'roundDown', 'r', 1, 2, 'h')`, fileID)
	p := NewPack([]evidence.Evidence{f.code}) // lines 4-9
	for _, c := range []struct {
		text, want string
	}{
		{"`PricingService` 의 `calcDiscount` 가 할인을 계산한다.", StatusKept},
		{"`roundDown` 이 `calcDiscount` 를 부른다.", StatusDropped},
	} {
		res, err := Check(ctx, f.db, p, []Sentence{{Text: c.text, EvidenceIDs: []string{"E1"}}}, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Log[0].Status; got != c.want {
			t.Errorf("%q: status %s want %s (missing %v)", c.text, got, c.want, res.Log[0].Missing)
		}
	}
}
