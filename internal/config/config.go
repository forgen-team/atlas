// Package config loads the app's settings. Everything has a working default;
// env vars (ATLAS_*) exist for troubleshooting and the Witems app mode.
package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// DefaultPort is tried first; when it is busy a random free port is used.
// (punisher uses 4710.)
const DefaultPort = 4720

type Config struct {
	// Port to listen on (127.0.0.1 only). 0 = DefaultPort, falling back to a free port.
	Port int
	// DataDir holds atlas.db (and later the per-workspace DB files).
	DataDir string
	// OpenBrowser opens the UI in the default browser after start.
	OpenBrowser bool
	// Witems is the Witems app mode (ATLAS_MODE=witems): the app runs as a
	// container inside the Witems shell instead of on this machine.
	Witems Witems
}

// Witems app mode settings. Only read when ATLAS_MODE=witems.
type Witems struct {
	Enabled bool
	// Addr to listen on inside the container (ATLAS_LISTEN, default 0.0.0.0:8080).
	Addr string
	// AuthServiceURL is Witems project-setup; the WITEMS_SESSION cookie is checked at {AuthServiceURL}/v1/auth/me.
	AuthServiceURL string
	// OwnerUserID is the Witems user allowed to use the app (ATLAS_OWNER_USER_ID); others get 403.
	OwnerUserID string
	// Origin is the Witems origin (ATLAS_WITEMS_ORIGIN, e.g. https://witems.example.com; comma-separated for several).
	// A request carrying another Origin is refused.
	Origin string
	// InternalToken authenticates service-to-service calls (WITEMS_INTERNAL_TOKEN); empty turns them off.
	InternalToken string
}

// Load reads ATLAS_* env vars over the defaults.
func Load() Config {
	return Config{
		Port:        readPort("ATLAS_PORT"),
		DataDir:     readEnv("ATLAS_DATA_DIR", DefaultDataDir()),
		OpenBrowser: readEnv("ATLAS_OPEN_BROWSER", "true") != "false",
		Witems:      loadWitems(),
	}
}

func loadWitems() Witems {
	return Witems{
		Enabled:        strings.EqualFold(strings.TrimSpace(os.Getenv("ATLAS_MODE")), "witems"),
		Addr:           readEnv("ATLAS_LISTEN", "0.0.0.0:8080"),
		AuthServiceURL: strings.TrimRight(strings.TrimSpace(os.Getenv("AUTH_SERVICE_URL")), "/"),
		OwnerUserID:    strings.TrimSpace(os.Getenv("ATLAS_OWNER_USER_ID")),
		Origin:         strings.TrimRight(strings.TrimSpace(os.Getenv("ATLAS_WITEMS_ORIGIN")), "/"),
		InternalToken:  strings.TrimSpace(os.Getenv("WITEMS_INTERNAL_TOKEN")),
	}
}

// Validate reports the first missing setting the Witems mode cannot start
// without. WITEMS_INTERNAL_TOKEN is optional (service calls stay off without it).
func (w Witems) Validate() error {
	switch {
	case w.AuthServiceURL == "":
		return errors.New("ATLAS_MODE=witems needs AUTH_SERVICE_URL")
	case w.OwnerUserID == "":
		return errors.New("ATLAS_MODE=witems needs ATLAS_OWNER_USER_ID")
	case w.Origin == "":
		return errors.New("ATLAS_MODE=witems needs ATLAS_WITEMS_ORIGIN")
	}
	return nil
}

// DefaultDataDir is ~/Library/Application Support/Atlas on macOS and
// $XDG_DATA_HOME/atlas (~/.local/share/atlas) elsewhere.
func DefaultDataDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".atlas"
	}
	return defaultDataDir(runtime.GOOS, home, os.Getenv("XDG_DATA_HOME"))
}

func defaultDataDir(goos, home, xdgDataHome string) string {
	if goos == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Atlas")
	}
	if xdgDataHome != "" && filepath.IsAbs(xdgDataHome) {
		return filepath.Join(xdgDataHome, "atlas")
	}
	return filepath.Join(home, ".local", "share", "atlas")
}

// readPort reads a TCP port; unset or invalid means 0 (DefaultPort, then any free port).
func readPort(key string) int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || n < 0 || n > 65535 {
		return 0
	}
	return n
}

func readEnv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
