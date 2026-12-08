package bitbucket

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
)

type account struct {
	DisplayName string `json:"display_name"`
	Nickname    string `json:"nickname"`
}

func (a *account) name() string {
	if a == nil {
		return ""
	}
	return firstNonEmpty(a.DisplayName, a.Nickname)
}

type links struct {
	HTML struct {
		Href string `json:"href"`
	} `json:"html"`
}

type branchRef struct {
	Branch struct {
		Name string `json:"name"`
	} `json:"branch"`
}

type pullRequest struct {
	ID           int       `json:"id"`
	Title        string    `json:"title"`
	Description  string    `json:"description"`
	State        string    `json:"state"`
	Draft        bool      `json:"draft"`
	CommentCount int       `json:"comment_count"`
	CreatedOn    string    `json:"created_on"`
	UpdatedOn    string    `json:"updated_on"`
	Author       *account  `json:"author"`
	Source       branchRef `json:"source"`
	Destination  branchRef `json:"destination"`
	MergeCommit  *struct {
		Hash string `json:"hash"`
	} `json:"merge_commit"`
	Participants []struct {
		Approved bool     `json:"approved"`
		User     *account `json:"user"`
	} `json:"participants"`
	Links links `json:"links"`
}

type prPage struct {
	Values []pullRequest `json:"values"`
	Next   string        `json:"next"`
}

func repoPath(workspace, repo string) string {
	return "/repositories/" + url.PathEscape(workspace) + "/" + url.PathEscape(repo)
}

// listPRs returns one page of pull requests (every state) updated after
// since, oldest update first, and whether more pages follow.
func (c *Connector) listPRs(ctx context.Context, repo, since string) ([]pullRequest, bool, error) {
	q := url.Values{
		"state":   {"OPEN", "MERGED", "DECLINED", "SUPERSEDED"},
		"sort":    {"updated_on"},
		"pagelen": {strconv.Itoa(c.pageLen)},
		"q":       {"updated_on > " + since},
		"fields":  {"+values.participants"},
	}
	var page prPage
	if err := c.api.getJSON(ctx, repoPath(c.cfg.Workspace, repo)+"/pullrequests", q, &page); err != nil {
		return nil, false, fmt.Errorf("%s: %w", repo, err)
	}
	return page.Values, page.Next != "", nil
}

// newestUpdate is the largest updated_on of prs.
func newestUpdate(prs []pullRequest) string {
	var best string
	var bestT time.Time
	for _, pr := range prs {
		t, err := time.Parse(time.RFC3339Nano, pr.UpdatedOn)
		if err != nil {
			continue
		}
		if best == "" || t.After(bestT) {
			best, bestT = pr.UpdatedOn, t
		}
	}
	return best
}

func prExternalID(repo string, id int) string { return repo + "#" + strconv.Itoa(id) }

// prItem maps a pull request. The body starts with the state, the branches
// and the merge commit so that a state change (OPEN → MERGED) changes the
// stored body hash: connector.Upsert skips rows whose title and body are
// unchanged and would otherwise never store the new meta.
func prItem(repo string, pr pullRequest) connector.Item {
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
	var b strings.Builder
	fmt.Fprintf(&b, "state: %s\nbranch: %s -> %s\n", pr.State, pr.Source.Branch.Name, pr.Destination.Branch.Name)
	if merge != "" {
		fmt.Fprintf(&b, "merge_commit: %s\n", merge)
	}
	b.WriteString("\n" + pr.Description)
	return connector.Item{
		Kind: "pr", ExternalID: prExternalID(repo, pr.ID), URL: pr.Links.HTML.Href, Author: pr.Author.name(),
		CreatedAt: pr.CreatedOn, UpdatedAt: pr.UpdatedOn, Version: pr.UpdatedOn,
		Title: pr.Title, Body: b.String(),
		Meta: map[string]any{
			"repo": repo, "id": pr.ID, "state": pr.State, "draft": pr.Draft,
			"source_branch": pr.Source.Branch.Name, "destination_branch": pr.Destination.Branch.Name,
			"merge_commit": merge, "author": pr.Author.name(), "approvers": approvers, "comment_count": pr.CommentCount,
		},
	}
}

type prComment struct {
	ID        int    `json:"id"`
	Deleted   bool   `json:"deleted"`
	Pending   bool   `json:"pending"`
	CreatedOn string `json:"created_on"`
	UpdatedOn string `json:"updated_on"`
	Content   struct {
		Raw string `json:"raw"`
	} `json:"content"`
	User   *account `json:"user"`
	Parent *struct {
		ID int `json:"id"`
	} `json:"parent"`
	Inline *struct {
		Path string `json:"path"`
		From *int   `json:"from"`
		To   *int   `json:"to"`
	} `json:"inline"`
	Links links `json:"links"`
}

type commentPage struct {
	Values []prComment `json:"values"`
	Next   string      `json:"next"`
}

// comments collects the comments of every pull request that has any, two
// pull requests at a time, in the order of prs.
func (c *Connector) comments(ctx context.Context, repo string, prs []pullRequest) ([]connector.Item, error) {
	per := make([][]connector.Item, len(prs))
	errs := make([]error, len(prs))
	sem := make(chan struct{}, maxConcurrent)
	var wg sync.WaitGroup
	for i, pr := range prs {
		if pr.CommentCount == 0 {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			per[i], errs[i] = c.prComments(ctx, repo, pr.ID)
		}()
	}
	wg.Wait()
	var out []connector.Item
	for i := range prs {
		if errs[i] != nil {
			return nil, errs[i]
		}
		out = append(out, per[i]...)
	}
	return out, nil
}

func (c *Connector) prComments(ctx context.Context, repo string, prID int) ([]connector.Item, error) {
	var items []connector.Item
	path := fmt.Sprintf("%s/pullrequests/%d/comments", repoPath(c.cfg.Workspace, repo), prID)
	next := ""
	for first := true; first || next != ""; first = false {
		var page commentPage
		var err error
		if first {
			err = c.api.getJSON(ctx, path, url.Values{"pagelen": {"100"}}, &page)
		} else {
			err = c.api.getURL(ctx, next, &page)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: comments of PR %d: %w", repo, prID, err)
		}
		for _, cm := range page.Values {
			if !cm.Deleted {
				items = append(items, commentItem(repo, prID, cm))
			}
		}
		next = page.Next
	}
	return items, nil
}

func commentItem(repo string, prID int, cm prComment) connector.Item {
	parent := prExternalID(repo, prID)
	meta := map[string]any{"repo": repo, "pr_id": prID, "comment_id": cm.ID, "pending": cm.Pending}
	if cm.Parent != nil {
		meta["parent_comment_id"] = cm.Parent.ID
	}
	if cm.Inline != nil {
		meta["inline"] = map[string]any{"path": cm.Inline.Path, "from": cm.Inline.From, "to": cm.Inline.To}
	}
	return connector.Item{
		Kind: "pr_comment", ExternalID: fmt.Sprintf("%s/c%d", parent, cm.ID), ParentExternalID: parent,
		URL: cm.Links.HTML.Href, Author: cm.User.name(), CreatedAt: cm.CreatedOn, UpdatedAt: cm.UpdatedOn,
		Version: cm.UpdatedOn, Body: cm.Content.Raw, Meta: meta,
	}
}
