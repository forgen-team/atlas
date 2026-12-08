// Package jira is the Jira Cloud connector (DESIGN §5.2, kind "jira"): issues,
// comments and status transitions of the configured projects, read through
// the enhanced JQL search (/rest/api/3/search/jql, nextPageToken paging).
// Read-only.
package jira

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/connector/atlassian"
)

// Kind is the sources.kind this package registers.
const Kind = "jira"

func init() {
	connector.Register(Kind, func(src connector.Source, secret string) (connector.Connector, error) {
		return New(src, secret)
	})
}

// Config is sources.config_json of a Jira source.
type Config struct {
	Site     string   `json:"site"`
	Email    string   `json:"email"`
	Projects []string `json:"projects"`
	// Since limits the first pull: "2006-01-02" or RFC 3339.
	Since string `json:"since,omitempty"`
}

// Connector pulls one Jira site.
type Connector struct {
	cfg Config
	c   *atlassian.Client
	loc *time.Location // the token owner's time zone: JQL dates are read in it
}

// New builds the connector from a source row and its API token.
func New(src connector.Source, token string) (*Connector, error) {
	var cfg Config
	if err := json.Unmarshal(src.Config, &cfg); err != nil {
		return nil, fmt.Errorf("jira: config: %w", err)
	}
	if len(cfg.Projects) == 0 {
		return nil, errors.New("jira: config.projects is empty")
	}
	for _, p := range cfg.Projects {
		if !validKey(p) {
			return nil, fmt.Errorf("jira: invalid project key %q", p)
		}
	}
	c, err := atlassian.New(cfg.Site, cfg.Email, token)
	if err != nil {
		return nil, err
	}
	return &Connector{cfg: cfg, c: c}, nil
}

