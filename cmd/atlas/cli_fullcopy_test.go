//go:build witems

package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

// fullcopyDB makes a migrated workspace database and returns its path and a
// function to run SQL on it (the manager is closed before the CLI runs).
func fullcopyDB(t *testing.T, name string, rows ...string) string {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	app, err := store.Open(filepath.Join(dir, "atlas.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(ctx, migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dir, app, nil, 1)
	info, err := m.Create(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := m.Open(ctx, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range rows {
		if _, err := ws.DB().ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	path := m.Path(info)
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func countRows(t *testing.T, path, q string) int {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.DB().QueryRow(q).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// The recovery of 2026-12-10: the copy kept before the replace (.prev) has
// the questions asked on Witems; `fullcopy keep` puts them back into the
// current copy — a dry run changes nothing, a second run adds nothing.
func TestFullcopyKeepCLI(t *testing.T) {
	old := fullcopyDB(t, "erp",
		`INSERT INTO settings (key, value) VALUES ('fullcopy.sha256', 'a'), ('fullcopy.received_at', '2026-12-09T20:00:00.000Z')`,
		`INSERT INTO ask_threads (id, workspace_id, title, created_at) VALUES ('macT', 'w', 'mac', '2026-11-26T00:00:00.000Z'), ('srvT', 'w', '오늘 질문', '2026-12-10T09:30:00.000Z')`,
		`INSERT INTO llm_calls (id, point, provider, model, ok, at) VALUES ('macCall', 'ask', 'anthropic', 'm', 1, '2026-11-26T00:00:00.000Z'), ('srvCall', 'ask', 'gateway', 'm', 1, '2026-12-10T09:30:01.000Z')`,
		`INSERT INTO egress_log (id, llm_call_id, destination, evidence_ids_json, bytes, redactions_json, payload_sha256, at) VALUES (1, 'macCall', 'api', '[]', 1, '[]', 'h0', '2026-11-26T00:00:00.000Z'), (2, 'srvCall', 'gw', '[]', 5, '[]', 'h1', '2026-12-10T09:30:01.000Z')`,
		`INSERT INTO ask_turns (id, thread_id, question, pack_json, llm_call_id, created_at) VALUES ('srvTurn', 'srvT', '결제는?', '{}', 'srvCall', '2026-12-10T09:30:00.000Z')`,
	)
	cur := fullcopyDB(t, "erp",
		`INSERT INTO settings (key, value) VALUES ('fullcopy.sha256', 'b'), ('fullcopy.received_at', '2026-12-10T10:37:00.000Z')`,
		`INSERT INTO ask_threads (id, workspace_id, title, created_at) VALUES ('macT', 'w', 'mac', '2026-11-26T00:00:00.000Z')`,
		`INSERT INTO llm_calls (id, point, provider, model, ok, at) VALUES ('macCall', 'ask', 'anthropic', 'm', 1, '2026-11-26T00:00:00.000Z')`,
		`INSERT INTO egress_log (id, llm_call_id, destination, evidence_ids_json, bytes, redactions_json, payload_sha256, at) VALUES (1, 'macCall', 'api', '[]', 1, '[]', 'h0', '2026-11-26T00:00:00.000Z'), (2, 'macCall', 'api', '[]', 2, '[]', 'h2', '2026-11-26T00:00:01.000Z')`,
	)
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := runCLI(config.Config{DataDir: t.TempDir()}, append([]string{"fullcopy", "keep", "--from", old, "--into", cur}, args...), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	threads := `SELECT COUNT(*) FROM ask_threads`

	dry := run("--dry-run")
	for _, want := range []string{"ask_threads        1", "ask_turns          1", "llm_calls          1", "egress_log         1", "4"} {
		if !strings.Contains(dry, want) {
			t.Fatalf("dry run output lacks %q:\n%s", want, dry)
		}
	}
	if n := countRows(t, cur, threads); n != 1 {
		t.Fatalf("the dry run changed the current copy: %d threads", n)
	}

	run()
	for q, want := range map[string]int{
		threads: 2,
		`SELECT COUNT(*) FROM ask_threads WHERE id = 'srvT' AND title = '오늘 질문'`:             1,
		`SELECT COUNT(*) FROM ask_turns WHERE id = 'srvTurn' AND thread_id = 'srvT'`:         1,
		`SELECT COUNT(*) FROM egress_log`:                                                    3,
		`SELECT COUNT(*) FROM egress_log WHERE llm_call_id = 'srvCall' AND id NOT IN (1, 2)`: 1,
		`SELECT COUNT(*) FROM copy_server_rows WHERE tbl = 'ask_threads' AND key = 'srvT'`:   1,
	} {
		if n := countRows(t, cur, q); n != want {
			t.Fatalf("%s = %d, want %d", q, n, want)
		}
	}

	again := run()
	if !strings.Contains(again, " 0\n") || strings.Contains(again, "ask_threads        1") {
		t.Fatalf("a second run must carry nothing:\n%s", again)
	}
	if n := countRows(t, cur, `SELECT COUNT(*) FROM egress_log`); n != 3 {
		t.Fatalf("a second run added egress rows: %d", n)
	}
}

func TestFullcopyKeepUsage(t *testing.T) {
	for _, args := range [][]string{{"fullcopy"}, {"fullcopy", "keep"}, {"fullcopy", "keep", "--from", "a"}, {"fullcopy", "keep", "--from", "a", "--into", "a"}} {
		if err := runCLI(config.Config{DataDir: t.TempDir()}, args, &bytes.Buffer{}); err != errUsage {
			t.Errorf("%v: %v, want errUsage", args, err)
		}
	}
}
