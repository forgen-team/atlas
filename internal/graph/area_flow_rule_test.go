package graph

import (
	"strings"
	"testing"
)

func ruleBoard(areas ...BoardArea) *Board { return &Board{Areas: areas} }

func ba(id string, confirmed bool, band string, comps int) BoardArea {
	return BoardArea{Area: Area{ID: id, Name: id, Confirmed: confirmed, Band: band}, Components: comps}
}

func coreLine(b *Board) string {
	var ids []string
	for _, a := range b.Areas {
		if a.Band == BandCore {
			ids = append(ids, a.ID)
		}
	}
	return strings.Join(ids, ",")
}

// Confirmed areas with no band, callers before callees (then size); the
// unconfirmed, the empty, the helping and the shared base stay off the line.
func TestRuleCoreFlow(t *testing.T) {
	b := ruleBoard(ba("api", true, "", 5), ba("draft", false, "", 9), ba("empty", true, "", 0),
		ba("help", true, BandSupport, 3), ba("base", true, BandFoundation, 4), ba("screen", true, "", 2), ba("solo", true, "", 1))
	b.Relations = []AreaRelation{{From: "screen", To: "api", Calls: 4}, {From: "api", To: "base", Tables: 1}}
	if !RuleCoreFlow(b) {
		t.Fatal("no rule line")
	}
	// net: screen +4, solo 0, api −4+1 = −3
	if got := coreLine(b); got != "screen,solo,api" {
		t.Errorf("line = %s", got)
	}
	if b.Areas[0].ID != "screen" || b.Areas[0].Order != 1 || b.Areas[2].Order != 3 {
		t.Errorf("not sorted core first: %+v", b.Areas[:3])
	}
}

func TestRuleCoreFlowLeavesPeoplesLine(t *testing.T) {
	b := ruleBoard(ba("a", true, BandCore, 1), ba("b", true, "", 3))
	if RuleCoreFlow(b) || coreLine(b) != "a" {
		t.Errorf("people's line changed: %s", coreLine(b))
	}
	if RuleCoreFlow(ruleBoard(ba("x", false, "", 3))) {
		t.Error("rule line from unconfirmed areas")
	}
}

func TestRuleCoreFlowCap(t *testing.T) {
	b := ruleBoard()
	for i := range maxCoreAreas + 2 {
		b.Areas = append(b.Areas, ba(string(rune('a'+i)), true, "", 1))
	}
	RuleCoreFlow(b)
	if n := len(strings.Split(coreLine(b), ",")); n != maxCoreAreas {
		t.Errorf("core = %d, want %d", n, maxCoreAreas)
	}
}
