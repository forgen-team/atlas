package viaclaude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
)

func init() {
	connector.Register(KindJira, func(src connector.Source, _ string) (connector.Connector, error) {
		return NewJira(src)
	})
}

// JiraConfig is sources.config_json of a jira-claude source.
type JiraConfig struct {
	Site     string   `json:"site,omitempty"`    // https://x.atlassian.net (optional)
	CloudID  string   `json:"cloudId,omitempty"` // optional: found from site when empty
	Projects []string `json:"projects"`
	// Since limits the first pull: "2006-01-02" or RFC 3339.
	Since           string `json:"since,omitempty"`
	MaxIssuesPerRun int    `json:"maxIssuesPerRun,omitempty"`
}

// jiraPageSize is small on purpose: one search result goes through the claude
// CLI's tool-output limit as a single text.
const (
	jiraPageSize        = 30
	jiraDefaultMaxRun   = 500
	jiraCommentsPage    = 100
	jiraMaxCommentCalls = 60 // stops a comment list that never ends
)

var jiraFields = []any{"summary", "description", "comment", "assignee", "reporter", "status", "issuetype",
	"parent", "issuelinks", "labels", "created", "updated", "project"}

// jiraLeanFields re-read an issue too large to pass whole: description and
// comments then come by their own calls.
var jiraLeanFields = []any{"summary", "assignee", "reporter", "status", "issuetype",
	"parent", "issuelinks", "labels", "created", "updated", "project"}

// JiraConnector reads Jira through the Atlassian plugin connected to Claude.
type JiraConnector struct {
	cfg  JiraConfig
	c    Caller
	site *atlSite
}

// NewJira builds the connector; there is no secret (the login is Claude's).
func NewJira(src connector.Source) (*JiraConnector, error) {
	var cfg JiraConfig
	if err := json.Unmarshal(src.Config, &cfg); err != nil {
		return nil, fmt.Errorf("jira-claude: config: %w", err)
	}
	if len(cfg.Projects) == 0 {
		return nil, errors.New("jira-claude: config.projects is empty")
	}
	for _, p := range cfg.Projects {
		if !atlValidKey(p) {
			return nil, fmt.Errorf("jira-claude: invalid project key %q", p)
		}
	}
	if err := atlCheckSite(cfg.Site, cfg.CloudID); err != nil {
		return nil, err
	}
	if cfg.Since != "" {
		if _, err := atlParseTime(cfg.Since, time.UTC); err != nil {
			return nil, fmt.Errorf("jira-claude: since: %w", err)
		}
	}
	return &JiraConnector{cfg: cfg, c: newCaller()}, nil
}

func (j *JiraConnector) ensureSite(ctx context.Context) (atlSite, error) {
	if j.site != nil {
		return *j.site, nil
	}
	s, err := atlResolveSite(ctx, j.c, j.cfg.Site, j.cfg.CloudID, "jira", false)
	if err != nil {
		return atlSite{}, err
	}
	j.site = &s
	return s, nil
}

// Test checks that Claude reaches the site with Jira and sees every project.
func (j *JiraConnector) Test(ctx context.Context) (connector.Scope, error) {
	s, err := atlResolveSite(ctx, j.c, j.cfg.Site, j.cfg.CloudID, "jira", true)
	if err != nil {
		return connector.Scope{}, err
	}
	j.site = &s
	acc, err := atlAccount(ctx, j.c)
	if err != nil {
		return connector.Scope{}, err
	}
	scope := connector.Scope{Account: acc, Granted: []string{"Claude Atlassian 커넥터(" + s.base + ")"}}
	var missing []string
	for _, p := range j.cfg.Projects {
		var res struct {
			Issues []json.RawMessage `json:"issues"`
		}
		err := atlCallJSON(ctx, j.c, toolSearchJQL, map[string]any{
			"cloudId": s.cloudID, "jql": `project = "` + p + `"`, "fields": []any{"project"}, "maxResults": 1,
		}, &res)
		if err != nil || len(res.Issues) == 0 {
			missing = append(missing, p)
			continue
		}
		scope.Items++
	}
	if len(missing) > 0 {
		scope.Warnings = append(scope.Warnings, "볼 수 없는 프로젝트: "+strings.Join(missing, ", "))
	}
	return scope, nil
}

// jiraState is the persisted cursor. Since is the watermark of the previous
// pass (the newest updated it saw, or config since) and Seen the issues
// updated exactly at it; Max/MSeen are the next ones while the pass runs.
// Token continues the search; N counts issues collected this pass; PS is the
// page size to start the next search with (smaller after a too-large result).
type jiraState struct {
	Since string   `json:"since,omitempty"`
	Seen  []string `json:"seen,omitempty"`
	Token string   `json:"token,omitempty"`
	Max   string   `json:"max,omitempty"`
	MSeen []string `json:"mseen,omitempty"`
	N     int      `json:"n,omitempty"`
	PS    int      `json:"ps,omitempty"`
}

