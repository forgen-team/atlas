package confluence

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/connector/atlassian"
)

// maxDepth stops a runaway parent chain.
const maxDepth = 25

// containerPaths maps a parentType to its REST v2 collection.
var containerPaths = map[string]string{
	"page":       "pages",
	"folder":     "folders",
	"whiteboard": "whiteboards",
	"database":   "databases",
	"embed":      "embeds",
}

func (cf *Connector) pageItem(ctx context.Context, sp space, p page) (connector.Item, error) {
	body, err := StorageToMarkdown(p.Body.Storage.Value)
	if err != nil {
		return connector.Item{}, err
	}
	chain, err := cf.ancestors(ctx, p)
	if err != nil {
		return connector.Item{}, err
	}
	titles := make([]string, len(chain))
	ancestors := make([]map[string]string, len(chain))
	for i, n := range chain {
		titles[i] = n.Title
		ancestors[i] = map[string]string{"id": n.ID, "title": n.Title}
	}
	meta := map[string]any{
		"space":      sp.Key,
		"space_id":   sp.ID,
		"version":    p.Version.Number,
		"status":     p.Status,
		"path":       strings.Join(append(titles, p.Title), " / "),
		"ancestors":  ancestors,
		"version_by": p.Version.AuthorID,
	}
	return connector.Item{
		Kind:             "doc",
		ExternalID:       p.ID,
		ParentExternalID: p.ParentID,
		URL:              cf.c.Base.String() + "/wiki" + p.Links.WebUI,
		Author:           p.AuthorID,
		CreatedAt:        p.CreatedAt,
		UpdatedAt:        p.Version.CreatedAt,
		Version:          strconv.Itoa(p.Version.Number),
		Title:            p.Title,
		Body:             body,
		Meta:             meta,
	}, nil
}

// ancestors returns the parent chain of p, root first. A parent the token may
// not read (403/404) ends the chain instead of failing the page.
func (cf *Connector) ancestors(ctx context.Context, p page) ([]node, error) {
	var rev []node
	id, typ := p.ParentID, p.ParentType
	for depth := 0; id != "" && depth < maxDepth; depth++ {
		n, ok, err := cf.node(ctx, typ, id)
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		rev = append(rev, n)
		id, typ = n.ParentID, n.ParentType
	}
	chain := make([]node, len(rev))
	for i, n := range rev {
		chain[len(rev)-1-i] = n
	}
	return chain, nil
}

func (cf *Connector) node(ctx context.Context, typ, id string) (node, bool, error) {
	key := typ + ":" + id
	if n, ok := cf.nodes[key]; ok {
		return n, true, nil
	}
	coll, known := containerPaths[typ]
	if !known {
		return node{}, false, nil
	}
	var n node
	err := cf.c.GetJSON(ctx, "/wiki/api/v2/"+coll+"/"+url.PathEscape(id), nil, &n)
	var apiErr *atlassian.APIError
	if errors.As(err, &apiErr) && (apiErr.Status == 403 || apiErr.Status == 404) {
		return node{}, false, nil
	}
	if err != nil {
		return node{}, false, err
	}
	cf.nodes[key] = n
	return n, true, nil
}
