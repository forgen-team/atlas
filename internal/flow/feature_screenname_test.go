package flow

import "testing"

// Of a feature's frequent screen words, the one the dictionary gives for its
// code resource ("문자" for message) names it, over a word every sending
// screen says ("발송") that is what it does to it.
func TestNameByScreensPrefersResourceWord(t *testing.T) {
	j := func(id, name string) FeatureJourney { return FeatureJourney{ID: id, Name: name} }
	list := []Feature{
		{ID: "message", Name: "message", Journeys: []FeatureJourney{
			j("a", "예약 발송"), j("b", "단체 발송"), j("c", "문자 발송"), j("d", "발송 결과"), j("e", "문자 보내기"),
		}},
		{ID: "other", Name: "other", Journeys: []FeatureJourney{j("f", "수리 기록"), j("g", "수리 메모")}},
	}
	nameByScreens(list, 7)
	if list[0].Name != "문자" {
		t.Errorf("message named %q, want 문자", list[0].Name)
	}
	if list[1].Name != "수리" {
		t.Errorf("other named %q, want 수리", list[1].Name)
	}
}