// collected reports whether the previous pass already took this issue: older
// than the watermark, or on it and seen. A date-only since (config) is not a
// watermark, so nothing is skipped by it.
func (st *jiraState) collected(key, updated string) bool {
	if len(st.Since) <= len("2006-01-02") {
		return false
	}
	since, err := atlParseTime(st.Since, time.UTC)
	if err != nil {
		return false
	}
	t, err := atlParseTime(updated, time.UTC)
	if err != nil {
		return false
	}
	return t.Before(since) || t.Equal(since) && slices.Contains(st.Seen, key)
}

func (st *jiraState) observe(key, updated string) {
	t, err := atlParseTime(updated, time.UTC)
	if err != nil {
		return
	}
	m, err := atlParseTime(st.Max, time.UTC)
	switch {
	case st.Max == "" || err != nil || t.After(m):
		st.Max, st.MSeen = updated, []string{key}
	case t.Equal(m):
		st.MSeen = append(st.MSeen, key)
	}
}

// finish turns a completed pass into the state of the next one. When
// nothing newer than the old watermark came, its seen issues are kept too.
func (st *jiraState) finish() jiraState {
	if st.Max == "" {
		return jiraState{Since: st.Since, Seen: st.Seen}
	}
	next := jiraState{Since: st.Max, Seen: st.MSeen}
	if len(st.Since) > len("2006-01-02") {
		old, err1 := atlParseTime(st.Since, time.UTC)
		m, err2 := atlParseTime(st.Max, time.UTC)
		if err1 == nil && err2 == nil && old.Equal(m) {
			next.Seen = append(slices.Clone(st.Seen), st.MSeen...)
		}
	}
	return next
}

// Pull reads one search page of issues updated since the cursor, oldest
// first. The JQL bound reaches a day before the watermark (JQL reads times in
// the user's zone, which the connector does not know); issues the previous
// pass already took are dropped here without their comment calls.
func (j *JiraConnector) Pull(ctx context.Context, cursor string) (connector.Batch, string, error) {
	var st jiraState
	if cursor != "" {
		if err := json.Unmarshal([]byte(cursor), &st); err != nil {
			return connector.Batch{}, "", fmt.Errorf("jira-claude: bad cursor: %w", err)
		}
	}
	if st.Since == "" {
		st.Since = j.cfg.Since
	}
	s, err := j.ensureSite(ctx)
	if err != nil {
		return connector.Batch{}, "", err
	}
	jql, err := jiraJQL(j.cfg.Projects, st.Since)
	if err != nil {
		return connector.Batch{}, "", err
	}
	capN := atlLimit(j.cfg.MaxIssuesPerRun, jiraDefaultMaxRun)
	want := st.PS
	if want <= 0 {
		want = jiraPageSize
	}
	page, used, lean, err := j.searchPage(ctx, s, jql, st.Token, want)
	if err != nil {
		return connector.Batch{}, "", err
	}
	nextPS := used
	if used == want {
		nextPS = atlGrow(used, jiraPageSize)
	}
	if nextPS == jiraPageSize {
		nextPS = 0 // the default is not stored
	}
	var items []connector.Item
	for _, is := range page.Issues {
		if st.N >= capN {
			break
		}
		if st.collected(is.Key, is.Fields.Updated) {
			continue
		}
		its, err := j.issueItems(ctx, s, is, lean)
		if err != nil {
			return connector.Batch{}, "", err
		}
		items = append(items, its...)
		st.observe(is.Key, is.Fields.Updated)
		st.N++
	}
	if page.IsLast || page.NextPageToken == "" || st.N >= capN {
		next := st.finish()
		next.PS = nextPS
		return connector.Batch{Items: items, Done: true}, atlEncode(next), nil
	}
	st.Token, st.PS = page.NextPageToken, nextPS
	return connector.Batch{Items: items}, atlEncode(st), nil
}

