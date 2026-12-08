package viaclaude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
)

// KindBitbucket is the Bitbucket pull-request source read through Claude.
const KindBitbucket = "bitbucket-claude"

func init() {
	connector.Register(KindBitbucket, func(src connector.Source, _ string) (connector.Connector, error) {
		return NewBitbucket(src)
	})
}

// toolExecuteRead runs a named read operation of the Atlassian plugin. The
// plugin serves Bitbucket only this way; atlCallJSON lets a name through only
// when it is in bbReadOps.
const toolExecuteRead = "mcp__plugin_atlassian_atlassian__executeRead"

// bbReadOps are the only operations executeRead may run (all read tier).
var bbReadOps = map[string]bool{
	"listBitbucketRepoPullRequests":        true,
	"getBitbucketRepoPullRequest":          true,
	"listBitbucketRepoPullRequestComments": true,
	"getBitbucketRepoPullRequestDiff":      true,
	"listBitbucketRepoCommitPullRequests":  true,
}

// BitbucketConfig is sources.config_json of a bitbucket-claude source.
type BitbucketConfig struct {
	Site      string   `json:"site,omitempty"`
	CloudID   string   `json:"cloudId,omitempty"`
	Workspace string   `json:"workspace"`
	Repos     []string `json:"repos"`
	// Since limits the first pull (YYYY-MM-DD or RFC 3339); default 24 months.
	Since        string `json:"since,omitempty"`
	MaxPrsPerRun int    `json:"maxPrsPerRun,omitempty"`
}

const (
	bbPageSize      = 30
	bbCommentsPage  = 100
	bbMaxCmtCalls   = 60
	bbDefaultMaxRun = 200
	bbDefaultMonths = 24
)

var (
	bbSlug = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	// every state, as the token connector reads; the plugin's state input
	// takes one value only, so the states go into the BBQL filter.
	bbStates   = `(state = "OPEN" OR state = "MERGED" OR state = "DECLINED" OR state = "SUPERSEDED")`
	bbPRFields = []any{"values.id", "values.title", "values.description", "values.state", "values.draft",
		"values.comment_count", "values.created_on", "values.updated_on", "values.author.display_name",
		"values.author.nickname", "values.source.branch.name", "values.destination.branch.name",
		"values.merge_commit.hash", "values.participants", "values.links.html.href", "next"}
	bbLeanPRFields  = slices.DeleteFunc(slices.Clone(bbPRFields), func(f any) bool { return f == "values.description" })
	bbCommentFields = []any{"values.id", "values.deleted", "values.pending", "values.created_on", "values.updated_on",
		"values.content.raw", "values.user.display_name", "values.user.nickname", "values.parent.id",
		"values.inline.path", "values.inline.from", "values.inline.to", "values.links.html.href", "next"}
)

// BitbucketConnector reads pull requests through the Atlassian plugin
// connected to Claude. Items match the token connector "bitbucket".
type BitbucketConnector struct {
	cfg  BitbucketConfig
	c    Caller
	site *atlSite
	now  func() time.Time
}

// NewBitbucket builds the connector; there is no secret.
func NewBitbucket(src connector.Source) (*BitbucketConnector, error) {
	var cfg BitbucketConfig
	if err := json.Unmarshal(src.Config, &cfg); err != nil {
		return nil, fmt.Errorf("bitbucket-claude: config: %w", err)
	}
	if !bbSlug.MatchString(cfg.Workspace) {
		return nil, fmt.Errorf("bitbucket-claude: invalid workspace %q", cfg.Workspace)
	}
	if len(cfg.Repos) == 0 {
		return nil, errors.New("bitbucket-claude: config.repos is empty")
	}
	for _, r := range cfg.Repos {
		if !bbSlug.MatchString(r) {
			return nil, fmt.Errorf("bitbucket-claude: invalid repo %q", r)
		}
	}
	if err := atlCheckSite(cfg.Site, cfg.CloudID); err != nil {
		return nil, err
	}
	if cfg.Since != "" {
		if _, err := atlParseTime(cfg.Since, time.UTC); err != nil {
			return nil, fmt.Errorf("bitbucket-claude: since: %w", err)
		}
	}
	return &BitbucketConnector{cfg: cfg, c: newCaller(), now: time.Now}, nil
}

