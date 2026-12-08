// Package github is the GitHub pull-request and issue connector (DESIGN §5.2):
// REST v3, read-only, for github.com and GitHub Enterprise Server.
//
// Two kinds share one implementation:
//   - "github": a token (fine-grained PAT with read access to Pull requests,
//     Issues and Contents, or a classic token) kept by internal/secrets — the
//     keychain, a sealed file, or an environment variable such as GITHUB_TOKEN.
//   - "github-gh": no stored token; the token of the `gh` CLI login on this
//     machine (`gh auth token --hostname <host>`) is read at every pull. This
//     is the kind a Witems collection plan picks (the Mac collects).
//
// Pull requests become raw_items "pr", their review comments, conversation
// comments and review bodies "pr_comment" (parent = the PR); issues become
// "issue" with "issue_comment" children. External ids are "<repo>#<number>"
// (repo = the name without the owner, as the link chain matches git origins).
// The cursor is one JSON string with the position in config.repos and, per
// repository, the newest updated_at stored so far.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
)

// Kinds this package registers.
const (
	Kind   = "github"
	KindGH = "github-gh"
)

const (
	defaultAPI    = "https://api.github.com"
	defaultPage   = 50
	defaultMonths = 24 // D13, as bitbucket
	tsLayout      = time.RFC3339
)

func init() {
	connector.Register(Kind, func(src connector.Source, secret string) (connector.Connector, error) {
		return newConnector(src, secret)
	})
	connector.Register(KindGH, func(src connector.Source, _ string) (connector.Connector, error) {
		return newGHConnector(src)
	})
}

// Config is sources.config_json.
type Config struct {
	// Repos are "owner/name".
	Repos []string `json:"repos"`
	// BaseURL is the GitHub address: empty or https://github.com for
	// github.com, https://github.example.com for GitHub Enterprise Server
	// (its API is <base>/api/v3), or the API URL itself.
	BaseURL string `json:"base_url,omitempty"`
	// Since limits the first pull (YYYY-MM-DD or RFC 3339); default 24 months.
	Since string `json:"since,omitempty"`
}

// Connector implements connector.Connector.
type Connector struct {
	cfg      Config
	api      *client
	pageLen  int
	baseTime time.Time // "now" for the default window
}

var repoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func parseConfig(src connector.Source) (Config, *url.URL, error) {
	var cfg Config
	if err := json.Unmarshal(src.Config, &cfg); err != nil {
		return cfg, nil, fmt.Errorf("github: config: %w", err)
	}
	base, err := validate(cfg)
	return cfg, base, err
}

func newConnector(src connector.Source, secret string) (*Connector, error) {
	cfg, base, err := parseConfig(src)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("github: no token (credential missing)")
	}
	return &Connector{cfg: cfg, api: newClient(base, strings.TrimSpace(secret)), pageLen: defaultPage, baseTime: time.Now()}, nil
}

