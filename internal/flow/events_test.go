package flow

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"
)

// eventFixture adds to the makers fixture two event hand-offs a deploy file
// declares: a method publishing 'cti-ring' (ring.ts) received by a function
// whose eventBridge pattern names it (desk/functions.yml → cti-ring.ts), and
// a function publishing 'appointment-created' (appt.ts) that a rule routes
// to a queue a function reads (serverless.engine.yml → ingest.ts). A test
// publishing 'cti-ring' too sends nothing.
func eventFixture(t *testing.T) *sql.DB {
	db := makersFixture(t)
	files := []struct {
		id         int64
		path, lang string
		text       string
	}{
		{71, "src/cti/ring.ts", "ts", "export class Ring {\n  async process() {\n    const publish = () => putEvents({ source: 'crm', detailType: 'cti-ring', detail });\n  }\n}\n"},
		{72, "src/desk/cti-ring.ts", "ts", ""},
		{73, "src/desk/functions.yml", "yaml", "tRing:\n  handler: './src/desk/cti-ring.handler'\n  events:\n    - eventBridge:\n        eventBus: ${env:BUS}\n        pattern:\n          source:\n            - crm\n          detail-type:\n            - cti-ring\n"},
		{74, "src/engine/ingest.ts", "ts", ""},
		{75, "serverless.engine.yml", "yaml", "functions:\n  ingest:\n    handler: './src/engine/ingest.handler'\n    events:\n      - sqs:\n          arn: !GetAtt EventsQueue.Arn\nresources:\n  Resources:\n    EventsQueue:\n      Type: AWS::SQS::Queue\n    DeskRule:\n      Type: AWS::Events::Rule\n      Properties:\n        EventPattern:\n          detail-type:\n            - appointment-created\n        Targets:\n          - Arn: !GetAtt EventsQueue.Arn\n            Id: t\n"},
		{76, "src/appt.ts", "ts", "export async function create() {\n  await putEventsBatch([{ detailType: 'appointment-created', detail }]);\n}\n"},
		{77, "src/__tests__/ring.test.ts", "ts", "function fake() {\n  putEvents({ detailType: 'cti-ring' });\n}\n"},
	}
	for _, f := range files {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAP_SRC_BE', ?, ?, 10, ?)`, f.id, f.path, f.lang, fmt.Sprint("h", f.id))
		run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("h", f.id), f.text)
	}
	syms := []struct {
		id, file   int64
		name, kind string
		line       int
	}{
		{711, 71, "Ring", "class", 1}, {712, 71, "Ring.process", "method", 2},
		{721, 72, "handler", "const", 1}, {741, 74, "handler", "const", 1},
		{761, 76, "create", "function", 1}, {771, 77, "fake", "function", 1},
	}
	for _, s := range syms {
		var fp string
		for _, f := range files {
			if f.id == s.file {
				fp = f.path
			}
		}
		run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, ?, ?, ?, ?, ?, 1, 'x')`, s.id, s.file, s.kind, s.name, fp+"#"+s.name, s.line, s.line+3)
	}
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', 721, 72, 302, 32, 'call_resolved', 'static', 1, '{}')`)
	return db
}

func TestEventConsumers(t *testing.T) {
	db := eventFixture(t)
	// save calls a helper few call, which calls the publisher: two calls down
	run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (78, 'SNAP_SRC_BE', 'src/save.ts', 'ts', 10, 'h78')`)
	run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES ('h78', '')`)
	for _, s := range []struct {
		id   int64
		name string
	}{{781, "save"}, {782, "sendEvents"}} {
		run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, 78, 'function', ?, ?, 1, 4, 1, 'x')`, s.id, s.name, "src/save.ts#"+s.name)
	}
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', 781, 78, 782, 78, 'call_resolved', 'static', 2, '{}')`)
	run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', 782, 78, 761, 76, 'call_resolved', 'static', 3, '{}')`)
	for ref, want := range map[string]string{
		"s712": "handler@src/desk/cti-ring.ts via cti-ring",
		"s761": "handler@src/engine/ingest.ts via appointment-created",
		"s781": "handler@src/engine/ingest.ts via appointment-created",
	} {
		got, err := Consumers(ctx, db, Trace{Steps: []Step{{ID: "h", Kind: "handler", Ref: ref}}}, 4)
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, p := range got {
			lines = append(lines, p.Label+"@"+p.Path+" via "+p.Via)
		}
		if !slices.Equal(lines, []string{want}) {
			t.Errorf("%s: got %v want %s", ref, lines, want)
		}
	}
}

func TestEventSenders(t *testing.T) {
	db := eventFixture(t)
	ix, err := load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	up := ix.reverseCalls()
	for sym, want := range map[int64][]int64{721: {712}, 741: {761}} {
		got, err := ix.messageSenders(ctx, db, sym, up)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%d: got %v want %v", sym, got, want)
		}
	}
}
