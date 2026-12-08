// Package bitbucket is the Bitbucket Cloud pull-request connector (DESIGN §5.2,
// kind "bitbucket"): REST 2.0, Basic auth (Atlassian account e-mail + API
// token), read-only. Pull requests of every state become raw_items "pr",
// their comments "pr_comment" (parent = the PR). The cursor is one JSON
// string with the position in config.repos and, per repository, the newest
// updated_on stored so far.
package bitbucket

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
)

// Kind is the sources.kind this package registers.
const Kind = "bitbucket"

const (
	defaultAPI    = "https://api.bitbucket.org/2.0"
	defaultPage   = 50
	defaultMonths = 24 // D13
	tsLayout      = "2006-01-02T15:04:05.000000-07:00"
)

func init() {
	connector.Register(Kind, func(src connector.Source, secret string) (connector.Connector, error) {
		c, err := newConnector(src, secret)
		if err != nil {
			return nil, err
		}
		return c, nil
	})
}

// Config is sources.config_json.
type Config struct {
	Workspace string   `json:"workspace"`
	Repos     []string `json:"repos,omitempty"`
	// Since limits the first pull (YYYY-MM-DD or RFC 3339); default 24 months.
	Since string `json:"since,omitempty"`
	// Username is the Atlassian account e-mail. UsernameEnv names an
	// environment variable holding it instead. A secret of the form
	// "email:token" needs neither.
	Username    string `json:"username,omitempty"`
	UsernameEnv string `json:"username_env,omitempty"`
	// APIURL overrides https://api.bitbucket.org/2.0 (tests, proxies).
	APIURL string `json:"api_url,omitempty"`
}

// Connector implements connector.Connector.
type Connector struct {
	cfg      Config
	api      *client
	pageLen  int
	baseTime time.Time // "now" for the default window
}

func newConnector(src connector.Source, secret string) (*Connector, error) {
	var cfg Config
	if err := json.Unmarshal(src.Config, &cfg); err != nil {
		return nil, fmt.Errorf("bitbucket: config: %w", err)
	}
	base, err := validate(cfg)
	if err != nil {
		return nil, err
	}
	user, token, err := credentials(cfg, secret)
	if err != nil {
		return nil, err
	}
	return &Connector{cfg: cfg, api: newClient(base, user, token), pageLen: defaultPage, baseTime: time.Now()}, nil
}

// validate checks the config and returns the API base URL.
func validate(cfg Config) (*url.URL, error) {
	if strings.TrimSpace(cfg.Workspace) == "" {
		return nil, errors.New("bitbucket: config.workspace is required")
	}
	if _, err := parseSince(cfg.Since); err != nil {
		return nil, err
	}
	raw := cfg.APIURL
	if raw == "" {
		raw = defaultAPI
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("bitbucket: invalid api_url")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
		return nil, errors.New("bitbucket: api_url must be https (http only for loopback)")
	}
	return u, nil
}

