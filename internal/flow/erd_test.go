package flow

import (
	"database/sql"
	"errors"
	"reflect"
	"testing"
)

type erdFix struct{ db *sql.DB }

// erdFixture is the flow fixture plus a drizzle identifier use (no op) of
// logs from getPay, columns for pays and logs, and foreign keys from logs to
// pays (shown), to itself and to a table no API uses (no lines).
func erdFixture(t *testing.T) *erdFix {
	t.Helper()
	db := fixture(t)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json)
		VALUES ('g', ?, ?, ?, ?, 'db', 'static', 0, '{"table":"logs","via":"ident"}')`, sGetPay, fService, sLogs, fSchema)
	run(t, db, `UPDATE db_tables SET columns_json = ?, line = 4 WHERE name = 'pays'`,
		`[{"name":"id","pk":true},{"name":"visitId","dbName":"visit_id","notNull":true},{"name":"amount"},{"name":"memo"}]`)
	run(t, db, `UPDATE db_tables SET columns_json = ? WHERE name = 'logs'`,
		`[{"name":"id","pk":true,"notNull":true},{"name":"payId","dbName":"pay_id","notNull":true,"ref":{"table":"pays","column":"id"}},`+
			`{"name":"parent","ref":{"table":"logs","column":"id"}},{"name":"visit","ref":{"table":"visits","column":"id"}}]`)
	return &erdFix{db: db}
}

func TestSystemCountsUnknownOps(t *testing.T) {
	f := erdFixture(t)
	v, err := SystemFlow(ctx, f.db)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range v.Edges {
		if e.ID == "src:SRC_BE>db:SRC_BE:db" && (e.Count != 4 || e.Reads != 1 || e.Writes != 2 || e.Unknown != 1) {
			t.Errorf("an op-less use is neither read nor write: %+v", e)
		}
	}
	for op, want := range map[string]string{"select": OpRead, "insert": OpWrite, "merge": OpWrite, "delete": OpWrite, "": OpUnknown} {
		if got := opKind(op); got != want {
			t.Errorf("opKind(%q) = %s, want %s", op, got, want)
		}
	}
}

func TestRelationSystem(t *testing.T) {
	f := erdFixture(t)
	v, err := Relation(ctx, f.db, "")
	if err != nil {
		t.Fatal(err)
	}
	var boxes []string
	for _, b := range v.Boxes {
		boxes = append(boxes, b.Lane+"|"+b.Col+"|"+b.ID)
	}
	want := []string{"A_PAY|screen|c:screen:C_FE", "A_PAY|api|c:api:C_BE", "A_PAY|table|tSRC_BE:logs", "A_PAY|table|tSRC_BE:pays",
		"_none|api|c:api:C_AUTH", "_none|table|tSRC_AUTH:users"}
	if !reflect.DeepEqual(boxes, want) {
		t.Fatalf("boxes\n%v\nwant\n%v", boxes, want)
	}
	links := map[string]string{}
	for _, l := range v.Links {
		links[l.From+">"+l.To+":"+l.Kind] = l.Certainty
	}
	wantLinks := map[string]string{
		"f2>r1:http":                   "static",
		"r1>tSRC_BE:pays:read":         "name_match", // getPay is matched by name on the route's lines
		"r1>tSRC_BE:logs:unknown":      "name_match",
		"r2>tSRC_BE:pays:write":        "name_match",
		"r2>tSRC_BE:logs:write":        "name_match",
		"r3>tSRC_AUTH:users:read":      "static",
		"tSRC_BE:logs>tSRC_BE:pays:fk": "static",
	}
	if !reflect.DeepEqual(links, wantLinks) {
		t.Errorf("links\n%v\nwant\n%v", links, wantLinks)
	}
	if len(v.Lanes) != 2 || v.Lanes[0].Name != "결제" || v.Lanes[0].APIs != 2 || v.Lanes[0].Tables != 2 || !v.Lanes[0].Open ||
		v.Lanes[1].Name != "영역 없음" || !v.Lanes[1].Open {
		t.Errorf("lanes %+v", v.Lanes)
	}
	tot := v.Totals
	if tot.Screens != 1 || tot.APIs != 3 || tot.Tables != 3 || tot.HTTP != 1 || tot.Writes != 2 || tot.Reads != 2 || tot.Unknown != 1 || tot.FKs != 1 {
		t.Errorf("totals %+v", tot)
	}
	for _, b := range v.Boxes {
		switch b.ID {
		case "tSRC_BE:pays":
			if !reflect.DeepEqual(b.Columns, []string{"id", "visit_id", "amount"}) || !reflect.DeepEqual(b.Marks, []string{MarkPK, MarkNotNull, ""}) ||
				b.ColumnCount != 4 || b.File != "src/schema.ts:4" {
				t.Errorf("pays box %+v", b)
			}
		case "tSRC_BE:logs":
			if !reflect.DeepEqual(b.Marks, []string{MarkPK, MarkFK, MarkFK}) {
				t.Errorf("logs marks %v", b.Marks)
			}
		case "c:api:C_BE":
			r := b.Rows[0]
			if r.Label != "GET /v1/pay/:id" || r.File != "src/pay/routes.ts:4" || r.Trace != (ErdStart{"route", "shop-backend:GET /v1/pay/:id"}) {
				t.Errorf("api row %+v", r)
			}
		case "c:screen:C_FE":
			if len(b.Rows) != 1 || b.Rows[0].Trace != (ErdStart{"file", "shop-frontend:src/pages/Page.vue"}) || b.Component != "C_FE" {
				t.Errorf("screen box %+v", b)
			}
		}
	}
	again, err := Relation(ctx, f.db, "system")
	if err != nil || !reflect.DeepEqual(again.Boxes, v.Boxes) || !reflect.DeepEqual(again.Links, v.Links) {
		t.Errorf("not deterministic: %v", err)
	}
}

func TestRelationScope(t *testing.T) {
	f := erdFixture(t)
	v, err := Relation(ctx, f.db, "component:C_AUTH")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Boxes) != 2 || len(v.Lanes) != 1 || v.Lanes[0].ID != NoLane || !v.Lanes[0].Open || v.Scope != "component:C_AUTH" {
		t.Errorf("auth component: lanes %+v boxes %+v", v.Lanes, v.Boxes)
	}
	// The table lane: pays and logs are used by A_PAY's APIs. Its scope
	// keeps the screen calling them, not the auth API.
	v, err = Relation(ctx, f.db, "area:A_PAY")
	if err != nil {
		t.Fatal(err)
	}
	if v.Totals.APIs != 2 || v.Totals.Screens != 1 || v.Totals.Tables != 2 || len(v.Lanes) != 1 || !v.Lanes[0].Open {
		t.Errorf("area: totals %+v lanes %+v", v.Totals, v.Lanes)
	}
	for scope, want := range map[string]error{"area:nope": ErrNotFound, "component:nope": ErrNotFound, "lane:x": ErrBadScope, "area:": ErrBadScope} {
		if _, err := Relation(ctx, f.db, scope); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", scope, err, want)
		}
	}
}

func TestRelationFoldsBigSystems(t *testing.T) {
	b := &erdBuilder{ix: &index{comps: map[string]*component{}, areas: map[string]*area{}}}
	out := ERD{Lanes: []ErdLane{{ID: "a"}, {ID: NoLane}}, Totals: ErdTotals{APIs: erdOpenAPIs + 1}}
	b.openLanes(&out, "system", "")
	if out.Lanes[0].Open || out.Lanes[1].Open {
		t.Errorf("past %d APIs every lane starts folded: %+v", erdOpenAPIs, out.Lanes)
	}
	out.Totals.APIs = erdOpenAPIs
	b.openLanes(&out, "system", "")
	if !out.Lanes[0].Open || !out.Lanes[1].Open {
		t.Errorf("up to %d APIs every lane starts open: %+v", erdOpenAPIs, out.Lanes)
	}
}

// A table goes to the area of the APIs using it, not to that of the shared
// folder declaring it (a schema file in a lib folder).
func TestRelationTableFollowsAPIs(t *testing.T) {
	f := erdFixture(t)
	run(t, f.db, `INSERT INTO areas (id, workspace_id, name) VALUES ('A_LIB', 'WS', '공통')`)
	run(t, f.db, `UPDATE components SET area_id = 'A_LIB' WHERE id = 'C_BE_ROOT'`)
	v, err := Relation(ctx, f.db, "")
	if err != nil {
		t.Fatal(err)
	}
	lanes := map[string]string{}
	for _, b := range v.Boxes {
		if b.Col == "table" {
			lanes[b.ID] = b.Lane
		}
	}
	want := map[string]string{"tSRC_BE:pays": "A_PAY", "tSRC_BE:logs": "A_PAY", "tSRC_AUTH:users": NoLane}
	if !reflect.DeepEqual(lanes, want) {
		t.Errorf("table lanes %v, want %v", lanes, want)
	}
}
