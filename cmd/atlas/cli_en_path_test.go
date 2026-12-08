package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/i18n"
)

// TestFirstPathEnglish: in English the commands of the README's first steps —
// source, sync, history (run and read), narrate (run, preview, runs) and pull
// with nothing to pull — print no Korean.
func TestFirstPathEnglish(t *testing.T) {
	withLang(t, i18n.English)
	t.Setenv("ATLAS_LLM_PROVIDER", "none")
	repo := gitRepo(t, filepath.Join(t.TempDir(), "web"))
	cfg := config.Config{DataDir: t.TempDir()}
	var out bytes.Buffer
	steps := [][]string{
		{"ws", "create", "acme"},
		{"source", "add-git", "acme", repo},
		{"sync", "acme"},
		{"history", "acme"},
		{"history", "acme", "--people"},
		{"history", "acme", "--hotspots", "5"},
		{"history", "acme", "--owners", "a.ts"},
		{"history", "acme", "--couplings", "a.ts"},
		{"narrate", "acme"},
		{"narrate", "acme", "--preview"},
		{"narrate", "acme", "--runs"},
		{"pull", "acme"},
	}
	for _, args := range steps {
		if err := runCLI(cfg, args, &out); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out.String())
		}
	}
	if err := runCLI(cfg, []string{"source", "add", "acme", "github"}, &out); err == nil || strings.IndexFunc(err.Error(), isHangul) >= 0 {
		t.Errorf("source add without --token-env: %v", err)
	}
	if i := strings.IndexFunc(out.String(), isHangul); i >= 0 {
		t.Fatalf("Korean in English output at %q:\n%s", out.String()[max(0, i-40):min(len(out.String()), i+40)], out.String())
	}
	for _, want := range []string{"Repository\tCommits", "(off — provider none", "No external sources to pull."} {
		if !strings.Contains(strings.ReplaceAll(out.String(), "  ", "\t"), want) && !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}

func isHangul(r rune) bool { return unicode.Is(unicode.Hangul, r) }

// TestCheckCommandsEnglish: in English the check commands — audit, judge
// (progress), ask without an LLM and rules — print no Korean.
func TestCheckCommandsEnglish(t *testing.T) {
	withLang(t, i18n.English)
	t.Setenv("ATLAS_LLM_PROVIDER", "none")
	repo := gitRepo(t, filepath.Join(t.TempDir(), "web"))
	cfg := config.Config{DataDir: t.TempDir()}
	var setup bytes.Buffer
	for _, args := range [][]string{{"ws", "create", "acme"}, {"source", "add-git", "acme", repo}, {"sync", "acme"}} {
		if err := runCLI(cfg, args, &setup); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, setup.String())
		}
	}
	var out bytes.Buffer
	for _, args := range [][]string{
		{"audit", "acme"},
		{"judge", "acme", "--progress"},
		{"ask", "acme", "how does login work?", "--no-llm", "--no-save"},
		{"rules", "acme"},
	} {
		if err := runCLI(cfg, args, &out); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out.String())
		}
	}
	if i := strings.IndexFunc(out.String(), isHangul); i >= 0 {
		t.Fatalf("Korean in English output at %q:\n%s", out.String()[max(0, i-60):min(len(out.String()), i+60)], out.String())
	}
	for _, want := range []string{"every value is an [estimate]", "location\n", "user pack folder (missing)", " related term"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}