func isLoopback(host string) bool {
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func credentials(cfg Config, secret string) (user, token string, err error) {
	if secret == "" {
		return "", "", errors.New("bitbucket: no API token (credential missing)")
	}
	if u, t, ok := strings.Cut(secret, ":"); ok && u != "" && t != "" {
		return u, t, nil
	}
	user = cfg.Username
	if cfg.UsernameEnv != "" {
		user = os.Getenv(cfg.UsernameEnv)
	}
	if user == "" {
		return "", "", errors.New("bitbucket: account e-mail missing (config.username, config.username_env or an \"email:token\" secret)")
	}
	return user, secret, nil
}

// parseSince returns the zero time for "".
func parseSince(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("bitbucket: config.since %q is not YYYY-MM-DD or RFC 3339", s)
}

// defaultSince is the lower bound of a repository's first pull.
func (c *Connector) defaultSince() string {
	t, _ := parseSince(c.cfg.Since) // validated in newConnector
	if t.IsZero() {
		t = c.baseTime.AddDate(0, -defaultMonths, 0)
	}
	return t.UTC().Format(tsLayout)
}

// cursor is the JSON stored in sources.cursor.
type cursor struct {
	// Repo is the index into config.repos; len(repos) means "finished" and the
	// next run starts again at 0 with the stored Since values.
	Repo  int               `json:"i"`
	Since map[string]string `json:"u,omitempty"` // repo → newest updated_on stored
}

func parseCursor(raw string) (cursor, error) {
	cur := cursor{Since: map[string]string{}}
	if raw == "" {
		return cur, nil
	}
	if err := json.Unmarshal([]byte(raw), &cur); err != nil {
		return cur, fmt.Errorf("bitbucket: cursor: %w", err)
	}
	if cur.Since == nil {
		cur.Since = map[string]string{}
	}
	return cur, nil
}

func (c cursor) String() string {
	b, _ := json.Marshal(c) // map[string]string and int never fail
	return string(b)
}

// Pull fetches one page of pull requests of one repository (with their
// comments). Repositories are walked one after the other.
func (c *Connector) Pull(ctx context.Context, raw string) (connector.Batch, string, error) {
	if len(c.cfg.Repos) == 0 {
		return connector.Batch{}, raw, errors.New("bitbucket: config.repos is empty")
	}
	cur, err := parseCursor(raw)
	if err != nil {
		return connector.Batch{}, raw, err
	}
	if cur.Repo >= len(c.cfg.Repos) {
		cur.Repo = 0 // a new run after a finished one
	}
	repo := c.cfg.Repos[cur.Repo]
	since := cur.Since[repo]
	if since == "" {
		since = c.defaultSince()
	}
	prs, more, err := c.listPRs(ctx, repo, since)
	if err != nil {
		return connector.Batch{}, raw, err
	}
	items := make([]connector.Item, 0, len(prs))
	for _, pr := range prs {
		items = append(items, prItem(repo, pr))
	}
	comments, err := c.comments(ctx, repo, prs)
	if err != nil {
		return connector.Batch{}, raw, err
	}
	items = append(items, comments...)
	if newest := newestUpdate(prs); newest != "" {
		cur.Since[repo] = newest
	}
	if !more {
		cur.Repo++
	}
	done := cur.Repo >= len(c.cfg.Repos)
	if done {
		log.Printf("bitbucket %s: pull finished, %d requests, %d throttled (429)", c.cfg.Workspace, c.api.requests.Load(), c.api.throttled.Load())
	}
	return connector.Batch{Items: items, Done: done}, cur.String(), nil
}

// Test checks the token (/user), repository access and the token's scopes.
func (c *Connector) Test(ctx context.Context) (connector.Scope, error) {
	sc := connector.Scope{Account: c.cfg.Workspace}
	var me struct {
		DisplayName string `json:"display_name"`
		Nickname    string `json:"nickname"`
	}
	err := c.api.getJSON(ctx, "/user", nil, &me)
	var ae *apiError
	switch {
	case err == nil:
		sc.Account = firstNonEmpty(me.DisplayName, me.Nickname, sc.Account)
	case errors.As(err, &ae) && ae.Status == 403:
		sc.Warnings = append(sc.Warnings, "토큰에 계정 조회 범위(read:user)가 없어 계정 이름을 확인하지 못했습니다. PR 수집에는 영향이 없습니다.")
	default:
		return sc, fmt.Errorf("account check failed: %w", err)
	}
	if len(c.cfg.Repos) == 0 {
		return sc, errors.New("config.repos is empty")
	}
	for _, repo := range c.cfg.Repos {
		var r struct {
			FullName string `json:"full_name"`
		}
		q := url.Values{"fields": {"full_name"}}
		if err := c.api.getJSON(ctx, repoPath(c.cfg.Workspace, repo), q, &r); err != nil {
			return sc, fmt.Errorf("repository %s/%s: %w", c.cfg.Workspace, repo, err)
		}
		sc.Items++
	}
	sc.Granted, sc.Warnings = scopeReport(c.api.grantedScopes(), sc.Warnings)
	return sc, nil
}

// scopeReport splits the X-OAuth-Scopes header and warns about write access.
func scopeReport(header string, warnings []string) ([]string, []string) {
	var granted, risky []string
	for s := range strings.SplitSeq(header, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		granted = append(granted, s)
		if strings.Contains(s, "write") || strings.Contains(s, "admin") {
			risky = append(risky, s)
		}
	}
	if len(risky) > 0 {
		warnings = append(warnings, "토큰에 쓰기·관리 범위가 있습니다("+strings.Join(risky, ", ")+
			"). atlas 는 읽기 API 만 호출하지만, 읽기 전용(read:pullrequest, read:repository) 토큰을 권장합니다.")
	}
	return granted, warnings
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}
