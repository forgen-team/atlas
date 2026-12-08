package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/prreview"
)

var updateReview = flag.Bool("update-review", false, "rewrite testdata/review-pr.*.golden.md")

func TestParseReviewPRArgs(t *testing.T) {
	o, err := parseReviewPRArgs([]string{"--base", "origin/main", "--head", "abc", "--format", "json", "--lang", "en", "--hide-card-titles", "--source", "api", "--max", "5"})
	if err != nil || o.base != "origin/main" || o.head != "abc" || o.format != "json" || o.lang != "en" || !o.hideTitles || o.source != "api" || o.max != 5 || o.summary {
		t.Fatalf("%+v %v", o, err)
	}
	if o, err := parseReviewPRArgs([]string{"--pr", "#12"}); err != nil || o.pr != 12 || o.format != "md" || o.lang != "ko" {
		t.Fatalf("pr: %+v %v", o, err)
	}
	t.Setenv("ATLAS_REVIEW_HIDE_CARD_TITLES", "true")
	if o, _ := parseReviewPRArgs([]string{"--pr", "3"}); !o.hideTitles {
		t.Error("env setting ignored")
	}
	for _, bad := range [][]string{{}, {"--base", "a"}, {"--base", "a", "--head", "b", "--pr", "1"}, {"--pr", "x"}, {"--pr", "1", "--format", "html"},
		{"--pr", "1", "--lang", "fr"}, {"--pr", "1", "--what"}} {
		if _, err := parseReviewPRArgs(bad); !errors.Is(err, errUsage) {
			t.Errorf("%v accepted", bad)
		}
	}
}