// ghToken runs `gh auth token`; a test replaces it.
var ghToken = func(ctx context.Context, host string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", host).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("gh auth token --hostname %s: %s", host, strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("gh auth token: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func newGHConnector(src connector.Source) (*Connector, error) {
	cfg, base, err := parseConfig(src)
	if err != nil {
		return nil, err
	}
	token, err := ghToken(context.Background(), WebHost(base))
	if err != nil {
		return nil, fmt.Errorf("github-gh: %w (log in with gh auth login)", err)
	}
	if token == "" {
		return nil, errors.New("github-gh: the gh CLI is not logged in (gh auth login)")
	}
	return &Connector{cfg: cfg, api: newClient(base, token), pageLen: defaultPage, baseTime: time.Now()}, nil
}

// validate checks the config and returns the API base URL.
func validate(cfg Config) (*url.URL, error) {
	if len(cfg.Repos) == 0 {
		return nil, errors.New("github: config.repos is empty (owner/name)")
	}
	for _, r := range cfg.Repos {
		if !repoRe.MatchString(r) {
			return nil, fmt.Errorf("github: repository %q is not owner/name", r)
		}
	}
	if _, err := parseSince(cfg.Since); err != nil {
		return nil, err
	}
	return APIBase(cfg.BaseURL)
}

// APIBase turns the configured base URL into the REST API root.
func APIBase(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = defaultAPI
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, errors.New("github: invalid base_url")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
		return nil, errors.New("github: base_url must be https (http only for loopback)")
	}
	u.RawQuery, u.Fragment, u.User = "", "", nil
	switch host := strings.ToLower(u.Hostname()); {
	case host == "github.com" || host == "www.github.com":
		return url.Parse(defaultAPI)
	case host == "api.github.com":
		u.Path = ""
	case strings.Trim(u.Path, "/") == "":
		u.Path = "/api/v3" // GitHub Enterprise Server
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u, nil
}

// WebHost is the host people and git origins use (github.com for the public API).
func WebHost(api *url.URL) string {
	if strings.EqualFold(api.Hostname(), "api.github.com") {
		return "github.com"
	}
	return api.Host
}

func isLoopback(host string) bool {
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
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
	return time.Time{}, fmt.Errorf("github: config.since %q is not YYYY-MM-DD or RFC 3339", s)
}

func (c *Connector) defaultSince() time.Time {
	t, _ := parseSince(c.cfg.Since) // validated in newConnector
	if t.IsZero() {
		t = c.baseTime.AddDate(0, -defaultMonths, 0)
	}
	return t.UTC()
}

// cursor is the JSON stored in sources.cursor.
type cursor struct {
	// Repo is the index into config.repos; len(repos) means "finished" and the
	// next run starts again at 0 with the stored Since values.
	Repo int `json:"i"`
	// Since: repo → newest updated_at stored (the next request asks for one
	// second earlier, so items sharing that second are seen again).
	Since map[string]string `json:"u,omitempty"`
	// Page is the page within Since when a whole page shared one updated_at.
	Page int `json:"p,omitempty"`
}

func parseCursor(raw string) (cursor, error) {
	cur := cursor{Since: map[string]string{}}
	if raw == "" {
		return cur, nil
	}
	if err := json.Unmarshal([]byte(raw), &cur); err != nil {
		return cur, fmt.Errorf("github: cursor: %w", err)
	}
	if cur.Since == nil {
		cur.Since = map[string]string{}
	}
	return cur, nil
}

func (c cursor) String() string {
	b, _ := json.Marshal(c) // map[string]string and ints never fail
	return string(b)
}

// Pull fetches one page of the issues list of one repository (issues and pull
// requests, oldest update first) with the details of every entry.
func (c *Connector) Pull(ctx context.Context, raw string) (connector.Batch, string, error) {
	cur, err := parseCursor(raw)
	if err != nil {
		return connector.Batch{}, raw, err
	}
	if cur.Repo >= len(c.cfg.Repos) {
		cur.Repo, cur.Page = 0, 0 // a new run after a finished one
	}
	repo := c.cfg.Repos[cur.Repo]
	stored := c.defaultSince()
	if s, ok := cur.Since[repo]; ok {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			stored = t
		}
	}
	page := max(cur.Page, 1)
	entries, more, err := c.listIssues(ctx, repo, stored.Add(-time.Second), page)
	if err != nil {
		return connector.Batch{}, raw, err
	}
	items, err := c.details(ctx, repo, entries)
	if err != nil {
		return connector.Batch{}, raw, err
	}
	newest := newestUpdate(entries)
	switch {
	case !more:
		if newest.After(stored) {
			cur.Since[repo] = newest.UTC().Format(tsLayout)
		}
		cur.Repo, cur.Page = cur.Repo+1, 0
	case newest.After(stored):
		cur.Since[repo], cur.Page = newest.UTC().Format(tsLayout), 0
	default:
		cur.Page = page + 1 // a full page of one second: walk it by page number
	}
	done := cur.Repo >= len(c.cfg.Repos)
	if done {
		log.Printf("github: pull finished, %d requests, %d rate-limited", c.api.requests.Load(), c.api.throttled.Load())
	}
	return connector.Batch{Items: items, Done: done}, cur.String(), nil
}

// Test checks the token (/user), repository access and the token's scopes.
func (c *Connector) Test(ctx context.Context) (connector.Scope, error) {
	sc := connector.Scope{}
	var me struct {
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	if _, err := c.api.getJSON(ctx, "/user", nil, &me); err != nil {
		return sc, fmt.Errorf("account check failed: %w", err)
	}
	sc.Account = firstNonEmpty(me.Login, me.Name)
	for _, repo := range c.cfg.Repos {
		var r struct {
			FullName string `json:"full_name"`
		}
		if _, err := c.api.getJSON(ctx, "/repos/"+repo, nil, &r); err != nil {
			return sc, fmt.Errorf("repository %s: %w", repo, err)
		}
		sc.Items++
	}
	sc.Granted, sc.Warnings = scopeReport(c.api.grantedScopes(), sc.Warnings)
	return sc, nil
}

// scopeReport splits the X-OAuth-Scopes header (classic tokens) and warns
// about write access. Fine-grained tokens send no header.
func scopeReport(header string, warnings []string) ([]string, []string) {
	var granted, risky []string
	for s := range strings.SplitSeq(header, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		granted = append(granted, s)
		if s == "repo" || s == "delete_repo" || strings.HasPrefix(s, "write:") || strings.HasPrefix(s, "admin:") || s == "workflow" {
			risky = append(risky, s)
		}
	}
	if len(risky) > 0 {
		warnings = append(warnings, "토큰에 쓰기·관리 범위가 있습니다("+strings.Join(risky, ", ")+
			"). atlas 는 읽기 API 만 호출하지만, 읽기 전용 fine-grained 토큰(Pull requests·Issues·Contents 읽기)을 권장합니다.")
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
