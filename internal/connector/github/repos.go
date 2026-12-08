package github

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/connector/git"
)

// originRe matches git@<host>:<owner>/<name>.git, ssh://git@<host>/<owner>/<name>
// and https://[user@]<host>/<owner>/<name>(.git).
var originRe = regexp.MustCompile(`(?i)^(?:[a-z+]+://)?(?:[^@/\s]+@)?([^/:\s]+)(?::\d+)?[:/]+([^/\s]+)/([^/\s]+?)(?:\.git)?/?$`)

// PrepareConfig validates a github source config before it is saved. When
// config.repos is empty it is filled from the origin URLs of the workspace's
// git sources on the configured GitHub host.
func PrepareConfig(ctx context.Context, db *sql.DB, raw json.RawMessage) (json.RawMessage, error) {
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("github: config: %w", err)
	}
	base, err := APIBase(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	if len(cfg.Repos) == 0 {
		sources, err := git.List(ctx, db)
		if err != nil {
			return nil, err
		}
		for _, s := range sources {
			if repo, ok := RepoFromOrigin(s.Origin, WebHost(base)); ok && !slices.Contains(cfg.Repos, repo) {
				cfg.Repos = append(cfg.Repos, repo)
			}
		}
		if len(cfg.Repos) == 0 {
			return nil, errors.New("github: config.repos is empty and no git source has a " + WebHost(base) + " origin")
		}
	}
	if _, err := validate(cfg); err != nil {
		return nil, err
	}
	return json.Marshal(cfg)
}

// RepoFromOrigin returns "owner/name" when origin is a URL on host.
func RepoFromOrigin(origin, host string) (string, bool) {
	m := originRe.FindStringSubmatch(strings.TrimSpace(origin))
	if m == nil || !strings.EqualFold(m[1], strings.Split(host, ":")[0]) {
		return "", false
	}
	return m[2] + "/" + m[3], true
}
