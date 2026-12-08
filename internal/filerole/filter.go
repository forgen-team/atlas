package filerole

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Repository roles.
const (
	RepoCode   = "code"
	RepoDoc    = "doc"    // a documents repository: no code map, document evidence only
	RepoConfig = "config" // a settings repository (infrastructure, CI)
)

// RepoShare is the share of a repository's stored files one role must reach
// to make it a doc or config repository [실측 근거: shop-r2 의 문서 저장소 91%, 코드 저장소 최대 3%].
const RepoShare = 0.6

// Noise reasons (why a file is left out).
const (
	ReasonTest       = Test
	ReasonGenerated  = Generated
	ReasonDocRepo    = "doc_repo"
	ReasonConfigRepo = "config_repo"
	ReasonExcluded   = "excluded" // the workspace's excluded paths
)

// RepoOf is a repository's role from its file counts per role.
func RepoOf(counts map[string]int) string {
	total := 0
	for _, n := range counts {
		total += n
	}
	switch {
	case total == 0:
		return RepoCode
	case float64(counts[Doc]) >= RepoShare*float64(total):
		return RepoDoc
	case float64(counts[Config]) >= RepoShare*float64(total):
		return RepoConfig
	}
	return RepoCode
}

// KeySettings is the workspace settings key of Settings (table settings).
const KeySettings = "noise.settings"

// Settings are the workspace's own additions to the built-in rules.
type Settings struct {
	// ExcludePaths are left out like test files: "legacy/" (a folder at any
	// depth), "src/old/" (a path prefix), "*.snap" (a name pattern) or
	// "src/**/*.gen.ts" (a path pattern).
	ExcludePaths []string `json:"excludePaths"`
	// RepoRoles overrides the repository role by source id (code | doc | config).
	RepoRoles map[string]string `json:"repoRoles"`
}

// LoadSettings reads the workspace settings (empty when never saved).
func LoadSettings(ctx context.Context, db *sql.DB) (Settings, error) {
	s := Settings{ExcludePaths: []string{}, RepoRoles: map[string]string{}}
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, KeySettings).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("noise settings: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return s, fmt.Errorf("noise settings: %w", err)
	}
	if s.ExcludePaths == nil {
		s.ExcludePaths = []string{}
	}
	if s.RepoRoles == nil {
		s.RepoRoles = map[string]string{}
	}
	return s, nil
}

// ErrBadSettings is returned for an invalid pattern or repository role.
var ErrBadSettings = errors.New("noise settings")

// MaxPatterns bounds the excluded paths.
const MaxPatterns = 200

// Clean trims, dedupes and checks s.
func (s Settings) Clean() (Settings, error) {
	out := Settings{ExcludePaths: []string{}, RepoRoles: map[string]string{}}
	for _, p := range s.ExcludePaths {
		p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
		p = strings.TrimPrefix(p, "./")
		if p == "" || slices.Contains(out.ExcludePaths, p) {
			continue
		}
		if _, err := path.Match(strings.ReplaceAll(p, "**/", ""), ""); err != nil || p == "/" || p == "*" || p == "**" {
			return out, fmt.Errorf("%w: the excluded path %q cannot be used", ErrBadSettings, p)
		}
		out.ExcludePaths = append(out.ExcludePaths, p)
	}
	if len(out.ExcludePaths) > MaxPatterns {
		return out, fmt.Errorf("%w: at most %d excluded paths", ErrBadSettings, MaxPatterns)
	}
	for id, r := range s.RepoRoles {
		switch r {
		case "":
		case RepoCode, RepoDoc, RepoConfig:
			out.RepoRoles[id] = r
		default:
			return out, fmt.Errorf("%w: repository role %q (code | doc | config)", ErrBadSettings, r)
		}
	}
	return out, nil
}

// SaveSettings stores s after Clean.
func SaveSettings(ctx context.Context, db *sql.DB, s Settings) (Settings, error) {
	s, err := s.Clean()
	if err != nil {
		return s, err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return s, err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, KeySettings, string(raw))
	return s, err
}

// MatchPath reports whether a repository path matches an excluded-path pattern.
func MatchPath(pattern, p string) bool { return compile(pattern)(strings.Trim(p, "/")) }

// compile turns a pattern into a matcher: a bare name ("legacy", "*.snap")
// matches any folder or the file name; a path ("src/old") matches itself
// and everything under it; "*" and "?" stay inside one folder, "**/" spans
// any number of folders.
func compile(pattern string) func(string) bool {
	pattern = strings.Trim(pattern, "/")
	if pattern == "" {
		return func(string) bool { return false }
	}
	if !strings.Contains(pattern, "/") {
		return func(p string) bool {
			for _, part := range strings.Split(p, "/") {
				if matchOne(pattern, part) {
					return true
				}
			}
			return false
		}
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case strings.HasPrefix(pattern[i:], "**/"):
			b.WriteString("(?:[^/]+/)*")
			i += 2
		case strings.HasPrefix(pattern[i:], "**"):
			b.WriteString(".*")
			i++
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("(?:/.*)?$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return func(string) bool { return false }
	}
	return re.MatchString
}

func matchOne(pattern, name string) bool {
	ok, err := path.Match(pattern, name)
	return err == nil && ok
}