func (b *BitbucketConnector) ensureSite(ctx context.Context) (atlSite, error) {
	if b.site != nil {
		return *b.site, nil
	}
	s, err := atlResolveSite(ctx, b.c, b.cfg.Site, b.cfg.CloudID, "bitbucket", false)
	if err != nil {
		return atlSite{}, err
	}
	b.site = &s
	return s, nil
}

// read runs one allowed Bitbucket operation and decodes its result.
func (b *BitbucketConnector) read(ctx context.Context, s atlSite, op string, inputs map[string]any, fields []any, out any) error {
	inputs["workspaceId"] = b.cfg.Workspace
	args := map[string]any{"name": op, "cloudId": s.cloudID, "inputs": inputs}
	if fields != nil {
		args["responseFields"] = fields
	}
	return atlCallJSON(ctx, b.c, toolExecuteRead, args, out)
}

// Test checks that Claude reaches Bitbucket on the site and sees every repo.
func (b *BitbucketConnector) Test(ctx context.Context) (connector.Scope, error) {
	s, err := atlResolveSite(ctx, b.c, b.cfg.Site, b.cfg.CloudID, "bitbucket", true)
	if err != nil {
		return connector.Scope{}, err
	}
	b.site = &s
	acc, err := atlAccount(ctx, b.c)
	if err != nil {
		return connector.Scope{}, err
	}
	scope := connector.Scope{Account: acc, Granted: []string{"Claude Atlassian 커넥터(Bitbucket " + b.cfg.Workspace + ")"}}
	var missing []string
	for _, r := range b.cfg.Repos {
		var page bbPRPage
		err := b.read(ctx, s, "listBitbucketRepoPullRequests", map[string]any{"repoId": r, "pagelen": 1},
			[]any{"values.id"}, &page)
		if err != nil {
			missing = append(missing, r)
			continue
		}
		scope.Items++
	}
	if len(missing) > 0 {
		scope.Warnings = append(scope.Warnings, "볼 수 없는 저장소: "+strings.Join(missing, ", "))
	}
	return scope, nil
}

// bbState is the persisted cursor. Repo indexes config.repos (len = the run
// finished); Since holds each repo's watermark (newest updated_on stored).
// The plugin lists newest update first, so a repo's pass walks down: Upper is
// the oldest updated_on taken so far in the pass and USeen the PRs taken at
// exactly that time; Max is the newest updated_on of the pass and becomes the
// watermark when it ends. N counts PRs this run; PS is the page size to ask
// for when it is smaller than bbPageSize (after a too-large result).
type bbState struct {
	Repo  int               `json:"i"`
	Since map[string]string `json:"u,omitempty"`
	Max   string            `json:"m,omitempty"`
	Upper string            `json:"b,omitempty"`
	USeen []int             `json:"s,omitempty"`
	N     int               `json:"n,omitempty"`
	PS    int               `json:"ps,omitempty"`
}

