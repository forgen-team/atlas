package narrate

import (
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
)

func TestGroupsFromOutputKeepsEachFeatureOnce(t *testing.T) {
	list := []flow.Feature{{ID: "order", AreaName: "shop"}, {ID: "pay", AreaName: "shop"}, {ID: "login", AreaName: "auth"}, {ID: "cart", AreaName: "shop"}}
	refs := map[string]string{"F1": "order", "F2": "pay", "F3": "login", "F4": "cart"}
	var out featureGroupsOutput
	out.Groups = append(out.Groups,
		struct {
			Name  string   `json:"name"`
			Line  string   `json:"line"`
			Order []string `json:"order"`
			Other []string `json:"other"`
		}{Name: "주문·결제", Order: []string{"F1", "F2", "F9"}},
		struct {
			Name  string   `json:"name"`
			Line  string   `json:"line"`
			Order []string `json:"order"`
			Other []string `json:"other"`
		}{Name: "로그인", Order: []string{"F3"}, Other: []string{"F1"}},
	)
	d := groupsFromOutput(out, refs, list)
	if len(d.Groups) != 2 || d.Groups[0].ID != "g1" || d.Groups[1].ID != "g2" {
		t.Fatalf("groups %+v", d.Groups)
	}
	if got := d.Groups[0].Order; len(got) != 2 || got[0] != "order" || got[1] != "pay" {
		t.Errorf("g1 order %v", got)
	}
	if got := d.Groups[1].Other; len(got) != 0 {
		t.Errorf("order is already in g1, got g2 other %v", got)
	}
	// left out by the model: goes where its area's features went
	if got := d.Groups[0].Other; len(got) != 1 || got[0] != "cart" {
		t.Errorf("g1 other %v", got)
	}
}

func TestApplyGroupsEdits(t *testing.T) {
	list := []flow.Feature{{ID: "order"}, {ID: "pay"}, {ID: "login"}, {ID: "new"}}
	d := FeatureGroupsDraft{Groups: []draftGroup{
		{ID: "g1", Name: "주문", Order: []string{"order", "pay"}, Other: []string{}},
		{ID: "g2", Name: "로그인", Order: []string{"login"}, Other: []string{}},
	}}
	e := FeatureGroupEdits{Names: map[string]string{"g2": "계정"}, Moves: map[string]string{"pay": "g2", "login": "gone"}}
	got := applyGroups(d, e, list)
	if got[1].Name != "계정" || !got[1].Renamed {
		t.Errorf("rename: %+v", got[1])
	}
	if len(got[0].Steps) != 1 || got[0].Steps[0].ID != "order" {
		t.Errorf("g1 steps %+v", got[0].Steps)
	}
	if len(got[1].Steps) != 1 || got[1].Steps[0].ID != "login" {
		t.Errorf("a move to an unknown group is ignored: %+v", got[1].Steps)
	}
	if o := got[1].Other; len(o) != 2 || o[0] != "pay" || o[1] != "new" {
		t.Errorf("g2 other %v (moved in, then found after grouping)", o)
	}
}
