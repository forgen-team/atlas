package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/review"
	"github.com/forgen-team/atlas/internal/workspace"
)

func TestSeedCards(t *testing.T) {
	if !isCLI([]string{"dev", "seed-cards", "acme"}) {
		t.Fatal("dev is not routed to the CLI")
	}
	repo := t.TempDir()
	files := map[string]string{
		"src/a.ts": "// a\nexport const SESSION_TTL_MINUTES = 30;\n",
		"src/b.ts": "const MAX_RETRY = 15; // 재시도\n",
		"src/c.ts": "export const BATCH_SIZE: number = 100\n",
		"src/d.ts": "const PAGE_LIMIT = 50;\n",
	}
	for path, content := range files {
		full := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	cfg := config.Config{DataDir: t.TempDir()}
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := runCLI(cfg, args, &out)
		return out.String(), err
	}
	for _, args := range [][]string{{"ws", "create", "acme"}, {"source", "add-git", "acme", repo}} {
		if out, err := run(args...); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	if _, err := run("dev", "seed-cards", "acme"); err == nil || !strings.Contains(err.Error(), "스냅샷이 없습니다") {
		t.Errorf("seed before sync: %v", err)
	}
	if out, err := run("sync", "acme"); err != nil {
		t.Fatalf("sync: %v %s", err, out)
	}
	out, err := run("dev", "seed-cards", "acme")
	if err != nil || !strings.Contains(out, "시험 카드") {
		t.Fatalf("seed: %v %s", err, out)
	}
	counts := seededCounts(t, cfg)
	if counts.Recheck != 1 || counts.Conflicts != 1 || counts.Questions != 3 || counts.Unreviewed < 3 {
		t.Errorf("seeded queue counts = %+v", counts)
	}

	// In English the messages and the seeded cards are English.
	withLang(t, i18n.English)
	for _, args := range [][]string{{"ws", "create", "beta"}, {"source", "add-git", "beta", repo}} {
		if out, err := run(args...); err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
	if _, err := run("dev", "seed-cards", "beta"); err == nil || !strings.Contains(err.Error(), "no finished git snapshot") {
		t.Errorf("English seed before sync: %v", err)
	}
	if out, err := run("sync", "beta"); err != nil {
		t.Fatalf("sync: %v %s", err, out)
	}
	if out, err = run("dev", "seed-cards", "beta"); err != nil || !strings.Contains(out, "made ") || strings.IndexFunc(out, isHangul) >= 0 {
		t.Fatalf("English seed: %v %s", err, out)
	}
	for _, text := range seededTexts(t, cfg, "beta") {
		if strings.IndexFunc(text, isHangul) >= 0 {
			t.Errorf("Korean in an English seeded card: %q", text)
		}
	}
}

// seededTexts returns the card titles and claim texts of a workspace.
func seededTexts(t *testing.T, cfg config.Config, ref string) []string {
	t.Helper()
	app, err := openApp(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	m := workspace.NewManager(cfg.DataDir, app, nil, 1)
	defer m.Close()
	ws, err := m.Open(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := ws.DB().Query(`SELECT title FROM cards UNION ALL SELECT text FROM claims`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		t.Fatal("no seeded cards")
	}
	return out
}

func seededCounts(t *testing.T, cfg config.Config) review.Counts {
	t.Helper()
	app, err := openApp(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	m := workspace.NewManager(cfg.DataDir, app, nil, 1)
	defer m.Close()
	ws, err := m.Open(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	counts, err := review.CountAll(context.Background(), ws.DB())
	if err != nil {
		t.Fatal(err)
	}
	return counts
}
