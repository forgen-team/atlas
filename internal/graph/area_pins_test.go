package graph_test

import (
	"context"
	"errors"
	"testing"

	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/graph"
)

// A component a person put in an area stays there on every rerun, a
// confirmed area keeps its name, and each component stores why it is in
// its area.
func TestGraphKeepsAreaPins(t *testing.T) {
	f := newFixture(t)
	f.run()
	var settings string
	if err := f.db.QueryRow(`SELECT id FROM components WHERE name = 'views/settings'`).Scan(&settings); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO areas (id, workspace_id, name, confirmed) VALUES ('area_setting', 'ws', '환경 설정', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO area_pins (component_id, workspace_id, area_id, pinned_at) VALUES (?, 'ws', 'area_setting', 'now')`, settings); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		f.run()
		equal(t, "areas", f.rows(`SELECT c.name, COALESCE(a.name, '-'), c.area_basis FROM components c LEFT JOIN areas a ON a.id = c.area_id
			WHERE c.area_id IS NOT NULL`),
			"modules/payment | payment | token", "payment | payment | token", "views/payment | payment | token",
			"views/settings | 환경 설정 | pin")
		equal(t, "confirmed area", f.rows(`SELECT name, confirmed FROM areas WHERE id = 'area_setting'`), "환경 설정 | 1")
	}
}

// People's area edits show at once (the component's area changes without a
// graph run), survive reruns, and unpinning gives back the graph's area.
// A pinned component that turns into noise keeps its pin.
func TestAreaEdits(t *testing.T) {
	f := newFixture(t)
	f.run()
	id := func(name string) string {
		var v string
		if err := f.db.QueryRow(`SELECT id FROM components WHERE name = ?`, name).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	settings, payFE := id("views/settings"), id("views/payment")
	var payArea string
	if err := f.db.QueryRow(`SELECT id FROM areas WHERE name = 'payment'`).Scan(&payArea); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	desk, err := graph.CreateArea(ctx, f.db, "ws", " 환경 설정 ")
	if err != nil || desk.Name != "환경 설정" || !desk.Confirmed {
		t.Fatalf("create: %+v %v", desk, err)
	}
	must(t, graph.PinArea(ctx, f.db, settings, desk.ID))
	must(t, graph.PinArea(ctx, f.db, payFE, desk.ID))
	renamed, err := graph.UpdateArea(ctx, f.db, payArea, graph.AreaEdit{Name: ptr("결제")})
	if err != nil || renamed.Name != "결제" || !renamed.Confirmed {
		t.Fatalf("rename: %+v %v", renamed, err)
	}
	_, err = graph.UpdateArea(ctx, f.db, desk.ID, graph.AreaEdit{Confirmed: ptr(false)})
	must(t, err)
	want := []string{"modules/payment | 결제 | token", "payment | 결제 | token", "views/payment | 환경 설정 | pin", "views/settings | 환경 설정 | pin"}
	q := `SELECT c.name, COALESCE(a.name, '-'), c.area_basis FROM components c LEFT JOIN areas a ON a.id = c.area_id WHERE c.area_id IS NOT NULL`
	equal(t, "at once", f.rows(q), want...)
	for range 2 {
		f.run()
		equal(t, "after rerun", f.rows(q), want...)
	}
	equal(t, "areas", f.rows(`SELECT name, confirmed FROM areas`), "결제 | 1", "환경 설정 | 0")
	must(t, graph.UnpinArea(ctx, f.db, payFE))
	want[2] = "views/payment | 결제 | token"
	equal(t, "unpinned", f.rows(q), want...)

	if _, err := filerole.SaveSettings(ctx, f.db, filerole.Settings{ExcludePaths: []string{"settings/"}}); err != nil {
		t.Fatal(err)
	}
	f.run()
	equal(t, "noise keeps its pin", f.rows(`SELECT c.name, COALESCE(a.name, '-'), c.area_basis, json_extract(c.detail_json, '$.noise')
		FROM components c LEFT JOIN areas a ON a.id = c.area_id WHERE c.name = 'views/settings'`), "views/settings | 환경 설정 | pin | excluded")

	for what, err := range map[string]error{
		"unknown area":      graph.PinArea(ctx, f.db, settings, "nope"),
		"unknown component": graph.PinArea(ctx, f.db, "nope", desk.ID),
		"unpin unknown":     graph.UnpinArea(ctx, f.db, "nope"),
	} {
		if !errors.Is(err, graph.ErrAreaNotFound) && !errors.Is(err, graph.ErrNotFound) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := graph.UpdateArea(ctx, f.db, payArea, graph.AreaEdit{Name: ptr("환경 설정")}); !errors.Is(err, graph.ErrAreaNameTaken) {
		t.Errorf("taken name: %v", err)
	}
	if _, err := graph.CreateArea(ctx, f.db, "ws", "  "); !errors.Is(err, graph.ErrBadAreaName) {
		t.Errorf("empty name: %v", err)
	}
	// a new area named like a renamed area's old name gets an id of its own
	again, err := graph.CreateArea(ctx, f.db, "ws", "payment")
	if err != nil || again.ID == payArea {
		t.Errorf("old name: %+v %v", again, err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func ptr[T any](v T) *T { return &v }
