package github

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
)

// maxFilePages bounds the changed-file list of one PR (100 per page).
const maxFilePages = 3

type user struct {
	Login string `json:"login"`
}

func (u *user) name() string {
	if u == nil {
		return ""
	}
	return u.Login
}

// issueEntry is one row of GET /repos/{o}/{r}/issues (issues and PRs).
type issueEntry struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	State       string `json:"state"`
	StateReason string `json:"state_reason"`
	HTMLURL     string `json:"html_url"`
	User        *user  `json:"user"`
	Assignee    *user  `json:"assignee"`
	Assignees   []user `json:"assignees"`
	Labels      []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Comments    int       `json:"comments"`
	CreatedAt   string    `json:"created_at"`
	UpdatedAt   string    `json:"updated_at"`
	ClosedAt    string    `json:"closed_at"`
	PullRequest *struct{} `json:"pull_request"`
}

func (c *Connector) listIssues(ctx context.Context, repo string, since time.Time, page int) ([]issueEntry, bool, error) {
	q := url.Values{
		"state": {"all"}, "sort": {"updated"}, "direction": {"asc"},
		"since":    {since.UTC().Format(tsLayout)},
		"per_page": {strconv.Itoa(c.pageLen)}, "page": {strconv.Itoa(page)},
	}
	var out []issueEntry
	more, err := c.api.getJSON(ctx, "/repos/"+repo+"/issues", q, &out)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", repo, err)
	}
	return out, more, nil
}

func newestUpdate(entries []issueEntry) time.Time {
	var best time.Time
	for _, e := range entries {
		if t, err := time.Parse(time.RFC3339, e.UpdatedAt); err == nil && t.After(best) {
			best = t
		}
	}
	return best
}

// details turns every entry into items, two entries at a time, in order.
func (c *Connector) details(ctx context.Context, repo string, entries []issueEntry) ([]connector.Item, error) {
	per := make([][]connector.Item, len(entries))
	errs := make([]error, len(entries))
	sem := make(chan struct{}, maxConcurrent)
	var wg sync.WaitGroup
	for i, e := range entries {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if e.PullRequest != nil {
				per[i], errs[i] = c.prItems(ctx, repo, e)
			} else {
				per[i], errs[i] = c.issueItems(ctx, repo, e)
			}
		}()
	}
	wg.Wait()
	var out []connector.Item
	for i := range entries {
		if errs[i] != nil {
			return nil, errs[i]
		}
		out = append(out, per[i]...)
	}
	return out, nil
}

func repoName(repo string) string {
	_, name, _ := strings.Cut(repo, "/")
	return name
}

func repoOwner(repo string) string {
	owner, _, _ := strings.Cut(repo, "/")
	return owner
}

// externalID is "<name>#<number>" — the form linkchain matches against
// "(#12)" in commit messages of the git source whose origin ends in name.
func externalID(repo string, n int) string { return repoName(repo) + "#" + strconv.Itoa(n) }

func labelNames(e issueEntry) []string {
	out := []string{}
	for _, l := range e.Labels {
		out = append(out, l.Name)
	}
	return out
}

func assigneeNames(e issueEntry) []string {
	out := []string{}
	for _, a := range e.Assignees {
		out = append(out, a.name())
	}
	if len(out) == 0 && e.Assignee != nil {
		out = append(out, e.Assignee.name())
	}
	return out
}

