package flow

import (
	"slices"
	"testing"
)

// mapFeature is a feature with the tables its APIs use themselves (near) or
// only further down (far).
func mapFeature(id string, near, far []FeatureTable, files, routeFiles []string, journeys ...FeatureJourney) Feature {
	f := Feature{ID: id, Name: id, Files: files, routeFiles: routeFiles, Journeys: journeys}
	for _, t := range near {
		f.Tables = append(f.Tables, t)
		f.tableUses = append(f.tableUses, 1)
	}
	for _, t := range far {
		f.Tables = append(f.Tables, t)
		f.tableUses = append(f.tableUses, 0)
	}
	return f
}

func tbl(name string, write bool) FeatureTable { return FeatureTable{Name: name, Source: "be", Write: write} }

func hasLink(links []MapLink, want MapLink) bool {
	return slices.Contains(links, want)
}

func TestBuildFeatureMap(t *testing.T) {
	screen := func(file, name string) FeatureJourney { return FeatureJourney{ID: file + name, File: file, Screen: name} }
	list := []Feature{
		mapFeature("reception", []FeatureTable{tbl("visit", true), tbl("clinic", false)}, []FeatureTable{tbl("ledger", true)},
			[]string{"be:src/desk/routes/reception.ts", "be:src/desk/services/appointments.ts", "fe:src/desk/Reception.vue"}, []string{"be:src/desk/routes/reception.ts"},
			screen("fe:src/desk/Reception.vue", "접수"), screen("fe:src/desk/Reception.vue", "접수 목록")),
		mapFeature("booking", []FeatureTable{tbl("clinic", false)}, nil,
			[]string{"be:src/desk/routes/booking.ts", "fe:src/desk/Reception.vue"}, []string{"be:src/desk/routes/booking.ts"},
			screen("fe:src/desk/Reception.vue", "접수")),
		mapFeature("payment", []FeatureTable{tbl("visit", false), tbl("clinic", false)}, []FeatureTable{tbl("ledger", false)},
			[]string{"be:src/pay/routes/payment.ts", "fe:src/desk/Reception.vue"}, []string{"be:src/pay/routes/payment.ts"},
			screen("fe:src/desk/Reception.vue", "접수")),
		mapFeature("message", []FeatureTable{tbl("clinic", false)}, nil,
			[]string{"be:src/crm/routes/message.ts"}, []string{"be:src/crm/routes/message.ts"}),
		mapFeature("chart", []FeatureTable{tbl("visit", true)}, nil, []string{"be:src/chart/routes/chart.ts"}, []string{"be:src/chart/routes/chart.ts"}),
		mapFeature("login", []FeatureTable{tbl("clinic", false)}, nil, []string{"be:src/auth/routes/login.ts"}, []string{"be:src/auth/routes/login.ts"}),
		mapFeature("settings", []FeatureTable{tbl("clinic", true)}, nil, []string{"be:src/settings/routes/clinic.ts"}, []string{"be:src/settings/routes/clinic.ts"}),
	}
	groups := []FeatureGroup{
		{ID: "desk", Name: "접수", Steps: []GroupStep{{ID: "reception"}}, Other: []string{"booking"}},
		{ID: "pay", Name: "수금", Other: []string{"payment"}},
		{ID: "crm", Name: "연락", Other: []string{"message"}},
		{ID: "chart", Name: "차트", Other: []string{"chart"}},
		{ID: "auth", Name: "로그인", Other: []string{"login"}},
		{ID: "settings", Name: "설정", Other: []string{"settings"}},
	}
	events := []EventLink{
		{Type: "appointment-created", From: "be:src/desk/services/appointments.ts", To: "be:src/crm/lambdas/ingest.ts"},
		{Type: "nobody", From: "be:scripts/sync.ts", To: "be:src/crm/lambdas/ingest.ts"},
	}
	m := BuildFeatureMap(list, groups, events)

	if len(m.Groups) != 6 || m.Groups[0] != (MapGroup{ID: "desk", Name: "접수", Count: 2}) {
		t.Fatalf("groups = %+v", m.Groups)
	}
	// clinic is read in five of the six groups: listed apart, never a line
	if len(m.Shared) != 1 || m.Shared[0] != (SharedTable{Name: "clinic", Groups: 5}) {
		t.Fatalf("shared = %+v", m.Shared)
	}
	// reception writes visit, payment reads it without writing it; chart writes it too, so it reads nothing handed on
	if !hasLink(m.Links, MapLink{Kind: "table", From: "reception", To: "payment", FromGroup: "desk", ToGroup: "pay", Via: "visit"}) {
		t.Errorf("no table hand-off reception → payment: %+v", m.Links)
	}
	for _, l := range m.Links {
		if l.Kind == "table" && (l.Via == "ledger" || l.Via == "clinic" || l.To == "chart") {
			t.Errorf("unexpected table link %+v (far table, shared table, or a writer)", l)
		}
	}
	// the reception screen calls reception twice, so it is reception's (desk's) screen
	for _, to := range []MapLink{
		{Kind: "screen", From: "reception", To: "booking", FromGroup: "desk", ToGroup: "desk", Via: "fe:src/desk/Reception.vue", ViaName: "접수"},
		{Kind: "screen", From: "reception", To: "payment", FromGroup: "desk", ToGroup: "pay", Via: "fe:src/desk/Reception.vue", ViaName: "접수"},
	} {
		if !hasLink(m.Links, to) {
			t.Errorf("missing screen link %+v in %+v", to, m.Links)
		}
	}
	// the event: its sender's folder (src/desk) is desk's, the handler's (src/crm) is crm's; a script's event is no feature's
	want := MapLink{Kind: "event", From: "reception", FromGroup: "desk", ToGroup: "crm", Via: "appointment-created",
		FromFile: "be:src/desk/services/appointments.ts", ToFile: "be:src/crm/lambdas/ingest.ts"}
	if !hasLink(m.Links, want) {
		t.Errorf("missing event link %+v in %+v", want, m.Links)
	}
	for _, l := range m.Links {
		if l.Via == "nobody" {
			t.Errorf("a script's event is drawn: %+v", l)
		}
	}
}

func TestBuildFeatureMapEmpty(t *testing.T) {
	m := BuildFeatureMap(nil, nil, nil)
	if m.Groups == nil || m.Links == nil || m.Shared == nil {
		t.Fatalf("nil slices answer null: %+v", m)
	}
}
