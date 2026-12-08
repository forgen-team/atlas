//go:build witems

package collector

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSystemdAgent(t *testing.T) {
	pinOS(t, "linux")
	t.Setenv("XDG_CONFIG_HOME", "")
	home := t.TempDir()
	var calls []string
	old := Systemctl
	Systemctl = func(args ...string) error { calls = append(calls, strings.Join(args, " ")); return nil }
	t.Cleanup(func() { Systemctl = old })

	args := AgentArgs("/home/me/bin/atlas", "/home/me/.local/share/atlas 100%", []string{"shop-r2", `a"b$c`})
	path, err := InstallAgent(home, args, "/home/me/.local/share/atlas/collector.log")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".config", "systemd", "user")
	if path != filepath.Join(dir, "atlas-collect.timer") || !AgentInstalled(home) {
		t.Fatalf("timer at %s, installed %v", path, AgentInstalled(home))
	}
	service, err := os.ReadFile(filepath.Join(dir, "atlas-collect.service"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Type=oneshot",
		`ExecStart="/home/me/bin/atlas" "--data-dir" "/home/me/.local/share/atlas 100%%" "collector" "--workspace" "shop-r2" "--workspace" "a\"b$$c" "--if-due"`,
		"StandardOutput=append:/home/me/.local/share/atlas/collector.log", "StandardError=append:/home/me/.local/share/atlas/collector.log"} {
		if !strings.Contains(string(service), want) {
			t.Errorf("service lacks %s:\n%s", want, service)
		}
	}
	timer, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"OnCalendar=*:0/5", "Persistent=true", "Unit=atlas-collect.service", "WantedBy=timers.target"} {
		if !strings.Contains(string(timer), want) {
			t.Errorf("timer lacks %s:\n%s", want, timer)
		}
	}
	if got := strings.Join(calls, ","); got != "daemon-reload,enable --now atlas-collect.timer,start --no-block atlas-collect.service" {
		t.Fatalf("systemctl calls %s", got)
	}
	if _, err := os.Stat(filepath.Join(home, "Library")); !os.IsNotExist(err) {
		t.Fatal("a launchd plist was written on linux")
	}

	calls = nil
	if _, err := UninstallAgent(home); err != nil || AgentInstalled(home) {
		t.Fatalf("uninstall: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "atlas-collect.service")); !os.IsNotExist(err) {
		t.Fatal("service unit left behind")
	}
	if got := strings.Join(calls, ","); got != "disable --now atlas-collect.timer,daemon-reload" {
		t.Fatalf("uninstall calls %s", got)
	}
}

func TestSystemdAgentXDG(t *testing.T) {
	pinOS(t, "linux")
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	old := Systemctl
	Systemctl = func(...string) error { return nil }
	t.Cleanup(func() { Systemctl = old })
	path, err := InstallAgent(t.TempDir(), AgentArgs("/bin/atlas", "/d", nil), "/d/collector.log")
	if err != nil || path != filepath.Join(xdg, "systemd", "user", "atlas-collect.timer") {
		t.Fatalf("path %s err %v", path, err)
	}
}

func TestAgentOtherOS(t *testing.T) {
	pinOS(t, "windows")
	if _, err := InstallAgent(t.TempDir(), AgentArgs("/bin/atlas", "/d", nil), "/d/collector.log"); err == nil {
		t.Fatal("installed on an unsupported OS")
	}
}