func (c *Connector) issueItems(ctx context.Context, repo string, e issueEntry) ([]connector.Item, error) {
	ext := externalID(repo, e.Number)
	assignees := assigneeNames(e)
	assignee := ""
	if len(assignees) > 0 {
		assignee = assignees[0]
	}
	status := "open"
	if e.State == "closed" {
		status = "done"
	}
	labels := labelNames(e)
	// The mutable fields are repeated at the top of the body, as the Jira connector does.
	head := "상태: " + e.State + "\n담당: " + strings.Join(assignees, ", ") + "\n라벨: " + strings.Join(labels, ", ")
	body := head
	if strings.TrimSpace(e.Body) != "" {
		body += "\n\n" + e.Body
	}
	items := []connector.Item{{
		Kind: "issue", ExternalID: ext, URL: e.HTMLURL, Author: e.User.name(),
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt, Version: e.UpdatedAt,
		Title: e.Title, Body: body,
		Meta: map[string]any{
			"provider": "github", "repo": repoName(repo), "owner": repoOwner(repo), "number": e.Number, "key": ext,
			"state": e.State, "state_reason": e.StateReason, "status_category": status, "closed_at": e.ClosedAt,
			"assignee": assignee, "assignees": assignees, "labels": labels, "comment_count": e.Comments,
		},
	}}
	if e.Comments == 0 {
		return items, nil
	}
	comments, err := c.issueComments(ctx, repo, e.Number, "issue_comment")
	if err != nil {
		return nil, err
	}
	return append(items, comments...), nil
}

