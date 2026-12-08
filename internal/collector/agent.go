//go:build witems

package collector

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/forgen-team/atlas/internal/i18n"
)

// AgentLabel is the launchd job of the Mac link.
const AgentLabel = "io.github.forgen-team.atlas.collect"

// AgentOS picks launchd (darwin) or a systemd user timer (linux). Tests set it.
var AgentOS = runtime.GOOS

// agentInterval is the launchd StartInterval in seconds: the job wakes every
// 5 minutes and only asks Witems for 지금 모으기 requests (one small GET);
// the rest of the run happens once an hour (collector.FullEvery) and
// `--if-due` lets a workspace through once a day (an hour after a failure).
// A Mac that was asleep catches up on wake.
const agentInterval = 300

// AgentPath is the plist of the job (macOS) or its timer unit (Linux).
func AgentPath(home string) string {
	if AgentOS == "linux" {
		return filepath.Join(unitDir(home), UnitName+".timer")
	}
	return filepath.Join(home, "Library", "LaunchAgents", AgentLabel+".plist")
}

// LogPath is the job's log (one line per workspace per run; no token).
func LogPath(dataDir string) string { return filepath.Join(dataDir, "collector.log") }

func xmlText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// AgentArgs is the command the job runs.
func AgentArgs(exe, dataDir string, workspaces []string) []string {
	args := []string{exe, "--data-dir", dataDir, "collector"}
	for _, ws := range workspaces {
		args = append(args, "--workspace", ws)
	}
	return append(args, "--if-due")
}

func agentPlist(args []string, logPath string) string {
	var b bytes.Buffer
	for _, a := range args {
		fmt.Fprintf(&b, "\n\t\t<string>%s</string>", xmlText(a))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>%s
	</array>
	<key>StartInterval</key>
	<integer>%d</integer>
	<key>RunAtLoad</key>
	<true/>
	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, AgentLabel, b.String(), agentInterval, xmlText(logPath), xmlText(logPath))
}

// Launchctl runs launchctl (tests replace it).
var Launchctl = func(args ...string) error {
	out, err := exec.Command("launchctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("launchctl %s: %v %s", args[0], err, bytes.TrimSpace(out))
	}
	return nil
}

func domain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

// InstallAgent writes the plist and (re)loads the job — on Linux the
// systemd user service and timer instead (systemd.go).
func InstallAgent(home string, args []string, logPath string) (string, error) {
	switch AgentOS {
	case "linux":
		return installUnits(home, args, logPath)
	case "darwin":
	default:
		return "", errors.New(i18n.T("srv.collector.agent_os", AgentOS, args))
	}
	path := AgentPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(agentPlist(args, logPath)), 0o644); err != nil {
		return "", err
	}
	_ = Launchctl("bootout", domain()+"/"+AgentLabel) // not loaded yet is fine
	return path, Launchctl("bootstrap", domain(), path)
}

// UninstallAgent unloads the job and removes the plist (or the systemd units).
func UninstallAgent(home string) (string, error) {
	if AgentOS == "linux" {
		return uninstallUnits(home)
	}
	path := AgentPath(home)
	_ = Launchctl("bootout", domain()+"/"+AgentLabel)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return path, err
	}
	return path, nil
}

// AgentInstalled reports whether the plist is there.
func AgentInstalled(home string) bool {
	_, err := os.Stat(AgentPath(home))
	return err == nil
}
