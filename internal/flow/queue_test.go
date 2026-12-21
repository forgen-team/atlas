package flow

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

// queueFixture adds to the makers fixture a message hand-off: a route
// sending a message (hook-route.ts → send.ts), a consumer a deploy file
// declares as a handler (consumer.ts: handler → process → syncPay) that
// imports only the message's type from send.ts, and a dead-letter handler
// (dlq.ts, declared too) importing the same type and calling the consumer's
// process.
func queueFixture(t *testing.T) *sql.DB {
	db := makersFixture(t)
	files := []struct {
		id         int64
		path, lang string
		text       string
	}{
		{61, "src/queue/hook-route.ts", "ts", ""},
		{62, "src/queue/send.ts", "ts", ""},
		{63, "src/queue/consumer.ts", "ts", ""},
		{64, "src/queue/dlq.ts", "ts", ""},
		{65, "src/queue/functions.yml", "yaml", "consume:\n  handler: './src/queue/consumer.handler'\n  events:\n    - sqs: x\nredrive:\n  handler: src/queue/dlq.handler\n"},
	}
	for _, f := range files {
		run(t, db, `INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAP_SRC_BE', ?, ?, 10, ?)`, f.id, f.path, f.lang, fmt.Sprint("h", f.id))
		run(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("h", f.id), f.text)
	}
	syms := []struct {
		id, file   int64
		name, kind string
	}{
		{611, 61, "hookRoute", "function"}, {621, 62, "send", "function"}, {622, 62, "Msg", "interface"},
		{631, 63, "process", "function"}, {632, 63, "handler", "const"}, {641, 64, "handler", "const"},
	}
	for _, s := range syms {
		var fp string
		for _, f := range files {
			if f.id == s.file {
				fp = f.path
			}
		}
		run(t, db, `INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, ?, ?, ?, ?, 1, 5, 1, 'x')`, s.id, s.file, s.kind, s.name, fp+"#"+s.name)
	}
	edge := func(fromFile, fromSym, toFile, toSym int64, kind, detail string) {
		run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', NULLIF(?, 0), ?, NULLIF(?, 0), ?, ?, 'static', 1, ?)`,
			fromSym, fromFile, toSym, toFile, kind, detail)
	}
	edge(61, 611, 62, 621, "call_resolved", `{}`)
	edge(63, 631, 32, 302, "call_resolved", `{}`)
	edge(63, 632, 63, 631, "call_resolved", `{}`)
	edge(64, 641, 63, 631, "call_resolved", `{}`)
	edge(63, 0, 62, 0, "import", `{"names":["Msg"],"typeOnly":true}`)
	edge(64, 0, 62, 0, "import", `{"names":["Msg"],"typeOnly":true}`)
	return db
}

func TestMakersAcrossQueue(t *testing.T) {
	db := queueFixture(t)
	tr, err := TraceFeature(ctx, db, "", "shop-backend:POST /v1/pay", 3)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Makers(ctx, db, tr, 10, func(p string) bool { return strings.HasPrefix(p, "scripts/") })
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, p := range got {
		lines = append(lines, p.Label+"@"+p.Path+strings.Join(append([]string{""}, hopPaths(p.Through)...), " > "))
	}
	// the consumer and the dead-letter handler are ways in of their own; the
	// route sending the consumer's messages is reached through the queue
	want := []string{
		"onHook@src/hook/webhook.ts",
		"work@src/import/worker.ts > src/import/sync.ts",
		"handler@src/queue/consumer.ts > src/import/sync.ts",
		"handler@src/queue/dlq.ts > src/queue/consumer.ts > src/import/sync.ts",
		"hookRoute@src/queue/hook-route.ts > src/queue/send.ts > src/queue/consumer.ts > src/import/sync.ts",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("makers\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

func TestConsumers(t *testing.T) {
	db := queueFixture(t)
	tr := Trace{Steps: []Step{{ID: "h", Kind: "handler", Ref: "s611"}}}
	got, err := Consumers(ctx, db, tr, 4)
	if err != nil {
		t.Fatal(err)
	}
	// the declared consumer of send.ts's message, by its entry; not the
	// dead-letter handler handing its messages to the consumer
	if len(got) != 1 || got[0].Label != "handler" || got[0].Path != "src/queue/consumer.ts" || got[0].Via != "send" || strings.Join(hopPaths(got[0].Through), ",") != "src/import/sync.ts" || got[0].Through[0].Label != "syncPay" {
		t.Fatalf("consumers %+v", got)
	}
	// a chain sending nothing has none
	if got, _ := Consumers(ctx, db, Trace{Steps: []Step{{ID: "h", Kind: "handler", Ref: "s302"}}}, 4); len(got) != 0 {
		t.Fatalf("no sends: %+v", got)
	}
}

func TestHandlerLine(t *testing.T) {
	for in, want := range map[string]string{
		"  handler: './src/community/workers/booking-ingest.handler'": "src/community/workers/booking-ingest",
		"handler: src/a/b.main":           "src/a/b",
		`    Handler: "dist/x/y.handle"`:  "dist/x/y",
		"  handler: index.handler # note": "",
	} {
		m := handlerLine.FindStringSubmatch(in)
		got := ""
		if m != nil {
			got = m[1]
		}
		if got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}

func hopPaths(hops []Hop) []string {
	var out []string
	for _, h := range hops {
		out = append(out, h.Path)
	}
	return out
}