// validKey keeps JQL injection out: Jira project keys are letters, digits, _.
func validKey(k string) bool {
	if k == "" {
		return false
	}
	for _, r := range k {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// Test proves the token works and counts the visible projects.
func (j *Connector) Test(ctx context.Context) (connector.Scope, error) {
	me, err := j.c.Myself(ctx)
	if err != nil {
		return connector.Scope{}, err
	}
	var res struct {
		Total  int `json:"total"`
		Values []struct {
			Key string `json:"key"`
		} `json:"values"`
	}
	if err := j.c.GetJSON(ctx, "/rest/api/3/project/search", url.Values{"maxResults": {"1"}}, &res); err != nil {
		return connector.Scope{}, err
	}
	scope := connector.Scope{Account: firstNonEmpty(me.DisplayName, me.AccountID), Items: res.Total}
	missing, err := j.missingProjects(ctx)
	if err != nil {
		return scope, err
	}
	if len(missing) > 0 {
		scope.Warnings = append(scope.Warnings, "볼 수 없는 프로젝트: "+strings.Join(missing, ", "))
	}
	return scope, nil
}

func (j *Connector) missingProjects(ctx context.Context) ([]string, error) {
	q := url.Values{"maxResults": {"50"}, "keys": j.cfg.Projects}
	var res struct {
		Values []struct {
			Key string `json:"key"`
		} `json:"values"`
	}
	if err := j.c.GetJSON(ctx, "/rest/api/3/project/search", q, &res); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, v := range res.Values {
		seen[strings.ToUpper(v.Key)] = true
	}
	var missing []string
	for _, p := range j.cfg.Projects {
		if !seen[strings.ToUpper(p)] {
			missing = append(missing, p)
		}
	}
	return missing, nil
}

// state is the persisted cursor. Since is the lower bound of the running
// pass; Token continues it; Max is the newest updated seen so far and becomes
// Since once the pass ends.
type state struct {
	Since string `json:"since,omitempty"`
	Token string `json:"token,omitempty"`
	Max   string `json:"max,omitempty"`
}

func parseState(cursor string) (state, error) {
	var st state
	if cursor == "" {
		return st, nil
	}
	if err := json.Unmarshal([]byte(cursor), &st); err != nil {
		return st, fmt.Errorf("jira: bad cursor: %w", err)
	}
	return st, nil
}

// Pull fetches one page of issues updated since the cursor (oldest first).
func (j *Connector) Pull(ctx context.Context, cursor string) (connector.Batch, string, error) {
	st, err := parseState(cursor)
	if err != nil {
		return connector.Batch{}, "", err
	}
	if st.Since == "" {
		st.Since = j.cfg.Since
	}
	if err := j.ensureLocation(ctx); err != nil {
		return connector.Batch{}, "", err
	}
	jql, err := j.jql(st.Since)
	if err != nil {
		return connector.Batch{}, "", err
	}
	page, err := j.searchPage(ctx, jql, st.Token)
	if err != nil {
		return connector.Batch{}, "", err
	}
	var items []connector.Item
	for _, is := range page.Issues {
		its, err := j.issueItems(ctx, is)
		if err != nil {
			return connector.Batch{}, "", err
		}
		items = append(items, its...)
		st.Max = newer(st.Max, is.Fields.Updated)
	}
	if page.NextPageToken == "" {
		out := state{Since: firstNonEmpty(st.Max, st.Since)}
		return connector.Batch{Items: items, Done: true}, encode(out), nil
	}
	st.Token = page.NextPageToken
	return connector.Batch{Items: items}, encode(st), nil
}

func encode(st state) string {
	b, err := json.Marshal(st)
	if err != nil { // a struct of strings cannot fail to marshal
		panic(err)
	}
	return string(b)
}

func (j *Connector) ensureLocation(ctx context.Context) error {
	if j.loc != nil {
		return nil
	}
	me, err := j.c.Myself(ctx)
	if err != nil {
		return err
	}
	j.loc = time.UTC
	if me.TimeZone != "" {
		if l, err := time.LoadLocation(me.TimeZone); err == nil {
			j.loc = l
		}
	}
	return nil
}

// jql builds `project in (...) AND updated >= "<since>" ORDER BY updated ASC`.
// JQL dates have minute resolution in the user's time zone, so the bound is
// floored to the minute; the overlap is absorbed by connector.Upsert.
func (j *Connector) jql(since string) (string, error) {
	keys := make([]string, len(j.cfg.Projects))
	for i, p := range j.cfg.Projects {
		keys[i] = `"` + p + `"`
	}
	q := "project in (" + strings.Join(keys, ", ") + ")"
	if since != "" {
		t, err := parseTime(since, j.loc)
		if err != nil {
			return "", fmt.Errorf("jira: bad since %q: %w", since, err)
		}
		q += ` AND updated >= "` + t.In(j.loc).Format("2006-01-02 15:04") + `"`
	}
	return q + " ORDER BY updated ASC", nil
}

func parseTime(s string, loc *time.Location) (time.Time, error) {
	for _, layout := range []string{"2006-01-02T15:04:05.000-0700", time.RFC3339, "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("unrecognized time format")
}

// newer returns the later of two Jira timestamps.
func newer(a, b string) string {
	if a == "" {
		return b
	}
	ta, errA := parseTime(a, time.UTC)
	tb, errB := parseTime(b, time.UTC)
	if errA != nil || (errB == nil && tb.After(ta)) {
		return b
	}
	return a
}

type searchPage struct {
	Issues        []issue `json:"issues"`
	NextPageToken string  `json:"nextPageToken"`
}

const issueFields = "summary,description,status,issuetype,assignee,reporter,created,updated,issuelinks,parent,labels,project,comment"

func (j *Connector) searchPage(ctx context.Context, jql, token string) (searchPage, error) {
	q := url.Values{
		"jql":        {jql},
		"fields":     {issueFields},
		"expand":     {"changelog"},
		"maxResults": {strconv.Itoa(atlassian.PageSize)},
	}
	if token != "" {
		q.Set("nextPageToken", token)
	}
	var page searchPage
	err := j.c.GetJSON(ctx, "/rest/api/3/search/jql", q, &page)
	return page, err
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// sortHistories orders changelog entries oldest first.
func sortHistories(h []history) {
	sort.SliceStable(h, func(a, b int) bool { return h[a].Created < h[b].Created })
}
