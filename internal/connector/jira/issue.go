package jira

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/connector/atlassian"
)

type user struct {
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
}

type named struct {
	Name string `json:"name"`
}

type issue struct {
	Key    string `json:"key"`
	Fields struct {
		Summary     string          `json:"summary"`
		Description json.RawMessage `json:"description"`
		Status      struct {
			Name           string `json:"name"`
			StatusCategory named  `json:"statusCategory"`
		} `json:"status"`
		IssueType named    `json:"issuetype"`
		Assignee  *user    `json:"assignee"`
		Reporter  *user    `json:"reporter"`
		Created   string   `json:"created"`
		Updated   string   `json:"updated"`
		Labels    []string `json:"labels"`
		Project   struct {
			Key string `json:"key"`
		} `json:"project"`
		Parent *struct {
			Key    string `json:"key"`
			Fields struct {
				IssueType named `json:"issuetype"`
			} `json:"fields"`
		} `json:"parent"`
		IssueLinks []issueLink `json:"issuelinks"`
		Comment    struct {
			Comments []comment `json:"comments"`
			Total    int       `json:"total"`
		} `json:"comment"`
	} `json:"fields"`
	Changelog struct {
		Histories []history `json:"histories"`
	} `json:"changelog"`
}

type issueLink struct {
	Type struct {
		Name    string `json:"name"`
		Inward  string `json:"inward"`
		Outward string `json:"outward"`
	} `json:"type"`
	InwardIssue  *struct{ Key string } `json:"inwardIssue"`
	OutwardIssue *struct{ Key string } `json:"outwardIssue"`
}

type comment struct {
	ID      string          `json:"id"`
	Author  *user           `json:"author"`
	Body    json.RawMessage `json:"body"`
	Created string          `json:"created"`
	Updated string          `json:"updated"`
}

type history struct {
	Created string `json:"created"`
	Author  *user  `json:"author"`
	Items   []struct {
		Field      string `json:"field"`
		FromString string `json:"fromString"`
		ToString   string `json:"toString"`
	} `json:"items"`
}

func (u *user) name() string {
	if u == nil {
		return ""
	}
	return u.DisplayName
}

// issueItems turns one issue into its issue item plus one item per comment.
func (j *Connector) issueItems(ctx context.Context, is issue) ([]connector.Item, error) {
	comments, err := j.allComments(ctx, is)
	if err != nil {
		return nil, err
	}
	base := j.c.Base.String()
	items := []connector.Item{j.issueItem(is, base)}
	for _, c := range comments {
		items = append(items, connector.Item{
			Kind:             "issue_comment",
			ExternalID:       c.ID,
			ParentExternalID: is.Key,
			URL:              base + "/browse/" + is.Key + "?focusedCommentId=" + c.ID,
			Author:           c.Author.name(),
			CreatedAt:        c.Created,
			UpdatedAt:        c.Updated,
			Body:             ADFToText(c.Body),
			Meta:             map[string]any{"issue": is.Key},
		})
	}
	return items, nil
}

func (j *Connector) issueItem(is issue, base string) connector.Item {
	f := is.Fields
	meta := map[string]any{
		"key":             is.Key,
		"project":         f.Project.Key,
		"status":          f.Status.Name,
		"status_category": f.Status.StatusCategory.Name,
		"type":            f.IssueType.Name,
		"assignee":        f.Assignee.name(),
		"reporter":        f.Reporter.name(),
		"labels":          f.Labels,
		"links":           linkMeta(f.IssueLinks),
		"transitions":     transitions(is.Changelog.Histories),
	}
	if f.Parent != nil {
		meta["parent"] = f.Parent.Key
		if strings.EqualFold(f.Parent.Fields.IssueType.Name, "Epic") {
			meta["epic"] = f.Parent.Key
		}
	}
	// Upsert only rewrites a row when title/body change, so the mutable
	// fields (status, assignee) are repeated at the top of the body.
	head := "상태: " + f.Status.Name + "\n유형: " + f.IssueType.Name + "\n담당: " + f.Assignee.name()
	body := head
	if desc := ADFToText(f.Description); desc != "" {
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

func linkMeta(links []issueLink) []map[string]string {
	out := make([]map[string]string, 0, len(links))
	for _, l := range links {
		switch {
		case l.OutwardIssue != nil:
			out = append(out, map[string]string{"type": l.Type.Name, "relation": l.Type.Outward, "key": l.OutwardIssue.Key})
		case l.InwardIssue != nil:
			out = append(out, map[string]string{"type": l.Type.Name, "relation": l.Type.Inward, "key": l.InwardIssue.Key})
		}
	}
	return out
}

// transitions keeps only status changes, oldest first.
func transitions(h []history) []map[string]string {
	sortHistories(h)
	out := []map[string]string{}
	for _, e := range h {
		for _, it := range e.Items {
			if it.Field == "status" {
				out = append(out, map[string]string{"at": e.Created, "from": it.FromString, "to": it.ToString, "by": e.Author.name()})
			}
		}
	}
	return out
}

// allComments returns the comments inlined in the search result, fetching the
// rest when the issue has more than the search returned.
func (j *Connector) allComments(ctx context.Context, is issue) ([]comment, error) {
	got := is.Fields.Comment.Comments
	for len(got) < is.Fields.Comment.Total {
		q := url.Values{"startAt": {strconv.Itoa(len(got))}, "maxResults": {strconv.Itoa(atlassian.PageSize)}}
		var res struct {
			Comments []comment `json:"comments"`
		}
		if err := j.c.GetJSON(ctx, "/rest/api/3/issue/"+url.PathEscape(is.Key)+"/comment", q, &res); err != nil {
			return nil, err
		}
		if len(res.Comments) == 0 {
			break
		}
		got = append(got, res.Comments...)
	}
	return got, nil
}
