package flow

import (
	"fmt"
	"testing"
)

// tableFeature is a feature whose APIs reach tables (name, hits, write).
func tableFeature(id string, tables ...any) Feature {
	ft := Feature{ID: id, Name: id}
	for i := 0; i+2 < len(tables); i += 3 {
		name := tables[i].(string)
		ft.Tables = append(ft.Tables, FeatureTable{Name: name, Source: "app", Write: tables[i+2].(bool)})
		ft.tableKeys = append(ft.tableKeys, "app\x00"+name)
		ft.tableHits = append(ft.tableHits, tables[i+1].(int))
		ft.tableUses = append(ft.tableUses, tables[i+1].(int))
	}
	return ft
}

// A one-API feature is named by the table its code uses most, not by a
// rare table it touches once: saving a chart record updates and reads 수리
// ten times beside one insert into 단체보험조회기록 (a table few features use).
func TestNameByTablesWeighsUses(t *testing.T) {
	save := tableFeature("save", "수리", 1, true, "단체보험조회기록", 1, true)
	save.tableUses = []int{10, 1}
	list := []Feature{save, tableFeature("log", "단체보험조회기록", 1, true)}
	for i := range 30 {
		list = append(list, tableFeature(fmt.Sprintf("chart%d", i), "수리", 1, false, fmt.Sprintf("기타표%d", i), 2, true))
	}
	nameFeatures(list, 0)
	if got := list[0]; got.Name != "수리" || got.NameBy != "table" {
		t.Fatalf("save = %q by %q, want 수리 by table", got.Name, got.NameBy)
	}
}

// fillers are features of their own tables, so that a table few features read is rare.
func fillers(n int) []Feature {
	var out []Feature
	for i := range n {
		out = append(out, tableFeature(fmt.Sprintf("other%d", i), fmt.Sprintf("기타표%d", i), 2, true))
	}
	return out
}

// A one-API feature reading a rare table beside others (GET /me reading the
// avatar beside the user and the team) is named by its screens, not by the
// rare table.
func TestNameByTablesSkipsLookupTable(t *testing.T) {
	me := tableFeature("me", "사용자", 1, false, "팀", 1, false, "사진", 1, false)
	me.Journeys = []FeatureJourney{
		{ID: "j1", Name: "로그인 마무리", Named: true},
		{ID: "j2", Name: "로그인 후 내 정보 불러오기", Named: true},
		{ID: "j3", Name: "회원가입 후 로그인", Named: true},
	}
	user := tableFeature("user", "사용자", 3, true)
	team := tableFeature("team", "팀", 3, true)
	list := append([]Feature{me, user, team}, fillers(10)...)
	nameFeatures(list, 3)
	if got := list[0]; got.Name != "로그인" || got.NameBy != "screen" {
		t.Fatalf("me = %q by %q, want 로그인 by screen", got.Name, got.NameBy)
	}
	if list[1].Name != "사용자" || list[2].Name != "팀" {
		t.Fatalf("owners = %q, %q", list[1].Name, list[2].Name)
	}
}

// The table is still the name when it is the feature's own: written, reached
// by two or more of its APIs, or the one table its API reads.
func TestNameByTablesKeepsOwnTable(t *testing.T) {
	cases := []struct {
		name string
		ft   Feature
		want string
	}{
		{"written", tableFeature("coupon", "쿠폰", 1, true, "사용자", 1, false), "쿠폰"},
		{"two APIs", tableFeature("notice", "공지", 2, false, "사용자", 1, false), "공지"},
		{"only table", tableFeature("region", "지역정보", 1, false), "지역정보"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			list := append([]Feature{c.ft, tableFeature("user", "사용자", 3, true)}, fillers(10)...)
			nameFeatures(list, 0)
			if list[0].Name != c.want || list[0].NameBy != "table" {
				t.Fatalf("%s = %q by %q, want %q by table", c.ft.ID, list[0].Name, list[0].NameBy, c.want)
			}
		})
	}
}

// An API reading a table before it updates it writes the table: the first
// use within reach (a select) does not decide it (POST /:rid/save read 수리,
// then updated it, and was taken for a reader of it).
func TestFeatureServerWriteFromAnyUse(t *testing.T) {
	ix := &index{
		srcByID: map[string]*source{},
		files: map[int64]*file{
			1: {id: 1, path: "src/record/routes/index.ts", sourceID: "S"},
			2: {id: 2, path: "src/record/services/index.ts", sourceID: "S"},
			9: {id: 9, path: "src/lib/schema.ts", sourceID: "S"},
		},
		symbols: map[int64]*symbol{
			10: {id: 10, fileID: 1, name: "save"},
			20: {id: 20, fileID: 2, name: "saveRecord"},
		},
		calls: map[int64][]int64{10: {20}},
		dbBySym: map[int64][]dbEdge{
			20: {
				{table: "수리", tableFile: 9, op: "select"},
				{table: "수리", tableFile: 9, op: "update"},
				{table: "조회기록", tableFile: 9, op: "insert"},
			},
		},
	}
	ft := Feature{}
	ix.featureServer(&ft, &route{id: 1, fileID: 1, handler: 10}, policies{})
	got := map[string]bool{}
	for i, tb := range ft.Tables {
		got[tb.Name] = tb.Write
		if tb.Name == "수리" && ft.tableUses[i] != 2 {
			t.Errorf("수리 uses = %d, want 2", ft.tableUses[i])
		}
	}
	if !got["수리"] || !got["조회기록"] {
		t.Fatalf("writes = %v, want 수리 and 조회기록 written", got)
	}
}

// A record every API appends to on the side (an access log: inserted from
// many places, never updated, rarely read) names no feature that has another
// table; a record read as much as written still can.
func TestNameByTablesSkipsAppendOnlyRecord(t *testing.T) {
	ix := &index{
		files: map[int64]*file{9: {id: 9, path: "schema.ts", sourceID: "S"}},
		dbByFile: map[int64][]dbEdge{
			1: {{table: "접근이력", tableFile: 9, op: "insert"}, {table: "보존연장", tableFile: 9, op: "insert"}},
			2: {{table: "접근이력", tableFile: 9, op: "insert"}, {table: "보존연장", tableFile: 9, op: "select"}},
			3: {{table: "접근이력", tableFile: 9, op: "insert"}, {table: "보존연장", tableFile: 9, op: "select"}},
			4: {{table: "접근이력", tableFile: 9, op: "select"}, {table: "보존연장", tableFile: 9, op: "select"}},
		},
	}
	logs := ix.logTables()
	if !logs["S\x00접근이력"] || logs["S\x00보존연장"] {
		t.Fatalf("logs = %v, want 접근이력 only", logs)
	}
	keep := tableFeature("keep", "접근이력", 1, true, "보존연장", 1, true)
	keep.Tables[0].log = true
	keep.tableUses = []int{5, 1}
	list := append([]Feature{keep}, fillers(10)...)
	nameFeatures(list, 0)
	if list[0].Name != "보존연장" {
		t.Fatalf("name = %q, want 보존연장 (not the access log)", list[0].Name)
	}
}