// Pull reads one page of pull requests of one repository with their
// comments, always the newest page below Upper — no page numbers, so the
// page size can change between calls.
func (b *BitbucketConnector) Pull(ctx context.Context, cursor string) (connector.Batch, string, error) {
	st := bbState{Since: map[string]string{}}
	if cursor != "" {
		if err := json.Unmarshal([]byte(cursor), &st); err != nil {
			return connector.Batch{}, "", fmt.Errorf("bitbucket-claude: bad cursor: %w", err)
		}
		if st.Since == nil {
			st.Since = map[string]string{}
		}
	}
	if st.Repo >= len(b.cfg.Repos) {
		st.Repo = 0
	}
	s, err := b.ensureSite(ctx)
	if err != nil {
		return connector.Batch{}, "", err
	}
	repo := b.cfg.Repos[st.Repo]
	q, err := b.bbql(st.Since[repo], st.Upper)
	if err != nil {
		return connector.Batch{}, "", err
	}
	want := st.PS
	if want <= 0 {
		want = bbPageSize
	}
	page, used, lean, err := b.listPage(ctx, s, repo, q, want)
	if err != nil {
		return connector.Batch{}, "", fmt.Errorf("bitbucket-claude: %s: %w", repo, err)
	}
	st.PS = used
	if used == want {
		st.PS = atlGrow(used, bbPageSize)
	}
	if st.PS == bbPageSize {
		st.PS = 0
	}
	capN := atlLimit(b.cfg.MaxPrsPerRun, bbDefaultMaxRun)
	var items []connector.Item
	upper, useen := st.Upper, st.USeen
	handled := 0
	for _, pr := range page.Values {
		if st.N >= capN {
			break
		}
		handled++
		if pr.UpdatedOn == st.Upper && slices.Contains(st.USeen, pr.ID) {
			continue
		}
		its, err := b.prItems(ctx, s, repo, pr, lean)
		if err != nil {
			return connector.Batch{}, "", err
		}
		items = append(items, its...)
		st.Max = bbLater(st.Max, pr.UpdatedOn)
		if pr.UpdatedOn == upper {
			useen = append(useen, pr.ID)
		} else {
			upper, useen = pr.UpdatedOn, []int{pr.ID}
		}
		st.N++
	}
	more := handled < len(page.Values) || page.Next != ""
	if more && upper != st.Upper || more && len(useen) > len(st.USeen) {
		st.Upper, st.USeen = upper, useen
		if st.N >= capN {
			st.N = 0
			return connector.Batch{Items: items, Done: true}, atlEncode(st), nil
		}
		return connector.Batch{Items: items}, atlEncode(st), nil
	}
	// the repo's pass is over (or no progress could be made below Upper)
	if st.Max != "" {
		st.Since[repo] = st.Max
	}
	st.Repo++
	st.Max, st.Upper, st.USeen = "", "", nil
	done := st.Repo >= len(b.cfg.Repos)
	if done {
		st.N = 0
	}
	return connector.Batch{Items: items, Done: done}, atlEncode(st), nil
}

// listPage reads the newest page matching q with up to want PRs. A result
// too large for the CLI is asked again with half as many; when one PR is too
// large it is read without its description (lean).
func (b *BitbucketConnector) listPage(ctx context.Context, s atlSite, repo, q string, want int) (page bbPRPage, used int, lean bool, err error) {
	for size := want; ; size = atlShrink(size) {
		page = bbPRPage{}
		err = b.read(ctx, s, "listBitbucketRepoPullRequests",
			map[string]any{"repoId": repo, "q": q, "page": 1, "pagelen": size}, bbPRFields, &page)
		if !errors.Is(err, ErrTooLarge) {
			return page, size, false, err
		}
		if size == 1 {
			break
		}
	}
	page = bbPRPage{}
	err = b.read(ctx, s, "listBitbucketRepoPullRequests",
		map[string]any{"repoId": repo, "q": q, "page": 1, "pagelen": 1}, bbLeanPRFields, &page)
	return page, 1, true, err
}

// prItems maps one PR and its comments. A lean PR gets its description from
// getBitbucketRepoPullRequest; what stays too large is left out and the PR's
// meta says "truncated".
func (b *BitbucketConnector) prItems(ctx context.Context, s atlSite, repo string, pr bbPR, lean bool) ([]connector.Item, error) {
	truncated := false
	if lean {
		var full struct {
			Description string `json:"description"`
		}
		err := b.read(ctx, s, "getBitbucketRepoPullRequest", map[string]any{"repoId": repo, "prId": pr.ID},
			[]any{"description"}, &full)
		switch {
		case errors.Is(err, ErrTooLarge):
			truncated = true
		case err != nil:
			return nil, err
		}
		pr.Description = full.Description
	}
	var comments []connector.Item
	if pr.CommentCount > 0 {
		cs, cut, err := b.comments(ctx, s, repo, pr.ID)
		if err != nil {
			return nil, err
		}
		comments, truncated = cs, truncated || cut
	}
	item := bbPRItem(repo, pr)
	if truncated {
		item.Meta["truncated"] = true
	}
	return append([]connector.Item{item}, comments...), nil
}

