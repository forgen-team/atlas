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
	}
	return ft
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
