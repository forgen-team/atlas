package bitbucket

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

// originRe matches git@bitbucket.org:<workspace>/<repo>.git and
// https://[user@]bitbucket.org/<workspace>/<repo>.git.
var originRe = regexp.MustCompile(`(?i)bitbucket\.org[:/]+([^/\s]+)/([^/\s]+?)(?:\.git)?/?$`)

// PrepareConfig validates a bitbucket source config before it is saved. When
// config.repos is empty it is filled from the origin URLs of the workspace's
// git sources that point at config.workspace on bitbucket.org.
func PrepareConfig(ctx context.Context, db *sql.DB, raw json.RawMessage) (json.RawMessage, error) {
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("bitbucket: config: %w", err)
	}
	if _, err := validate(cfg); err != nil {
		return nil, err
	}
	if len(cfg.Repos) == 0 {
		sources, err := git.List(ctx, db)
		if err != nil {
			return nil, err
		}
		for _, s := range sources {
			if repo, ok := repoFromOrigin(s.Origin, cfg.Workspace); ok && !slices.Contains(cfg.Repos, repo) {
				cfg.Repos = append(cfg.Repos, repo)
			}
		}
	}
	if len(cfg.Repos) == 0 {
		return nil, errors.New("bitbucket: config.repos is empty and no git source of this workspace has a bitbucket.org/" + cfg.Workspace + " origin")
	}
	return json.Marshal(cfg)
}

// repoFromOrigin returns the repository slug when origin is a bitbucket.org
// URL of workspace.
func repoFromOrigin(origin, workspace string) (string, bool) {
	m := originRe.FindStringSubmatch(strings.TrimSpace(origin))
	if m == nil || !strings.EqualFold(m[1], workspace) {
		return "", false
	}
	return m[2], true
}