// searchPage reads the page at token with up to want issues. A result too
// large for the CLI is asked again at the same place with half as many; when
// even one issue is too large it is read without description and comments
// (lean). It returns the page size that went through.
func (j *JiraConnector) searchPage(ctx context.Context, s atlSite, jql, token string, want int) (page jiraPage, used int, lean bool, err error) {
	args := map[string]any{"cloudId": s.cloudID, "jql": jql, "fields": jiraFields, "view": "full",
		"responseContentFormat": "markdown"}
	if token != "" {
		args["nextPageToken"] = token
	}
	for size := want; ; size = atlShrink(size) {
		args["maxResults"] = size
		page = jiraPage{}
		err = atlCallJSON(ctx, j.c, toolSearchJQL, args, &page)
		if !errors.Is(err, ErrTooLarge) {
			return page, size, false, err
		}
		if size == 1 {
			break
		}
	}
	args["fields"] = jiraLeanFields
	page = jiraPage{}
	err = atlCallJSON(ctx, j.c, toolSearchJQL, args, &page)
	return page, 1, true, err
}

func atlEncode(v any) string {
	b, err := json.Marshal(v)
	if err != nil { // structs of strings, ints and slices cannot fail
		panic(err)
	}
	return string(b)
}

// jiraJQL builds `project in (...) AND updated >= "<date>" ORDER BY updated ASC`.
// A config date stays as written. A watermark becomes the UTC date of 24h
// before it: read as midnight in any zone (UTC-12..+14) that is still before
// the watermark, so a zone mismatch can only overlap, never skip. The overlap
// is dropped by jiraState.collected and absorbed by connector.Upsert.
func jiraJQL(projects []string, since string) (string, error) {
	q := "project in (" + atlQuoteKeys(projects) + ")"
	if since != "" {
		t, err := atlParseTime(since, time.UTC)
		if err != nil {
			return "", fmt.Errorf("jira-claude: %w", err)
		}
		bound := since
		if len(since) > len("2006-01-02") {
			bound = t.UTC().Add(-24 * time.Hour).Format("2006-01-02")
		}
		q += ` AND updated >= "` + bound + `"`
	}
	return q + " ORDER BY updated ASC", nil
}

type jiraUser struct {
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
}

func (u *jiraUser) name() string {
	if u == nil {
		return ""
	}
	return u.DisplayName
}

type jiraNamed struct {
	Name string `json:"name"`
}

type jiraComment struct {
	ID      string    `json:"id"`
	Author  *jiraUser `json:"author"`
	Body    string    `json:"body"`
	Created string    `json:"created"`
	Updated string    `json:"updated"`
}

type jiraLinked struct {
	Key string `json:"key"`
}

type jiraIssue struct {
	Key    string `json:"key"`
	Fields struct {
		Summary     string `json:"summary"`
		Description string `json:"description"`
		Status      struct {
			Name           string    `json:"name"`
			StatusCategory jiraNamed `json:"statusCategory"`
		} `json:"status"`
		IssueType jiraNamed `json:"issuetype"`
		Assignee  *jiraUser `json:"assignee"`
		Reporter  *jiraUser `json:"reporter"`
		Created   string    `json:"created"`
		Updated   string    `json:"updated"`
		Labels    []string  `json:"labels"`
		Project   struct {
			Key string `json:"key"`
		} `json:"project"`
		Parent *struct {
			Key    string `json:"key"`
			Fields struct {
				IssueType jiraNamed `json:"issuetype"`
			} `json:"fields"`
		} `json:"parent"`
		IssueLinks []struct {
			Type struct {
				Name    string `json:"name"`
				Inward  string `json:"inward"`
				Outward string `json:"outward"`
			} `json:"type"`
			InwardIssue  *jiraLinked `json:"inwardIssue"`
			OutwardIssue *jiraLinked `json:"outwardIssue"`
		} `json:"issuelinks"`
		Comment struct {
			Comments []jiraComment `json:"comments"`
			Total    int           `json:"total"`
		} `json:"comment"`
	} `json:"fields"`
}

type jiraPage struct {
	Issues        []jiraIssue `json:"issues"`
	NextPageToken string      `json:"nextPageToken"`
	IsLast        bool        `json:"isLast"`
}

// issueItems turns one issue into its issue item plus one item per comment
// (same kinds, ids and meta as the token connector "jira"). A lean issue gets
// its description from getJiraIssue; whatever stays too large is left out and
// the issue's meta says "truncated".
func (j *JiraConnector) issueItems(ctx context.Context, s atlSite, is jiraIssue, lean bool) ([]connector.Item, error) {
	truncated := false
	if lean {
		desc, ok, err := j.description(ctx, s, is.Key)
		if err != nil {
			return nil, err
		}
		is.Fields.Description, truncated = desc, !ok
	}
	comments, cut, err := j.allComments(ctx, s, is, lean)
	if err != nil {
		return nil, err
	}
	issue := jiraIssueItem(is, s.base)
	if truncated || cut {
		issue.Meta["truncated"] = true
	}
	items := []connector.Item{issue}
	for _, c := range comments {
		items = append(items, connector.Item{
			Kind:             "issue_comment",
			ExternalID:       c.ID,
			ParentExternalID: is.Key,
			URL:              s.base + "/browse/" + is.Key + "?focusedCommentId=" + c.ID,
			Author:           c.Author.name(),
			CreatedAt:        c.Created,
			UpdatedAt:        atlFirst(c.Updated, c.Created),
			Body:             atlRichText(c.Body),
			Meta:             map[string]any{"issue": is.Key},
		})
	}
	return items, nil
}