// reviewRepo makes a repository with a base commit and a change on top:
// pay.ts changes (its spec does not), fee.ts is new without a test, and
// controller.ts calls pay.ts.
func reviewRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "shop")
	write := func(files map[string]string) {
		for p, body := range files {
			full := filepath.Join(dir, p)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	gitDo := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Kim", "GIT_AUTHOR_EMAIL=kim@example.com", "GIT_COMMITTER_NAME=Kim", "GIT_COMMITTER_EMAIL=kim@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write(map[string]string{
		"src/pay.ts":        "export function refund(amount: number, paid: number) {\n  if (amount > paid) throw new Error('too large')\n  return amount\n}\n",
		"src/pay.spec.ts":   "import { refund } from './pay'\ntest('refund', () => expect(refund(1, 2)).toBe(1))\n",
		"src/controller.ts": "import { refund } from './pay'\nexport function handle() {\n  return refund(1, 2)\n}\n",
	})
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitDo("init", "-q", "-b", "main")
	gitDo("add", "-A")
	gitDo("commit", "-q", "-m", "base")
	write(map[string]string{
		"src/pay.ts": "export function refund(amount: number, paid: number) {\n  if (amount > paid * 2) throw new Error('SECRET_LIMIT')\n  return amount\n}\n",
		"src/fee.ts": "export const FEE_RATE = 0.031\n",
	})
	gitDo("checkout", "-q", "-b", "feature")
	gitDo("add", "-A")
	gitDo("commit", "-q", "-m", "change")
	return realPath(dir)
}

// TestReviewPRCommand runs init → review-pr on a real repository and keeps
// the comment as a golden file (card ids normalised).
func TestReviewPRCommand(t *testing.T) {
	t.Setenv("ATLAS_LLM_PROVIDER", "none")
	t.Setenv("ATLAS_LLM_CLAUDE_BIN", "/usr/bin/false")
	repo := reviewRepo(t)
	cfg := config.Config{DataDir: t.TempDir()}
	t.Cleanup(func() { afterCLI = nil })
	var out bytes.Buffer
	if err := runCLI(cfg, []string{"init", repo, "--name", "shop", "--no-open"}, &out); err != nil {
		t.Fatalf("init: %v\n%s", err, out.String())
	}
	ids := regexp.MustCompile("카드 `[0-9A-Z]{10}`|card `[0-9A-Z]{10}`")
	for _, lang := range []string{"ko", "en"} {
		out.Reset()
		if err := runCLI(cfg, []string{"review-pr", "shop", "--base", "main", "--head", "feature", "--lang", lang}, &out); err != nil {
			t.Fatalf("review-pr: %v\n%s", err, out.String())
		}
		got := ids.ReplaceAllString(out.String(), "카드 `ID`")
		if !strings.HasPrefix(got, prreview.Marker) {
			t.Errorf("%s: no marker", lang)
		}
		for _, leak := range []string{"SECRET_LIMIT", "paid * 2", "0.031", "throw"} {
			if strings.Contains(got, leak) {
				t.Errorf("%s: comment carries code %q:\n%s", lang, leak, got)
			}
		}
		file := filepath.Join("testdata", "review-pr."+lang+".golden.md")
		if *updateReview {
			if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s differs from %s (go test ./cmd/atlas -run TestReviewPRCommand -update-review):\n%s", lang, file, got)
		}
	}
	out.Reset()
	if err := runCLI(cfg, []string{"review-pr", "shop", "--base", "main", "--head", "feature", "--format", "json", "--hide-card-titles"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"version": 1`) || strings.Contains(out.String(), `"title"`) {
		t.Errorf("json:\n%s", out.String())
	}
}

func TestPRRefsFromGh(t *testing.T) {
	repo := reviewRepo(t)
	head, err := exec.Command("git", "-C", repo, "rev-parse", "feature").Output()
	if err != nil {
		t.Fatal(err)
	}
	old := ghRunner
	t.Cleanup(func() { ghRunner = old })
	var asked []string
	ghRunner = func(_ context.Context, dir string, args ...string) ([]byte, error) {
		asked = append([]string{dir}, args...)
		return []byte(`{"baseRefName":"main","headRefOid":"` + strings.TrimSpace(string(head)) + `"}`), nil
	}
	base, h, err := prRefs(context.Background(), repo, 7)
	if err != nil || base != "refs/heads/main" || h != strings.TrimSpace(string(head)) {
		t.Fatalf("%s %s %v", base, h, err)
	}
	if strings.Join(asked[1:], " ") != "pr view 7 --json baseRefName,headRefOid" || asked[0] != repo {
		t.Errorf("gh called as %v", asked)
	}
	ghRunner = func(context.Context, string, ...string) ([]byte, error) {
		return []byte(`{"baseRefName":"main","headRefOid":"1111111111111111111111111111111111111111"}`), nil
	}
	if _, _, err := prRefs(context.Background(), repo, 7); err == nil || !strings.Contains(err.Error(), "pull/7/head") {
		t.Errorf("unfetched head: %v", err)
	}
}

// An empty diff (same commit, or a head already in the base) is not an error:
// a notice on stderr, nothing on stdout, exit 0 (R4-S5).
func TestReviewPREmptyDiff(t *testing.T) {
	t.Setenv("ATLAS_LLM_PROVIDER", "none")
	t.Setenv("ATLAS_LLM_CLAUDE_BIN", "/usr/bin/false")
	repo := reviewRepo(t)
	cfg := config.Config{DataDir: t.TempDir()}
	t.Cleanup(func() { afterCLI = nil })
	var out bytes.Buffer
	if err := runCLI(cfg, []string{"init", repo, "--name", "shop", "--no-open"}, &out); err != nil {
		t.Fatalf("init: %v\n%s", err, out.String())
	}
	errW := noticeOut
	t.Cleanup(func() { noticeOut = errW })
	withLang(t, i18n.English)
	for _, refs := range [][2]string{{"HEAD", "HEAD"}, {"feature", "main"}} {
		var notice bytes.Buffer
		noticeOut = &notice
		out.Reset()
		if err := runCLI(cfg, []string{"review-pr", "shop", "--base", refs[0], "--head", refs[1]}, &out); err != nil {
			t.Fatalf("%v: %v\n%s", refs, err, out.String())
		}
		want := "No changes between " + refs[0] + " and " + refs[1] + " — nothing to review.\n"
		if out.Len() != 0 || notice.String() != want {
			t.Errorf("%v: stdout %q, stderr %q (want %q)", refs, out.String(), notice.String(), want)
		}
	}
}
