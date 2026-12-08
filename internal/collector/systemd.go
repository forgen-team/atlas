//go:build witems

package collector

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// UnitName is the systemd user service and timer of the collector on Linux.
const UnitName = "atlas-collect"

// Systemctl runs `systemctl --user` (tests replace it).
var Systemctl = func(args ...string) error {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl --user %s: %v %s", strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}

// unitDir is where systemd looks for user units ($XDG_CONFIG_HOME/systemd/user).
func unitDir(home string) string {
	if x := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
		return filepath.Join(x, "systemd", "user")
	}
	return filepath.Join(home, ".config", "systemd", "user")
}

// execArg quotes one ExecStart word: systemd splits on spaces, unescapes
// C-style inside double quotes, and expands % specifiers and $ variables.
func execArg(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$", "\n", `\n`)
	return `"` + r.Replace(s) + `"`
}

// serviceUnit runs the collector once; the timer starts it.
func serviceUnit(args []string, logPath string) string {
	words := make([]string, len(args))
	for i, a := range args {
		words[i] = execArg(a)
	}
	log := strings.NewReplacer("%", "%%", "\n", "").Replace(logPath)
	return fmt.Sprintf(`[Unit]
Description=atlas collector (each workspace once a day)

[Service]
Type=oneshot
ExecStart=%s
StandardOutput=append:%s
StandardError=append:%s
`, strings.Join(words, " "), log, log)
}

// timerUnit wakes the service every 5 minutes (like launchd's StartInterval,
// agentInterval) and once shortly after login; Persistent catches up a run
// missed while off.
func timerUnit() string {
	return fmt.Sprintf(`[Unit]
Description=atlas collector — wake every 5 minutes

[Timer]
OnStartupSec=1min
OnCalendar=*:0/5
Persistent=true
Unit=%s.service

[Install]
WantedBy=timers.target
`, UnitName)
}

func installUnits(home string, args []string, logPath string) (string, error) {
	dir := unitDir(home)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	timer := filepath.Join(dir, UnitName+".timer")
	if err := os.WriteFile(filepath.Join(dir, UnitName+".service"), []byte(serviceUnit(args, logPath)), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(timer, []byte(timerUnit()), 0o644); err != nil {
		return "", err
	}
	// like launchd's RunAtLoad: one run now (--if-due makes it cheap when not due)
	for _, c := range [][]string{{"daemon-reload"}, {"enable", "--now", UnitName + ".timer"}, {"start", "--no-block", UnitName + ".service"}} {
		if err := Systemctl(c...); err != nil {
			return timer, err
		}
	}
	return timer, nil
}

func uninstallUnits(home string) (string, error) {
	dir := unitDir(home)
	timer := filepath.Join(dir, UnitName+".timer")
	_ = Systemctl("disable", "--now", UnitName+".timer") // not installed is fine
	var errs []error
	for _, p := range []string{timer, filepath.Join(dir, UnitName+".service")} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return timer, err
	}
	return timer, Systemctl("daemon-reload")
}