func jiraIssueItem(is jiraIssue, base string) connector.Item {
	f := is.Fields
	links := make([]map[string]string, 0, len(f.IssueLinks))
	for _, l := range f.IssueLinks {
		switch {
		case l.OutwardIssue != nil:
			links = append(links, map[string]string{"type": l.Type.Name, "relation": l.Type.Outward, "key": l.OutwardIssue.Key})
		case l.InwardIssue != nil:
			links = append(links, map[string]string{"type": l.Type.Name, "relation": l.Type.Inward, "key": l.InwardIssue.Key})
		}
	}
	project := f.Project.Key
	if project == "" {
		project, _, _ = strings.Cut(is.Key, "-")
	}
	meta := map[string]any{
		"key":             is.Key,
		"project":         project,
		"status":          f.Status.Name,
		"status_category": f.Status.StatusCategory.Name,
		"type":            f.IssueType.Name,
		"assignee":        f.Assignee.name(),
		"reporter":        f.Reporter.name(),
		"labels":          f.Labels,
		"links":           links,
		// the search is read without changelog (it is large); status
		// history is not collected through Claude.
		"transitions": []map[string]string{},
	}
	if f.Parent != nil {
		meta["parent"] = f.Parent.Key
		if t := f.Parent.Fields.IssueType.Name; strings.EqualFold(t, "Epic") || t == "에픽" {
			meta["epic"] = f.Parent.Key
		}
	}
	body := "상태: " + f.Status.Name + "\n유형: " + f.IssueType.Name + "\n담당: " + f.Assignee.name()
	if desc := atlRichText(f.Description); desc != "" {
		body += "\n\n" + desc
	}
	return connector.Item{
		Kind:       "issue",
		ExternalID: is.Key,
		URL:        base + "/browse/" + is.Key,
		Author:     f.Reporter.name(),
		CreatedAt:  f.Created,
		UpdatedAt:  f.Updated,
		Title:      f.Summary,
		Body:       body,
		Meta:       meta,
	}
}

// description reads one issue's description alone; ok is false when even
// that is too large to pass.
func (j *JiraConnector) description(ctx context.Context, s atlSite, key string) (string, bool, error) {
	var res struct {
		Fields struct {
			Description string `json:"description"`
		} `json:"fields"`
	}
	err := atlCallJSON(ctx, j.c, toolGetIssue, map[string]any{"cloudId": s.cloudID, "issueIdOrKey": key,
		"fields": []any{"description"}, "fieldsByKeys": true, "responseContentFormat": "markdown"}, &res)
	if errors.Is(err, ErrTooLarge) {
		return "", false, nil
	}
	return res.Fields.Description, err == nil, err
}

// allComments returns the comments inlined in the search result and lists
// them when the issue has more than the search returned (or none came, lean).
// A page too large is asked again with half as many; a single comment too
// large is skipped and reported as cut.
func (j *JiraConnector) allComments(ctx context.Context, s atlSite, is jiraIssue, lean bool) ([]jiraComment, bool, error) {
	got := is.Fields.Comment.Comments
	if !lean && len(got) >= is.Fields.Comment.Total {
		return got, false, nil
	}
	var all []jiraComment
	start, size, cut := 0, jiraCommentsPage, false
	for range jiraMaxCommentCalls {
		var res struct {
			Comments []jiraComment `json:"comments"`
			IsLast   bool          `json:"isLast"`
			Total    int           `json:"total"`
		}
		err := atlCallJSON(ctx, j.c, toolComments, map[string]any{"cloudId": s.cloudID, "issueIdOrKey": is.Key,
			"startAt": start, "maxResults": size, "orderBy": "created"}, &res)
		switch {
		case errors.Is(err, ErrTooLarge) && size > 1:
			size = atlShrink(size)
			continue
		case errors.Is(err, ErrTooLarge):
			start++
			cut = true
			continue
		case err != nil:
			return nil, false, err
		}
		all = append(all, res.Comments...)
		start += len(res.Comments)
		if res.IsLast || len(res.Comments) == 0 || start >= res.Total {
			break
		}
		size = atlGrow(size, jiraCommentsPage)
	}
	return all, cut, nil
}

func atlFirst(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}