// bbql builds `updated_on > <since> [AND updated_on <= <upper>] AND (states)`.
// Times are re-formatted from parsed values, never copied into the filter.
// The upper bound is inclusive: a PR on it comes again and Upsert absorbs it.
func (b *BitbucketConnector) bbql(since, upper string) (string, error) {
	lo := since
	if lo == "" {
		lo = b.cfg.Since
	}
	var t time.Time
	if lo == "" {
		t = b.now().AddDate(0, -bbDefaultMonths, 0)
	} else {
		var err error
		if t, err = atlParseTime(lo, time.UTC); err != nil {
			return "", fmt.Errorf("bitbucket-claude: %w", err)
		}
	}
	q := "updated_on > " + t.UTC().Format(time.RFC3339Nano)
	if upper != "" {
		u, err := atlParseTime(upper, time.UTC)
		if err != nil {
			return "", fmt.Errorf("bitbucket-claude: %w", err)
		}
		q += " AND updated_on <= " + u.UTC().Format(time.RFC3339Nano)
	}
	return q + " AND " + bbStates, nil
}

func bbLater(a, b string) string {
	if a == "" {
		return b
	}
	ta, errA := atlParseTime(a, time.UTC)
	tb, errB := atlParseTime(b, time.UTC)
	if errA != nil || (errB == nil && tb.After(ta)) {
		return b
	}
	return a
}

type bbAccount struct {
	DisplayName string `json:"display_name"`
	Nickname    string `json:"nickname"`
}

func (a *bbAccount) name() string {
	if a == nil {
		return ""
	}
	return atlFirst(a.DisplayName, a.Nickname)
}

type bbLinks struct {
	HTML struct {
		Href string `json:"href"`
	} `json:"html"`
}

type bbBranch struct {
	Branch struct {
		Name string `json:"name"`
	} `json:"branch"`
}

type bbPR struct {
	ID           int        `json:"id"`
	Title        string     `json:"title"`
	Description  string     `json:"description"`
	State        string     `json:"state"`
	Draft        bool       `json:"draft"`
	CommentCount int        `json:"comment_count"`
	CreatedOn    string     `json:"created_on"`
	UpdatedOn    string     `json:"updated_on"`
	Author       *bbAccount `json:"author"`
	Source       bbBranch   `json:"source"`
	Destination  bbBranch   `json:"destination"`
	MergeCommit  *struct {
		Hash string `json:"hash"`
	} `json:"merge_commit"`
	Participants []struct {
		Approved bool       `json:"approved"`
		User     *bbAccount `json:"user"`
	} `json:"participants"`
	Links bbLinks `json:"links"`
}

type bbPRPage struct {
	Values []bbPR `json:"values"`
	Next   string `json:"next"`
}

func bbExternalID(repo string, id int) string { return fmt.Sprintf("%s#%d", repo, id) }

// bbPRItem maps a pull request exactly as the token connector's prItem does.
func bbPRItem(repo string, pr bbPR) connector.Item {
	merge := ""
	if pr.MergeCommit != nil {
		merge = pr.MergeCommit.Hash
	}
	var approvers []string
	for _, p := range pr.Participants {
		if p.Approved && p.User.name() != "" {
			approvers = append(approvers, p.User.name())
		}
	}
	var body strings.Builder
	fmt.Fprintf(&body, "state: %s\nbranch: %s -> %s\n", pr.State, pr.Source.Branch.Name, pr.Destination.Branch.Name)
	if merge != "" {
		fmt.Fprintf(&body, "merge_commit: %s\n", merge)
	}
	body.WriteString("\n" + pr.Description)
	return connector.Item{
		Kind: "pr", ExternalID: bbExternalID(repo, pr.ID), URL: pr.Links.HTML.Href, Author: pr.Author.name(),
		CreatedAt: pr.CreatedOn, UpdatedAt: pr.UpdatedOn, Version: pr.UpdatedOn,
		Title: pr.Title, Body: body.String(),
		Meta: map[string]any{
			"repo": repo, "id": pr.ID, "state": pr.State, "draft": pr.Draft,
			"source_branch": pr.Source.Branch.Name, "destination_branch": pr.Destination.Branch.Name,
			"merge_commit": merge, "author": pr.Author.name(), "approvers": approvers, "comment_count": pr.CommentCount,
		},
	}
}