type comment struct {
	ID        int64  `json:"id"`
	Body      string `json:"body"`
	HTMLURL   string `json:"html_url"`
	User      *user  `json:"user"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	// review comments (pulls/{n}/comments) only
	Path        string `json:"path"`
	Line        *int   `json:"line"`
	InReplyToID int64  `json:"in_reply_to_id"`
}

// pages walks a paginated list (per_page 100) up to maxPages pages.
func pages[T any](ctx context.Context, c *client, path string, maxPages int) ([]T, bool, error) {
	var all []T
	for page := 1; ; page++ {
		var batch []T
		more, err := c.getJSON(ctx, path, url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}, &batch)
		if err != nil {
			return nil, false, err
		}
		all = append(all, batch...)
		if !more || len(batch) == 0 {
			return all, false, nil
		}
		if maxPages > 0 && page >= maxPages {
			return all, true, nil
		}
	}
}

// issueComments: the conversation comments of an issue or a PR.
func (c *Connector) issueComments(ctx context.Context, repo string, n int, kind string) ([]connector.Item, error) {
	list, _, err := pages[comment](ctx, c.api, fmt.Sprintf("/repos/%s/issues/%d/comments", repo, n), 0)
	if err != nil {
		return nil, fmt.Errorf("%s: comments of #%d: %w", repo, n, err)
	}
	parent := externalID(repo, n)
	out := make([]connector.Item, 0, len(list))
	for _, cm := range list {
		meta := map[string]any{"repo": repoName(repo), "comment_id": cm.ID}
		if kind == "pr_comment" {
			meta["pr_id"] = n
		} else {
			meta["issue"] = parent
		}
		out = append(out, connector.Item{
			Kind: kind, ExternalID: fmt.Sprintf("%s/c%d", parent, cm.ID), ParentExternalID: parent,
			URL: cm.HTMLURL, Author: cm.User.name(), CreatedAt: cm.CreatedAt, UpdatedAt: cm.UpdatedAt, Version: cm.UpdatedAt,
			Body: cm.Body, Meta: meta,
		})
	}
	return out, nil
}

type pullRequest struct {
	Number         int    `json:"number"`
	Title          string `json:"title"`
	Body           string `json:"body"`
	State          string `json:"state"`
	Draft          bool   `json:"draft"`
	Merged         bool   `json:"merged"`
	MergedAt       string `json:"merged_at"`
	MergeCommitSHA string `json:"merge_commit_sha"`
	HTMLURL        string `json:"html_url"`
	User           *user  `json:"user"`
	MergedBy       *user  `json:"merged_by"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
	Head           struct {
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	RequestedReviewers []user `json:"requested_reviewers"`
	Comments           int    `json:"comments"`
	ReviewComments     int    `json:"review_comments"`
	Additions          int    `json:"additions"`
	Deletions          int    `json:"deletions"`
	ChangedFiles       int    `json:"changed_files"`
}

type review struct {
	ID          int64  `json:"id"`
	User        *user  `json:"user"`
	State       string `json:"state"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	SubmittedAt string `json:"submitted_at"`
}

type changedFile struct {
	Filename         string `json:"filename"`
	Status           string `json:"status"`
	PreviousFilename string `json:"previous_filename"`
}

// prState maps GitHub's open/closed + merged onto the states the rest of
// atlas reads (OPEN, MERGED, CLOSED — audit and owners look for MERGED).
func prState(pr pullRequest) string {
	switch {
	case pr.Merged || pr.MergedAt != "":
		return "MERGED"
	case pr.State == "closed":
		return "CLOSED"
	}
	return "OPEN"
}

func (c *Connector) prItems(ctx context.Context, repo string, e issueEntry) ([]connector.Item, error) {
	var pr pullRequest
	if _, err := c.api.getJSON(ctx, fmt.Sprintf("/repos/%s/pulls/%d", repo, e.Number), nil, &pr); err != nil {
		return nil, fmt.Errorf("%s: PR #%d: %w", repo, e.Number, err)
	}
	reviews, _, err := pages[review](ctx, c.api, fmt.Sprintf("/repos/%s/pulls/%d/reviews", repo, e.Number), 0)
	if err != nil {
		return nil, fmt.Errorf("%s: reviews of PR #%d: %w", repo, e.Number, err)
	}
	var files []changedFile
	truncated := false
	if pr.ChangedFiles > 0 {
		if files, truncated, err = pages[changedFile](ctx, c.api, fmt.Sprintf("/repos/%s/pulls/%d/files", repo, e.Number), maxFilePages); err != nil {
			return nil, fmt.Errorf("%s: files of PR #%d: %w", repo, e.Number, err)
		}
	}
	items := []connector.Item{prItem(repo, pr, e, reviews, files, truncated)}
	items = append(items, reviewItems(repo, pr.Number, reviews)...)
	if pr.ReviewComments > 0 {
		list, _, err := pages[comment](ctx, c.api, fmt.Sprintf("/repos/%s/pulls/%d/comments", repo, e.Number), 0)
		if err != nil {
			return nil, fmt.Errorf("%s: review comments of PR #%d: %w", repo, e.Number, err)
		}
		items = append(items, reviewCommentItems(repo, pr.Number, list)...)
	}
	if e.Comments > 0 {
		conv, err := c.issueComments(ctx, repo, e.Number, "pr_comment")
		if err != nil {
			return nil, err
		}
		items = append(items, conv...)
	}
	return items, nil
}

// prItem maps a pull request. The body starts with the state, the branches
// and the merge commit, like the Bitbucket connector's.
func prItem(repo string, pr pullRequest, e issueEntry, reviews []review, files []changedFile, truncated bool) connector.Item {
	state := prState(pr)
	merge := ""
	if state == "MERGED" {
		merge = pr.MergeCommitSHA
	}
	approvers, reviewers := people(reviews, pr.RequestedReviewers, pr.User.name())
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Filename)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "state: %s\nbranch: %s -> %s\n", state, pr.Head.Ref, pr.Base.Ref)
	if merge != "" {
		fmt.Fprintf(&b, "merge_commit: %s\n", merge)
	}
	b.WriteString("\n" + pr.Body)
	return connector.Item{
		Kind: "pr", ExternalID: externalID(repo, pr.Number), URL: pr.HTMLURL, Author: pr.User.name(),
		CreatedAt: pr.CreatedAt, UpdatedAt: pr.UpdatedAt, Version: pr.UpdatedAt,
		Title: pr.Title, Body: b.String(),
		Meta: map[string]any{
			"provider": "github", "repo": repoName(repo), "owner": repoOwner(repo), "id": pr.Number, "state": state, "draft": pr.Draft,
			"source_branch": pr.Head.Ref, "destination_branch": pr.Base.Ref, "merge_commit": merge, "merged_at": pr.MergedAt,
			"merged_by": pr.MergedBy.name(), "author": pr.User.name(), "approvers": approvers, "reviewers": reviewers,
			"labels": labelNames(e), "comment_count": pr.Comments + pr.ReviewComments,
			"files": paths, "files_truncated": truncated, "changed_files": pr.ChangedFiles,
			"additions": pr.Additions, "deletions": pr.Deletions,
			"linked_issues": LinkedIssues(repo, pr.Title+"\n"+pr.Body),
		},
	}
}

// people: approvers (latest review state APPROVED) and everyone who reviewed
// or was asked to, in order of first appearance, without the author.
func people(reviews []review, requested []user, author string) (approvers, reviewers []string) {
	latest := map[string]string{}
	approvers, reviewers = []string{}, []string{}
	for _, r := range reviews {
		who := r.User.name()
		if who == "" || who == author {
			continue
		}
		if !slices.Contains(reviewers, who) {
			reviewers = append(reviewers, who)
		}
		if r.State != "COMMENTED" { // a comment does not undo an approval
			latest[who] = r.State
		}
	}
	for _, u := range requested {
		if who := u.name(); who != "" && who != author && !slices.Contains(reviewers, who) {
			reviewers = append(reviewers, who)
		}
	}
	for _, who := range reviewers {
		if latest[who] == "APPROVED" {
			approvers = append(approvers, who)
		}
	}
	return approvers, reviewers
}

// reviewItems keeps the reviews that have a body (a summary written by the reviewer).
func reviewItems(repo string, n int, reviews []review) []connector.Item {
	parent := externalID(repo, n)
	var out []connector.Item
	for _, r := range reviews {
		if strings.TrimSpace(r.Body) == "" {
			continue
		}
		out = append(out, connector.Item{
			Kind: "pr_comment", ExternalID: fmt.Sprintf("%s/r%d", parent, r.ID), ParentExternalID: parent,
			URL: r.HTMLURL, Author: r.User.name(), CreatedAt: r.SubmittedAt, UpdatedAt: r.SubmittedAt, Version: r.SubmittedAt,
			Body: r.Body, Meta: map[string]any{"repo": repoName(repo), "pr_id": n, "review_id": r.ID, "review_state": r.State},
		})
	}
	return out
}

func reviewCommentItems(repo string, n int, list []comment) []connector.Item {
	parent := externalID(repo, n)
	out := make([]connector.Item, 0, len(list))
	for _, cm := range list {
		meta := map[string]any{"repo": repoName(repo), "pr_id": n, "comment_id": cm.ID,
			"inline": map[string]any{"path": cm.Path, "to": cm.Line}}
		if cm.InReplyToID != 0 {
			meta["parent_comment_id"] = cm.InReplyToID
		}
		out = append(out, connector.Item{
			Kind: "pr_comment", ExternalID: fmt.Sprintf("%s/rc%d", parent, cm.ID), ParentExternalID: parent,
			URL: cm.HTMLURL, Author: cm.User.name(), CreatedAt: cm.CreatedAt, UpdatedAt: cm.UpdatedAt, Version: cm.UpdatedAt,
			Body: cm.Body, Meta: meta,
		})
	}
	return out
}

// closingRe: GitHub's closing keywords followed by #N, owner/name#N or an
// issue URL (https://host/owner/name/issues/N).
var closingRe = regexp.MustCompile(`(?i)\b(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?)\s*:?\s+(?:https?://[^\s/]+/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/issues/|([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)?#)(\d+)`)

// LinkedIssues returns the issues a PR text closes, as issue external ids
// ("<name>#N"), in order of appearance. A bare #N is an issue of repo.
func LinkedIssues(repo, text string) []string {
	out := []string{}
	for _, m := range closingRe.FindAllStringSubmatch(text, -1) {
		target := firstNonEmpty(m[1], m[2], repo)
		n, err := strconv.Atoi(m[3])
		if err != nil {
			continue
		}
		if id := externalID(target, n); !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}
