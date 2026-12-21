package ask

import (
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
)

// TestSettingsAPI: a settings segment, alone or ending one, marks a route
// configuring a thing; a question term spelling a setting asks for it.
func TestSettingsAPI(t *testing.T) {
	for label, want := range map[string]bool{
		"PATCH /settings/overhauls/rooms/:id": true,
		"PUT /overhauls/patient-settings":     true,
		"GET /overhauls/timer-config":         true,
		"PUT /overhauls/patients/:id":         false,
		"POST /settlements":                    false,
		"GET /reset-password":                  false,
	} {
		if got := settingsPath(label); got != want {
			t.Errorf("settingsPath(%q) = %v, want %v", label, got, want)
		}
	}
	if asksSettings([]flow.SeedTerm{{Key: "정비실", Terms: []string{"overhaul room"}}}) {
		t.Error("정비실 asks no setting")
	}
	if !asksSettings([]flow.SeedTerm{{Key: "설정", Terms: []string{"settings", "config"}}}) {
		t.Error("설정 asks a setting")
	}
}