type bbComment struct {
	ID        int    `json:"id"`
	Deleted   bool   `json:"deleted"`
	Pending   bool   `json:"pending"`
	CreatedOn string `json:"created_on"`
	UpdatedOn string `json:"updated_on"`
	Content   struct {
		Raw string `json:"raw"`
	} `json:"content"`
	User   *bbAccount `json:"user"`
	Parent *struct {
		ID int `json:"id"`
	} `json:"parent"`
	Inline *struct {
		Path string `json:"path"`
		From *int   `json:"from"`
		To   *int   `json:"to"`
	} `json:"inline"`
	Links bbLinks `json:"links"`
}

// comments lists a PR's comments by offset. A page too large is asked again
// with fewer (a size that divides the offset, so page numbers still line up);
// a single comment too large is skipped and reported as cut.
func (b *BitbucketConnector) comments(ctx context.Context, s atlSite, repo string, prID int) ([]connector.Item, bool, error) {
	var items []connector.Item
	off, target, cut := 0, bbCommentsPage, false
	for range bbMaxCmtCalls {
		size := bbFit(off, target)
		var page struct {
			Values []bbComment `json:"values"`
			Next   string      `json:"next"`
		}
		err := b.read(ctx, s, "listBitbucketRepoPullRequestComments",
			map[string]any{"repoId": repo, "prId": prID, "page": off/size + 1, "pagelen": size}, bbCommentFields, &page)
		switch {
		case errors.Is(err, ErrTooLarge) && size > 1:
			target = atlShrink(size)
			continue
		case errors.Is(err, ErrTooLarge):
			off++
			cut = true
			continue
		case err != nil:
			return nil, false, fmt.Errorf("bitbucket-claude: %s: comments of PR %d: %w", repo, prID, err)
		}
		for _, cm := range page.Values {
			if !cm.Deleted {
				items = append(items, bbCommentItem(repo, prID, cm))
			}
		}
		if page.Next == "" || len(page.Values) == 0 {
			break
		}
		off += size
		target = atlGrow(size, bbCommentsPage)
	}
	return items, cut, nil
}

// bbFit is the largest page size up to want that divides off.
func bbFit(off, want int) int {
	for l := max(want, 1); l > 1; l-- {
		if off%l == 0 {
			return l
		}
	}
	return 1
}

// bbCommentItem maps a comment exactly as the token connector's commentItem.
func bbCommentItem(repo string, prID int, cm bbComment) connector.Item {
	parent := bbExternalID(repo, prID)
	meta := map[string]any{"repo": repo, "pr_id": prID, "comment_id": cm.ID, "pending": cm.Pending}
	if cm.Parent != nil {
		meta["parent_comment_id"] = cm.Parent.ID
	}
	if cm.Inline != nil {
		meta["inline"] = map[string]any{"path": cm.Inline.Path, "from": cm.Inline.From, "to": cm.Inline.To}
	}
	updated := atlFirst(cm.UpdatedOn, cm.CreatedOn)
	return connector.Item{
		Kind: "pr_comment", ExternalID: fmt.Sprintf("%s/c%d", parent, cm.ID), ParentExternalID: parent,
		URL: cm.Links.HTML.Href, Author: cm.User.name(), CreatedAt: cm.CreatedOn, UpdatedAt: updated,
		Version: updated, Body: cm.Content.Raw, Meta: meta,
	}
}
