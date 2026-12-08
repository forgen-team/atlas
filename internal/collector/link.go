//go:build witems

package collector

// link.go: what the standalone screens change about the Witems link
// (atlas.md §1-4, §2-4, §3-6; 2026-11-27):
//
//   - Disconnect: [연결 끊기] in 설정 › 수집. collector.json keeps the
//     address and roots but drops the token and is marked disconnected, so
//     the launchd job (left in place — the screen does not touch launchd)
//     finds nothing to do and the full sync button is refused. The plan no
//     longer owns any workspace (collector-targets.json is emptied).
//     `atlas collector --setup` connects again.
//   - The 오늘 hint "폰에서도 보려면 Witems 에 올려 두세요": closed once, never
//     shown again (witems-link.json).
//   - Pause: a workspace left out of the daily collect and upload (a setting
//     of the workspace database), the standalone twin of the Witems plan's pause.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/forgen-team/atlas/internal/i18n"
)

// disconnectedError: collector.json was turned off on the standalone screen.
// It is also ErrNoConfig (not connected) for callers that only ask that.
type disconnectedError struct{}

func (disconnectedError) Error() string {
	return i18n.T("srv.collector.disconnected")
}

func (disconnectedError) Is(target error) bool { return target == ErrNoConfig }

// ErrDisconnected: the link was turned off with [연결 끊기].
var ErrDisconnected error = disconnectedError{}

// Disconnect turns the Mac link off: the token is dropped from collector.json
// (the address and roots stay, marked disconnected) and no Mac workspace
// follows the Witems plan any more. No collector.json, or one already off:
// nothing to do.
func Disconnect(dataDir, at string) error {
	path := Path(dataDir)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var c Config
	if json.Unmarshal(raw, &c) != nil {
		c = Config{} // a broken file: replaced by an empty, disconnected one
	}
	if c.DisconnectedAt != "" && c.Token == "" {
		return nil
	}
	c.Token, c.DisconnectedAt = "", at
	if err := Save(path, c); err != nil {
		return err
	}
	return SaveManaged(dataDir, Managed{At: at, Workspaces: []ManagedTarget{}})
}

// PlanWorkspaces is how many Mac workspaces follow the Witems plan (as last applied).
func PlanWorkspaces(dataDir string) int {
	raw, err := os.ReadFile(ManagedPath(dataDir))
	if err != nil {
		return 0
	}
	var m Managed
	if json.Unmarshal(raw, &m) != nil {
		return 0
	}
	return len(m.Workspaces)
}

// Prefs is witems-link.json: what the standalone screens remember about the link.
type Prefs struct {
	// HintDismissedAt: the 오늘 hint was closed (it does not come back).
	HintDismissedAt string `json:"hintDismissedAt,omitempty"`
}

// PrefsPath is witems-link.json of a data folder.
func PrefsPath(dataDir string) string { return filepath.Join(dataDir, "witems-link.json") }

// LoadPrefs reads witems-link.json (empty when missing or unreadable).
func LoadPrefs(dataDir string) Prefs {
	var p Prefs
	if raw, err := os.ReadFile(PrefsPath(dataDir)); err == nil {
		_ = json.Unmarshal(raw, &p) // a broken file reads as nothing closed
	}
	return p
}

// DismissHint remembers that the 오늘 hint was closed.
func DismissHint(dataDir, at string) error {
	p := LoadPrefs(dataDir)
	if p.HintDismissedAt != "" {
		return nil
	}
	p.HintDismissedAt = at
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	tmp := PrefsPath(dataDir) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, PrefsPath(dataDir))
}

// SettingPaused is the workspace setting that leaves it out of the daily
// collect and upload ("true"). Collecting by hand still works.
const SettingPaused = "collector.paused"

// Paused reads the pause of a workspace.
func Paused(ctx context.Context, db *sql.DB) (bool, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, SettingPaused).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return v == "true", err
}

// SetPaused pauses or resumes the daily collect of a workspace.
func SetPaused(ctx context.Context, db *sql.DB, paused bool) error {
	if !paused {
		_, err := db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, SettingPaused)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, 'true')
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, SettingPaused)
	return err
}
