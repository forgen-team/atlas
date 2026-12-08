package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/workspace"
)

// gitRepo makes a repository with one commit at dir.
func gitRepo(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.ts"), []byte("export const a = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return realPath(dir)
}

func TestParseInit(t *testing.T) {
	o, err := parseInit([]string{"~/a", "--no-open", "~/b", "--exclude", "x-*", "--name", "acme", "--exclude=old/*"})
	if err != nil {
		t.Fatal(err)
	}
	want := initOptions{roots: []string{"~/a", "~/b"}, name: "acme", excludes: []string{"x-*", "old/*"}, noOpen: true}
	if !reflect.DeepEqual(o, want) {
		t.Fatalf("got %+v", o)
	}
	for _, bad := range [][]string{{}, {"--no-open"}, {"a", "--bogus"}, {"a", "--exclude", "["}} {
		if _, err := parseInit(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestInitIdempotent(t *testing.T) {
	root := filepath.Join(t.TempDir(), "acme")
	gitRepo(t, filepath.Join(root, "web"))
	gitRepo(t, filepath.Join(root, "team", "api"))
	gitRepo(t, filepath.Join(root, "old-tool"))
	if out, err := exec.Command("git", "init", "-q", filepath.Join(root, "empty")).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	cfg := config.Config{DataDir: t.TempDir()}
	t.Cleanup(func() { afterCLI = nil })
	initOnce := func() string {
		t.Helper()
		var out bytes.Buffer
		if err := runCLI(cfg, []string{"init", root, "--no-open", "--exclude", "old-*"}, &out); err != nil {
			t.Fatalf("init: %v\n%s", err, out.String())
		}
		return out.String()
	}
	first := initOnce()
	for _, want := range []string{"[1/7] 저장소 찾기 … 2개 (--exclude 로 1개 뺐어요) (커밋이 없어 뺐어요: empty)", "acme 만들었어요", "새로 2 · 이미 있음 0", "스냅샷 2 (그대로 0)",
		"정책 후보", "끝났어요", "화면: `atlas --data-dir " + cfg.DataDir + "` 를 실행한 뒤 http://127.0.0.1:4720/?ws="} {
		if !strings.Contains(first, want) {
			t.Errorf("first run lacks %q:\n%s", want, first)
		}
	}
	if afterCLI != nil {
		t.Error("--no-open still opens the UI")
	}
	second := initOnce()
	for _, want := range []string{"acme 이미 있어요 — 이어서 해요", "새로 0 · 이미 있음 2", "스냅샷 2 (그대로 2)", "system 카드 2 (그대로)", "질문 0 (그대로)"} {
		if !strings.Contains(second, want) {
			t.Errorf("second run lacks %q:\n%s", want, second)
		}
	}
	srcs, own := initSources(t, cfg, "acme")
	if len(srcs) != 2 || own != 0 {
		t.Fatalf("sources %v, graph/policy jobs init queued itself %d (the extract chain queues them)", srcs, own)
	}
}

func TestInitStepFailureResumes(t *testing.T) {
	root := filepath.Join(t.TempDir(), "acme")
	gitRepo(t, filepath.Join(root, "web"))
	cfg := config.Config{DataDir: t.TempDir()}
	steps := initSteps
	t.Cleanup(func() { initSteps = steps; afterCLI = nil })
	broken := append([]initStep{}, steps[:4]...)
	broken = append(broken, initStep{"코드 읽기", func(context.Context, *initRun) (string, error) { return "", errors.New("디스크가 꽉 찼어요") }})
	initSteps = broken
	var out bytes.Buffer
	err := runCLI(cfg, []string{"init", root, "--no-open"}, &out)
	if err == nil || !strings.Contains(out.String(), "실패했어요\n      디스크가 꽉 찼어요") || !strings.Contains(out.String(), "이어서 해요") ||
		strings.Contains(out.String(), "끝났어요") {
		t.Fatalf("failure: %v\n%s", err, out.String())
	}
	initSteps = steps
	out.Reset()
	if err := runCLI(cfg, []string{"init", root, "--no-open"}, &out); err != nil {
		t.Fatalf("resume: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "이미 있음 1") || !strings.Contains(out.String(), "그대로 1") || !strings.Contains(out.String(), "끝났어요") {
		t.Fatalf("resume did not pick up:\n%s", out.String())
	}

	out.Reset()
	if err := runCLI(cfg, []string{"init", t.TempDir(), "--no-open"}, &out); err == nil || !strings.Contains(out.String(), "git 저장소를 찾지 못했어요") {
		t.Fatalf("empty folder: %v\n%s", err, out.String())
	}
}

func TestInitOpensUI(t *testing.T) {
	root := gitRepo(t, filepath.Join(t.TempDir(), "solo"))
	cfg := config.Config{DataDir: t.TempDir()}
	t.Cleanup(func() { afterCLI = nil; openPath = "" })
	var out bytes.Buffer
	if err := runCLI(cfg, []string{"init", root, "--name", "mine"}, &out); err != nil {
		t.Fatalf("init: %v\n%s", err, out.String())
	}
	if afterCLI == nil || !strings.Contains(out.String(), "mine 만들었어요") || strings.Contains(out.String(), "를 실행한 뒤") {
		t.Fatalf("UI not scheduled:\n%s", out.String())
	}
}

// initSources lists the workspace's git sources and counts the jobs init queued itself.
func initSources(t *testing.T, cfg config.Config, name string) ([]git.Source, int) {
	t.Helper()
	app, err := openApp(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	m := workspace.NewManager(cfg.DataDir, app, jobHandlers(cfg.DataDir), 1)
	defer m.Close()
	ws, err := m.Open(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	list, err := git.List(context.Background(), ws.DB())
	if err != nil {
		t.Fatal(err)
	}
	var own int
	if err := ws.DB().QueryRow(`SELECT COUNT(*) FROM jobs WHERE input_hash LIKE 'init:%'`).Scan(&own); err != nil {
		t.Fatal(err)
	}
	return list, own
}

func TestQuietMigrations(t *testing.T) {
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })
	restore := quietMigrations()
	log.Printf("applied migration: 001_init.sql")
	log.Printf("narrate: journeys of 01X are not narrated after collection (disabled)")
	log.Printf("job failed")
	restore()
	log.Printf("applied migration: 002.sql")
	if got := buf.String(); strings.Contains(got, "001_init") || strings.Contains(got, "narrated") || !strings.Contains(got, "job failed") || !strings.Contains(got, "002.sql") {
		t.Fatalf("log %q", got)
	}
}

// Folders under the root that hold no repository are named, one line each,
// with the reason (R4-S6): before, init only showed the number it found.
func TestInitNamesSkippedFolders(t *testing.T) {
	root := filepath.Join(t.TempDir(), "acme")
	gitRepo(t, filepath.Join(root, "web"))
	if err := os.MkdirAll(filepath.Join(root, "notgit", "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "wt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "wt", ".git"), []byte("gitdir: /elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	steps := initSteps
	t.Cleanup(func() { initSteps = steps })
	initSteps = steps[:1]
	withLang(t, i18n.English)
	var out bytes.Buffer
	if err := runCLI(config.Config{DataDir: t.TempDir()}, []string{"init", root, "--no-open"}, &out); err != nil {
		t.Fatalf("init: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{
		"[1/1] Find repositories … 1 (",
		"\n      skipped notgit: no git repository in it (looked 3 levels down)\n",
		"\n      skipped wt: a worktree or submodule checkout (.git is a file)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, ".cache") || strings.Contains(got, "skipped web") {
		t.Errorf("hidden folders and repositories are not skipped folders:\n%s", got)
	}
}
