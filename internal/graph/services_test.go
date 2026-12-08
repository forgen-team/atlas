package graph_test

import (
	"errors"
	"testing"

	. "github.com/forgen-team/atlas/internal/graph"
)

func TestServicesMap(t *testing.T) {
	f := newFixture(t)
	f.run()
	m, err := Services(f.ctx, f.db)
	if err != nil {
		t.Fatal(err)
	}
	roles := map[string]string{}
	for _, s := range m.Services {
		roles[s.Name] = s.Role
		if s.Components == 0 || s.Files == 0 {
			t.Errorf("service %s has no components or files: %+v", s.Name, s)
		}
	}
	if roles["web"] != "fe" || roles["api"] != "be" {
		t.Fatalf("roles = %v", roles)
	}
	var calls *ServiceLink
	for i, l := range m.Links {
		if l.Kind == "http" && l.From == f.feID && l.To == f.beID {
			calls = &m.Links[i]
		}
	}
	if calls == nil || calls.Count == 0 {
		t.Fatalf("no web → api link: %+v", m.Links)
	}
	d, err := ServiceLinkOf(f.ctx, f.db, f.feID, f.beID, "http")
	if err != nil {
		t.Fatal(err)
	}
	sum, paths := 0, map[string]bool{}
	for _, c := range d.Calls {
		sum += c.Count
		paths[c.Method+" "+c.Path] = true
	}
	if !paths["GET /payments"] || sum != calls.Count {
		t.Fatalf("calls = %+v (sum %d, link %d)", d.Calls, sum, calls.Count)
	}
	if _, err := ServiceLinkOf(f.ctx, f.db, f.feID, f.beID, "import"); !errors.Is(err, ErrBadLinkKind) {
		t.Fatalf("bad kind: %v", err)
	}
}

// Two repositories that use the same table are a db link; the detail names the table.
func TestServicesSharedTable(t *testing.T) {
	f := newFixture(t)
	f.run()
	// the front end's main.ts also reads the back end's payments table
	if _, err := f.db.ExecContext(f.ctx, `INSERT INTO edges (snapshot_group, from_file, to_file, kind, certainty, detail_json)
		SELECT 'g', f.id, f.id, 'db', 'string_match', '{"table":"Payments","op":"select"}'
		FROM files f JOIN snapshots s ON s.id = f.snapshot_id WHERE s.source_id = ? AND f.path = 'src/main.ts'`, f.feID); err != nil {
		t.Fatal(err)
	}
	m, err := Services(f.ctx, f.db)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range m.Links {
		if l.Kind == "db" {
			found = true
			if l.Count != 1 || l.From >= l.To {
				t.Fatalf("db link = %+v", l)
			}
		}
	}
	if !found {
		t.Fatalf("no db link: %+v", m.Links)
	}
	d, err := ServiceLinkOf(f.ctx, f.db, f.feID, f.beID, "db")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Tables) != 1 || d.Tables[0].Name != "payments" || d.Tables[0].From != 1 || d.Tables[0].To == 0 {
		t.Fatalf("tables = %+v", d.Tables)
	}
}
