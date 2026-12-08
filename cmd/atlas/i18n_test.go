package main

import (
	"bytes"
	"flag"
	"go/build/constraint"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/i18n"
)

var updateGolden = flag.Bool("update-lang", false, "rewrite testdata/lang.*.golden")

// TestMain runs the package's tests in Korean: the existing tests check the
// Korean lines word for word (they guard the Korean edition); the English
// default is checked by TestLangGolden.
func TestMain(m *testing.M) {
	i18n.SetLang(i18n.Korean)
	os.Exit(m.Run())
}

// withLang switches the output language for one (non-parallel) test.
func withLang(t *testing.T, l i18n.Lang) {
	t.Helper()
	before := i18n.Current()
	i18n.SetLang(l)
	t.Cleanup(func() { i18n.SetLang(before) })
}

// TestCatalogComplete: every entry has both texts with the same fmt verbs,
// and every key the code names (i18n.T / i18n.Errorf / a usage / an init
// step) is registered — a typo would print the bare key.
func TestCatalogComplete(t *testing.T) {
	for _, k := range i18n.Keys() {
		if m, _ := i18n.Lookup(k); m.En == "" || m.Ko == "" {
			t.Errorf("%s: en %q ko %q", k, m.En, m.Ko)
		}
	}
	for _, p := range i18n.Problems() {
		t.Error(p)
	}
	used := regexp.MustCompile(`i18n\.(?:T|Errorf)\("([^"]+)"|registerCLI\("[^"]+", "(usage\.[^"]+)"|\{"(init\.step\.[a-z_]+)"`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !inThisBuild(t, f, src) {
			continue // a build-tagged file (witems, punisher) of another build
		}
		for _, m := range used.FindAllStringSubmatch(string(src), -1) {
			key := m[1] + m[2] + m[3]
			if strings.HasSuffix(key, ".") {
				continue // a prefix joined at run time ("judge.kind." + kind)
			}
			seen++
			if _, ok := i18n.Lookup(key); !ok {
				t.Errorf("%s: key %q is not in the catalog", f, key)
			}
		}
	}
	if seen < 100 {
		t.Fatalf("found only %d keys in the code: the pattern is stale", seen)
	}
}

// inThisBuild reports whether the build constraint of a source file holds
// for this test binary (the tags it was built with).
func inThisBuild(t *testing.T, name string, src []byte) bool {
	t.Helper()
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			return true
		}
		if !constraint.IsGoBuild(line) {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return expr.Eval(func(tag string) bool { return buildTags[tag] })
	}
	return true
}

// TestUsageEnglish: in English the usage of the commands moved to the
// catalog has no Korean left (a command may still register plain text).
func TestUsageEnglish(t *testing.T) {
	withLang(t, i18n.English)
	for _, name := range []string{"ws", "sync", "init", "extract", "graph", "policy", "ask", "impact", "review-pr", "judge", "collector", "audit", "dev", "egress", "eval", "history", "llm", "mcp", "narrate", "rules", "source"} {
		u := i18n.T(cliCommands[name].usage)
		if strings.IndexFunc(u, func(r rune) bool { return unicode.Is(unicode.Hangul, r) }) >= 0 {
			t.Errorf("%s usage has Korean in English:\n%s", name, u)
		}
	}
	if h := i18n.T("history.help"); strings.IndexFunc(h, func(r rune) bool { return unicode.Is(unicode.Hangul, r) }) >= 0 {
		t.Errorf("history help has Korean in English:\n%s", h)
	}
	if !strings.HasPrefix(usageText(), "Usage:\n") {
		t.Errorf("usage header: %q", usageText()[:20])
	}
}

// TestLangGolden runs init (and sync / ws list) in each language and compares
// the output with testdata/lang.<lang>.golden (timings and ids masked).
// go test ./cmd/atlas -run TestLangGolden -update-lang rewrites them.
func TestLangGolden(t *testing.T) {
	mask := []struct {
		re   *regexp.Regexp
		with string
	}{
		{regexp.MustCompile(`\d+\.\d+(s|초)`), "T"},
		{regexp.MustCompile(`ws=[0-9A-Za-z]+`), "ws=ID"},
		{regexp.MustCompile("--data-dir [^`]+"), "--data-dir DIR"},
		// whether init waited for the graph / policy job the extract chain queued depends on timing
		{regexp.MustCompile(`(?m) \((unchanged|그대로)\) \(T\)$`), " (T)"},
	}
	for _, l := range []i18n.Lang{i18n.English, i18n.Korean} {
		t.Run(string(l), func(t *testing.T) {
			withLang(t, l)
			root := filepath.Join(t.TempDir(), "acme")
			gitRepo(t, filepath.Join(root, "web"))
			if out, err := exec.Command("git", "init", "-q", filepath.Join(root, "empty")).CombinedOutput(); err != nil {
				t.Fatalf("git init: %v %s", err, out)
			}
			cfg := config.Config{DataDir: t.TempDir()}
			t.Cleanup(func() { afterCLI = nil })
			var out bytes.Buffer
			for _, args := range [][]string{{"init", root, "--no-open"}, {"ws", "create", "empty-ws"}, {"sync", "empty-ws"}} {
				out.WriteString("$ atlas " + args[0] + "\n")
				if err := runCLI(cfg, args, &out); err != nil {
					t.Fatalf("%v: %v\n%s", args, err, out.String())
				}
			}
			got := out.String()
			got = regexp.MustCompile(`\(([0-9A-Z]{10,})\)`).ReplaceAllString(got, "(ID)")
			for _, m := range mask {
				got = m.re.ReplaceAllString(got, m.with)
			}
			path := filepath.Join("testdata", "lang."+string(l)+".golden")
			if *updateGolden {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run with -update-lang)", err)
			}
			if got != string(want) {
				t.Errorf("%s output changed:\n--- got\n%s\n--- want\n%s", l, got, want)
			}
		})
	}
}

func TestLangFlag(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--lang", "ko", "init", "x"}, "ko"},
		{[]string{"--data-dir", "/d", "-lang=ko", "sync", "a"}, "ko"},
		{[]string{"--data-dir", "/d", "sync", "--lang", "ko"}, ""}, // after the command: the command's own flags
		{[]string{"--port", "4720"}, ""},
	} {
		if got := langFlag(c.args); got != c.want {
			t.Errorf("langFlag(%v) = %q, want %q", c.args, got, c.want)
		}
	}
}
