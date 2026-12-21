package flow

import (
	"reflect"
	"testing"
)

// TestTableWriters: the APIs storing a table's rows are the routes whose
// span calls a function writing it (POST /v1/pay → createPay inserts pays),
// not the routes of the same plugin function only reading it, nor writing
// another table only.
func TestTableWriters(t *testing.T) {
	db := fixture(t)
	// the handlers' calls, each on its route's lines
	for _, c := range []struct {
		to   int64
		line int
	}{{sGetPay, 5}, {sCreatePay, 9}} {
		run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, 'call_resolved', 'static', ?, '{}')`,
			sPayRoutes, fRoutes, c.to, fService, c.line)
	}
	for table, want := range map[string][]string{
		"pays":  {"POST /v1/pay"},
		"logs":  {"POST /v1/pay"}, // createPay → writeLog inserts logs
		"users": nil,
	} {
		got, err := TableWriters(ctx, db, table)
		if err != nil {
			t.Fatal(err)
		}
		var labels []string
		for _, s := range got {
			labels = append(labels, s.Label)
			if s.Kind != SeedAPI || !reflect.DeepEqual(s.Matched, []string{table}) {
				t.Errorf("%s: seed %+v", table, s)
			}
		}
		if !reflect.DeepEqual(labels, want) {
			t.Errorf("%s: writers %v, want %v", table, labels, want)
		}
	}
}

// TestSubjectTable: a word no table has whole stands for the kind of it most
// files use (매장주문 for "주문") when it leads the next clearly; a table
// named by the word whole, or no clear lead, names none.
func TestSubjectTable(t *testing.T) {
	build := func(uses map[string]int) *index {
		ix := &index{tables: map[string]int64{}, dbByFile: map[int64][]dbEdge{}}
		id := int64(0)
		for name, n := range uses {
			ix.tables["S\x00"+name] = 1
			for range n {
				id++
				ix.dbByFile[id] = []dbEdge{{table: name}, {table: name}}
			}
		}
		return ix
	}
	for _, tc := range []struct {
		uses        map[string]int
		words       []string
		table, word string
	}{
		{map[string]int{"매장주문": 12, "배달주문": 5, "상품": 30}, []string{"주문", "넣으면"}, "매장주문", "주문"},
		{map[string]int{"매장주문": 8, "배달주문": 5}, []string{"주문"}, "", ""},
		{map[string]int{"매장주문": 12, "주문": 1}, []string{"주문"}, "", ""},
		{map[string]int{"매장주문": subjectMinFiles - 1}, []string{"주문"}, "", ""},
		{map[string]int{"매장주문": 12}, []string{"문"}, "", ""}, // one rune names nothing
	} {
		table, word := build(tc.uses).subjectTable(tc.words)
		if table != tc.table || word != tc.word {
			t.Errorf("%v %v → %q %q, want %q %q", tc.uses, tc.words, table, word, tc.table, tc.word)
		}
	}
}

// TestOrderWriters: the most called writer first — but a DELETE route marks
// or removes rows, it does not store them: it goes after the others however
// often it is called (DELETE /:rid beside POST /:rid/save, called as often).
func TestOrderWriters(t *testing.T) {
	list := []tableWriter{
		{r: &route{method: "DELETE", callers: 2}, key: "erp:DELETE /:rid"},
		{r: &route{method: "POST", callers: 2}, key: "erp:POST /:rid/save"},
		{r: &route{method: "PATCH", callers: 1}, key: "erp:PATCH /:rid/done"},
		{r: &route{method: "DELETE", callers: 5}, key: "erp:DELETE /x"},
	}
	orderWriters(list)
	var got []string
	for _, w := range list {
		got = append(got, w.key)
	}
	want := []string{"erp:POST /:rid/save", "erp:PATCH /:rid/done", "erp:DELETE /x", "erp:DELETE /:rid"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}
