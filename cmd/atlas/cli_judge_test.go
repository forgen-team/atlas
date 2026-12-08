package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/store"
)

// TestJudgeCLI goes through the queue with fake judgments (승인, 버림 + 메모,
// 되돌리기, 모르겠음, 끝) and round-trips the export.
func TestJudgeCLI(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir()}
	var out bytes.Buffer
	if err := runCLI(cfg, []string{"ws", "create", "acme"}, &out); err != nil {
		t.Fatal(err)
	}
	dbs, _ := filepath.Glob(filepath.Join(cfg.DataDir, "workspaces", "*.db"))
	if len(dbs) != 1 {
		t.Fatalf("workspace db: %v", dbs)
	}
	st, err := store.Open(dbs[0])
	if err != nil {
		t.Fatal(err)
	}
	wsID := strings.TrimSuffix(filepath.Base(dbs[0]), ".db")
	for i := range 3 {
		if _, err := st.DB().Exec(`INSERT INTO policy_candidates (id, workspace_id, snapshot_group, signals_json, score, input_hash, state, kind, cand_key, title)
			VALUES (?, ?, 'g', '[]', ?, 'h', 'live', 'policy', ?, ?)`, fmt.Sprint("P", i), wsID, float64(10-i), fmt.Sprint("k", i), fmt.Sprint("규칙 ", i)); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.Close()

	judgeStdin = strings.NewReader("a\nx 조건만 있음\nz\ns\nq\n")
	t.Cleanup(func() { judgeStdin = os.Stdin })
	out.Reset()
	if err := runCLI(cfg, []string{"judge", "acme", "--kind", "policy"}, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"[1/3] 정책 후보", "승인 저장", "버림 저장", "되돌렸습니다", "모르겠음 저장", "정책 후보: 2 / 3", "승인 1 · 버림 0 · 모르겠음 1"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}

	file := filepath.Join(t.TempDir(), "g.json")
	out.Reset()
	if err := runCLI(cfg, []string{"judge", "acme", "--export", file}, &out); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(file)
	if !strings.Contains(string(data), `"verdict": "confirmed"`) || strings.Contains(string(data), "규칙") {
		t.Fatalf("export: %s", data)
	}
	out.Reset()
	if err := runCLI(cfg, []string{"judge", "acme", "--import", file}, &out); err != nil || !strings.Contains(out.String(), "추가 0 · 건너뜀 2") {
		t.Fatalf("import: %v %s", err, out.String())
	}
	if err := runCLI(cfg, []string{"judge", "acme", "--kind", "card"}, &out); err == nil {
		t.Fatal("unknown kind accepted")
	}
}
