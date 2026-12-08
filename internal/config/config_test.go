package config

import (
	"path/filepath"
	"testing"
)

func TestDefaultDataDir(t *testing.T) {
	cases := []struct{ name, goos, home, xdg, want string }{
		{"macOS", "darwin", "/Users/a", "", "/Users/a/Library/Application Support/Atlas"},
		{"linux default", "linux", "/home/a", "", "/home/a/.local/share/atlas"},
		{"linux XDG", "linux", "/home/a", "/data/xdg", "/data/xdg/atlas"},
		{"relative XDG is ignored", "linux", "/home/a", "xdg", "/home/a/.local/share/atlas"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := defaultDataDir(tc.goos, tc.home, tc.xdg); got != filepath.FromSlash(tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLoadDefaults(t *testing.T) {
	for _, k := range []string{"ATLAS_PORT", "ATLAS_DATA_DIR", "ATLAS_OPEN_BROWSER", "ATLAS_MODE", "ATLAS_LISTEN"} {
		t.Setenv(k, "")
	}
	c := Load()
	if c.Port != 0 || !c.OpenBrowser || c.Witems.Enabled || c.Witems.Addr != "0.0.0.0:8080" || c.DataDir != DefaultDataDir() {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}

func TestLoadEnv(t *testing.T) {
	t.Setenv("ATLAS_PORT", "5000")
	t.Setenv("ATLAS_DATA_DIR", "/tmp/atlas-x")
	t.Setenv("ATLAS_OPEN_BROWSER", "false")
	t.Setenv("ATLAS_MODE", "Witems")
	t.Setenv("ATLAS_LISTEN", "127.0.0.1:9000")
	c := Load()
	if c.Port != 5000 || c.DataDir != "/tmp/atlas-x" || c.OpenBrowser || !c.Witems.Enabled || c.Witems.Addr != "127.0.0.1:9000" {
		t.Fatalf("unexpected config: %+v", c)
	}
}

func TestReadPortRejectsInvalid(t *testing.T) {
	for _, v := range []string{"abc", "-1", "70000"} {
		t.Setenv("ATLAS_PORT", v)
		if got := readPort("ATLAS_PORT"); got != 0 {
			t.Errorf("ATLAS_PORT=%q → %d, want 0", v, got)
		}
	}
}

func TestLoadWitems(t *testing.T) {
	t.Setenv("ATLAS_MODE", "Witems")
	t.Setenv("AUTH_SERVICE_URL", "http://project-setup:8080/")
	t.Setenv("ATLAS_OWNER_USER_ID", " owner-id ")
	t.Setenv("ATLAS_WITEMS_ORIGIN", "https://witems.example.com/")
	t.Setenv("WITEMS_INTERNAL_TOKEN", "")
	w := Load().Witems
	if !w.Enabled || w.AuthServiceURL != "http://project-setup:8080" || w.OwnerUserID != "owner-id" || w.Origin != "https://witems.example.com" {
		t.Fatalf("witems settings %+v", w)
	}
	if err := w.Validate(); err != nil {
		t.Fatalf("a missing internal token is allowed: %v", err)
	}
	for _, missing := range []func(*Witems){
		func(w *Witems) { w.AuthServiceURL = "" },
		func(w *Witems) { w.OwnerUserID = "" },
		func(w *Witems) { w.Origin = "" },
	} {
		c := w
		missing(&c)
		if c.Validate() == nil {
			t.Fatalf("Validate accepted %+v", c)
		}
	}
}
