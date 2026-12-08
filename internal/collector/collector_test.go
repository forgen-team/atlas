//go:build witems

package collector

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testToken = "atc_0123456789abcdefghijklmnopqrstuvwxyzABCDEFG"

// TestSaveConfigPermissions: collector.json is 0600 in a 0700 folder, also
// over a looser folder and file from before.
func TestSaveConfigPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := Path(dir)
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, Config{Target: "https://witems.example.com/apps-api/atlas", Token: testToken}); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm() != want {
			t.Fatalf("%s: %v %v, want %o", p, st.Mode().Perm(), err, want)
		}
	}
	c, err := Load(path)
	if err != nil || c.Token != testToken || c.Target != "https://witems.example.com/apps-api/atlas" {
		t.Fatalf("load %+v %v", c, err)
	}
	if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp file left: %v", err)
	}
}

func TestLoadRefusesBadConfig(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(Path(dir)); !errors.Is(err, ErrNoConfig) {
		t.Fatalf("missing: %v", err)
	}
	for name, body := range map[string]string{
		"not json":    "x",
		"no token":    `{"target":"https://witems.example.com/apps-api/atlas"}`,
		"chiron":      `{"target":"https://witems.example.com/apps-api/atlas","token":"chc_abc"}`,
		"http":        `{"target":"http://witems.example.com/apps-api/atlas","token":"` + testToken + `"}`,
		"user in url": `{"target":"https://a:b@witems.example.com","token":"` + testToken + `"}`,
	} {
		if err := os.WriteFile(Path(dir), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Load(Path(dir))
		if err == nil || strings.Contains(err.Error(), testToken) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestValidTarget(t *testing.T) {
	for raw, want := range map[string]string{
		"https://witems.example.com/apps-api/atlas/":    "https://witems.example.com/apps-api/atlas",
		" https://witems.example.com/apps-api/atlas/v1": "https://witems.example.com/apps-api/atlas",
		"http://127.0.0.1:18088":               "http://127.0.0.1:18088",
		"http://localhost:18088/":              "http://localhost:18088",
	} {
		if got, err := ValidTarget(raw); err != nil || got != want {
			t.Errorf("%q: %q %v", raw, got, err)
		}
	}
	for _, raw := range []string{"http://witems.example.com", "ftp://x", "https://witems.example.com?x=1", "witems.example.com", ""} {
		if _, err := ValidTarget(raw); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
}

func TestSetup(t *testing.T) {
	path := Path(filepath.Join(t.TempDir(), "d"))
	var out bytes.Buffer
	if err := Setup(path, strings.NewReader("https://witems.example.com/apps-api/atlas\n"+testToken+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), testToken) {
		t.Fatal("setup printed the token")
	}
	if c, err := Load(path); err != nil || c.Token != testToken || len(c.Roots) != 0 {
		t.Fatalf("load %+v %v", c, err)
	}
	if err := Setup(path, strings.NewReader("https://witems.example.com/apps-api/atlas\n"+testToken+"\n~/repo/shop, /opt/src\n"), &out); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(path); err != nil || strings.Join(c.Roots, "|") != "~/repo/shop|/opt/src" {
		t.Fatalf("roots %+v %v", c, err)
	}
	if err := Setup(path, strings.NewReader("https://witems.example.com/apps-api/atlas\n"+testToken+"\nrelative\n"), &out); err == nil {
		t.Fatal("a relative root was saved")
	}
	if err := Setup(path, strings.NewReader("https://witems.example.com/apps-api/atlas\nnot-a-token\n"), &out); err == nil {
		t.Fatal("a bad token was saved")
	}
}

func pinOS(t *testing.T, goos string) {
	old := AgentOS
	AgentOS = goos
	t.Cleanup(func() { AgentOS = old })
}

func TestAgent(t *testing.T) {
	pinOS(t, "darwin")
	home := t.TempDir()
	var calls []string
	old := Launchctl
	Launchctl = func(args ...string) error { calls = append(calls, args[0]); return nil }
	t.Cleanup(func() { Launchctl = old })
	args := AgentArgs("/usr/local/bin/atlas", "/Users/me/Library/Application Support/atlas", []string{"shop-r2", "a&b"})
	path, err := InstallAgent(home, args, "/tmp/collector.log")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	plist := string(raw)
	for _, want := range []string{"<string>io.github.forgen-team.atlas.collect</string>", "<string>--data-dir</string>", "<string>/Users/me/Library/Application Support/atlas</string>",
		"<string>collector</string>", "<string>shop-r2</string>", "<string>a&amp;b</string>", "<string>--if-due</string>", "<key>StartInterval</key>\n\t<integer>300</integer>"} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist lacks %s:\n%s", want, plist)
		}
	}
	if strings.Contains(plist, "atc_") || !AgentInstalled(home) || strings.Join(calls, ",") != "bootout,bootstrap" {
		t.Fatalf("installed %v calls %v", AgentInstalled(home), calls)
	}
	if _, err := UninstallAgent(home); err != nil || AgentInstalled(home) {
		t.Fatalf("uninstall: %v", err)
	}
}

// TestTickDue: the full run of the 5-minute job is due once an hour (a
// minute early is fine), and again when the clock went back.
func TestTickDue(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	if !TickDue(dir, at) {
		t.Fatal("no tick yet should be due")
	}
	if err := SaveTick(dir, at); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		after time.Duration
		due   bool
	}{{5 * time.Minute, false}, {55 * time.Minute, false}, {59 * time.Minute, true}, {2 * time.Hour, true}, {-time.Minute, true}} {
		if got := TickDue(dir, at.Add(c.after)); got != c.due {
			t.Errorf("after %v: due %v, want %v", c.after, got, c.due)
		}
	}
}
