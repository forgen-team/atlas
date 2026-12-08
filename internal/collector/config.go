//go:build witems

// config.go and the other files with the witems tag are the Mac side of the
// Witems link (chiron's collector rules, 2026-11-27): collector.json with the
// Witems address and the Mac link token (0600 in a 0700 folder), `atlas
// collector --setup` to paste them, and the launchd job that collects, audits
// and sends the full copy once a day.
package collector

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/forgen-team/atlas/internal/i18n"
)

// Config is collector.json: where to upload, the Mac link token, and the
// folders whose git repositories are offered to the Witems plan (DefaultRoot
// when empty).
type Config struct {
	Target string   `json:"target"`
	Token  string   `json:"token"`
	Roots  []string `json:"roots,omitempty"`
	// DisconnectedAt: the link was turned off on the standalone screen
	// ([연결 끊기], link.go) — the token is gone and Load answers ErrDisconnected.
	DisconnectedAt string `json:"disconnectedAt,omitempty"`
}

// TokenPrefix is the Mac link token's prefix (witems.CollectorTokenPrefix).
const TokenPrefix = "atc_"

// FileName is collector.json in the data folder (next to atlas.db).
const FileName = "collector.json"

// Path is collector.json of a data folder.
func Path(dataDir string) string { return filepath.Join(dataDir, FileName) }

// ErrNoConfig: collector.json is missing (run --setup).
var ErrNoConfig error = noConfigError{}

// noConfigError says what to do in the server language (a comparable value,
// so errors.Is and == keep working).
type noConfigError struct{}

func (noConfigError) Error() string { return i18n.T("srv.collector.no_config") }

// Load reads collector.json and checks it (the token is never in an error).
func Load(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, ErrNoConfig
	}
	if err != nil {
		return Config{}, errors.New(i18n.T("srv.collector.unreadable", path))
	}
	var c Config
	if json.Unmarshal(raw, &c) == nil && c.DisconnectedAt != "" {
		return Config{}, ErrDisconnected
	}
	if json.Unmarshal(raw, &c) != nil || !validToken(c.Token) {
		return Config{}, errors.New(i18n.T("srv.collector.bad_format", path))
	}
	if c.Target, err = ValidTarget(c.Target); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func validToken(token string) bool {
	return strings.HasPrefix(token, TokenPrefix) && len(token) > len(TokenPrefix) && len(token) <= 200 && !strings.ContainsAny(token, " \t\r\n")
}

// ValidTarget accepts https, or http only to this machine (a local test server).
func ValidTarget(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New(i18n.T("srv.collector.bad_url"))
	}
	host := u.Hostname()
	loopback := strings.EqualFold(host, "localhost")
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		loopback = true
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return "", errors.New(i18n.T("srv.collector.https_only"))
	}
	return strings.TrimSuffix(strings.TrimRight(u.String(), "/"), "/v1"), nil
}

// Save writes collector.json with 0600 in a 0700 folder — also when the
// folder or an older file had looser permissions. The new file is a fresh
// 0600 temp file (O_EXCL) renamed over the old one.
func Save(path string, c Config) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	cerr := f.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp, 0o600)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// Setup asks for the Witems address and the Mac link token (pasted by a person).
func Setup(path string, in io.Reader, out io.Writer) error {
	r := bufio.NewReader(in)
	fmt.Fprintln(out, i18n.T("srv.collector.setup_title"))
	fmt.Fprintln(out, i18n.T("srv.collector.setup_url"))
	fmt.Fprint(out, i18n.T("srv.collector.prompt_url"))
	line, _ := r.ReadString('\n')
	target, err := ValidTarget(line)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, i18n.T("srv.collector.setup_token"))
	fmt.Fprint(out, i18n.T("srv.collector.prompt_token"))
	line, _ = r.ReadString('\n')
	token := strings.TrimSpace(line)
	if !validToken(token) {
		return errors.New(i18n.T("srv.collector.bad_token"))
	}
	fmt.Fprint(out, i18n.T("srv.collector.setup_roots", DefaultRoot, ScanDepth))
	fmt.Fprint(out, i18n.T("srv.collector.prompt_roots"))
	line, _ = r.ReadString('\n')
	var roots []string
	for _, part := range strings.Split(line, ",") {
		if part = strings.TrimSpace(part); part != "" {
			roots = append(roots, part)
		}
	}
	if _, err := ExpandRoots(roots, "/"); err != nil {
		return err
	}
	if err := Save(path, Config{Target: target, Token: token, Roots: roots}); err != nil {
		return errors.New(i18n.T("srv.collector.save_failed", path))
	}
	fmt.Fprint(out, i18n.T("srv.collector.saved", path))
	return nil
}
