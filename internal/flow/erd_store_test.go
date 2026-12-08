package flow

import (
	"reflect"
	"testing"

	"github.com/forgen-team/atlas/internal/filerole"
)

// The stored materials give the same view as computing it, for every scope,
// and are left alone once the data they were computed for changes.
func TestRelationStoredMatchesLive(t *testing.T) {
	f := erdFixture(t)
	scopes := []string{"system", "area:A_PAY", "component:C_AUTH", "component:C_BE"}
	live := map[string]ERD{}
	for _, s := range scopes {
		v, err := Relation(ctx, f.db, s)
		if err != nil {
			t.Fatal(err)
		}
		live[s] = v
	}
	if b, err := storedBuilder(ctx, f.db); err != nil || b != nil {
		t.Fatalf("nothing stored yet: %v %v", b, err)
	}
	if err := StoreRelation(ctx, f.db); err != nil {
		t.Fatal(err)
	}
	if b, err := storedBuilder(ctx, f.db); err != nil || b == nil {
		t.Fatalf("stored materials not used: %v", err)
	}
	for _, s := range scopes {
		v, err := Relation(ctx, f.db, s)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(v, live[s]) {
			t.Errorf("%s: stored\n%+v\nlive\n%+v", s, v, live[s])
		}
	}
	got, err := SearchRelation(ctx, f.db, "system", "visit_id", nil)
	if err != nil || !reflect.DeepEqual(got, []string{"tSRC_BE:pays"}) {
		t.Errorf("search over stored materials: %v %v", got, err)
	}
	// the noise variant is not stored: computed
	if b, err := storedBuilder(filerole.WithNoise(ctx, true), f.db); err != nil || b != nil {
		t.Errorf("noise variant: %v %v", b, err)
	}
	// a new graph run changes the key: the stored rows are stale
	run(t, f.db, `INSERT INTO graph_runs (workspace_id, snapshot_group, finished_at, result_json) VALUES ('W2', 'g2', '2099-01-01', '{}')`)
	if b, err := storedBuilder(ctx, f.db); err != nil || b != nil {
		t.Errorf("stale materials used: %v", err)
	}
	if v, err := Relation(ctx, f.db, "system"); err != nil || !reflect.DeepEqual(v.Links, live["system"].Links) {
		t.Errorf("after a graph run: %v", err)
	}
}
