package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"unicode"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/workspace"
	"github.com/forgen-team/atlas/migrations"
)

func TestCLIConsentAndEgress(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir()}
	var out bytes.Buffer
	if err := runCLI(cfg, []string{"ws", "create", "acme"}, &out); err != nil {
		t.Fatal(err)
	}
	if err := runCLI(cfg, []string{"llm", "consent", "acme"}, &out); !errors.Is(err, egress.ErrNoProvider) {
		t.Fatalf("consent with provider none: %v", err)
	}
	setProvider(t, cfg.DataDir, "acme")
	out.Reset()
	if err := runCLI(cfg, []string{"llm", "consent", "acme", "--by", "tester", "--yes"}, &out); err != nil || !strings.Contains(out.String(), "동의 기록") {
		t.Fatalf("consent: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := runCLI(cfg, []string{"egress", "acme", "--from", "2026-11-01"}, &out); err != nil || !strings.HasPrefix(out.String(), "아직 밖으로 보낸 것이 없습니다") {
		t.Fatalf("egress: %v\n%s", err, out.String())
	}
	if err := runCLI(cfg, []string{"egress", "acme", "--from", "11/01"}, &out); err == nil {
		t.Fatal("bad date accepted")
	}
	if err := runCLI(cfg, []string{"llm", "consent", "acme", "--revoke"}, &out); err != nil {
		t.Fatal(err)
	}
}

func setProvider(t *testing.T, dataDir, ws string) {
	t.Helper()
	ctx := context.Background()
	app, err := store.Open(dataDir + "/atlas.db")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := app.Migrate(ctx, migrations.Files); err != nil {
		t.Fatal(err)
	}
	m := workspace.NewManager(dataDir, app, nil, 1)
	defer m.Close()
	w, err := m.Open(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	s := egress.Defaults()
	s.Provider = llm.ProviderClaudeCLI
	if err := egress.Save(ctx, w.DB(), s); err != nil {
		t.Fatal(err)
	}
}

// TestCLIConsentNeedsYes: the preview alone records nothing; only y/yes does
// (B5: answering n used to record consent anyway).
func TestCLIConsentNeedsYes(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir()}
	var out bytes.Buffer
	if err := runCLI(cfg, []string{"ws", "create", "acme"}, &out); err != nil {
		t.Fatal(err)
	}
	setProvider(t, cfg.DataDir, "acme")
	defer func(in io.Reader) { consentInput = in }(consentInput)
	for _, tc := range []struct {
		answer string
		want   bool
	}{{"n\n", false}, {"\n", false}, {"", false}, {"no\n", false}, {"yess\n", false}, {"Y\n", true}, {" YES \n", true}} {
		if err := runCLI(cfg, []string{"llm", "consent", "acme", "--revoke"}, io.Discard); err != nil {
			t.Fatal(err)
		}
		consentInput = strings.NewReader(tc.answer)
		out.Reset()
		err := runCLI(cfg, []string{"llm", "consent", "acme", "--by", "tester"}, &out)
		if got := consentRecorded(t, cfg.DataDir, "acme"); got != tc.want {
			t.Fatalf("answer %q: recorded=%v, want %v (err %v)\n%s", tc.answer, got, tc.want, err, out.String())
		}
		if tc.want != (err == nil) || (!tc.want && !errors.Is(err, errNotConsented)) {
			t.Fatalf("answer %q: err %v", tc.answer, err)
		}
		if !strings.Contains(out.String(), "[y/N]") {
			t.Fatalf("answer %q: no question asked:\n%s", tc.answer, out.String())
		}
	}
}

func consentRecorded(t *testing.T, dataDir, ws string) bool {
	t.Helper()
	ctx := context.Background()
	app, err := store.Open(dataDir + "/atlas.db")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	m := workspace.NewManager(dataDir, app, nil, 1)
	defer m.Close()
	w, err := m.Open(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	c, err := egress.LoadConsent(ctx, w.DB())
	if err != nil {
		t.Fatal(err)
	}
	return c != nil
}

// TestCLILlmEnglish: in English, `llm status`, `llm consent` and `egress`
// print no Korean — the server's Korean reasons and the claude CLI destination
// (kept in Korean for consent) are worded by the CLI.
func TestCLILlmEnglish(t *testing.T) {
	withLang(t, i18n.English)
	hangul := func(s string) bool {
		return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Hangul, r) }) >= 0
	}
	cfg := config.Config{DataDir: t.TempDir()}
	var out bytes.Buffer
	if err := runCLI(cfg, []string{"ws", "create", "acme"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	setProvider(t, cfg.DataDir, "acme")
	steps := [][]string{
		{"llm", "consent", "acme", "--by", "tester", "--yes"},
		{"egress", "acme"},
		{"llm", "consent", "acme", "--revoke"},
	}
	for _, args := range steps {
		if err := runCLI(cfg, args, &out); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	t.Setenv("ATLAS_LLM_PROVIDER", "none")
	if err := runCLI(cfg, []string{"llm", "status"}, &out); err != nil {
		t.Fatal(err)
	}
	if hangul(out.String()) || !strings.Contains(out.String(), "Consent recorded") || !strings.Contains(out.String(), "turned off by the environment variable") {
		t.Fatalf("English output:\n%s", out.String())
	}
	if hangul(errNotConsented.Error()) {
		t.Fatal(errNotConsented.Error())
	}

	// Each claude CLI problem has its own words.
	for code, want := range map[string]string{llm.CLIErrNotFound: "not found", llm.CLIErrUnreadable: "could not read", llm.CLIErrSignedOut: "not signed in"} {
		st := egress.StatusReport{ClaudeCLI: llm.CLIStatus{Installed: code != llm.CLIErrNotFound, ErrorCode: code, Error: "한국어 사유"},
			Providers: []egress.ProviderInfo{{Name: llm.ProviderClaudeCLI, Destination: "Anthropic — 로컬 claude CLI(개인 Claude 구독) 경유", Reason: "한국어 사유"}}}
		var b bytes.Buffer
		if err := printStatus(st, &b); err != nil {
			t.Fatal(err)
		}
		if hangul(b.String()) || !strings.Contains(b.String(), want) {
			t.Errorf("%s:\n%s", code, b.String())
		}
	}
}
