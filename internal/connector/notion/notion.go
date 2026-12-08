// Package notion is the read-only Notion connector (design §5.2, S13): an
// internal integration token reads the pages the user shared with the
// integration (search), turns their block trees into markdown and, for
// database rows, puts the properties in a front-matter header. Only GET and
// the read-only POST /search are used.
package notion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
)

// Kind is the sources.kind this package registers.
const Kind = "notion"

func init() { connector.Register(Kind, newConnector) }

const (
	searchPageSize = 20
	maxAncestors   = 25
	// Notion rounds last_edited_time to the minute, so a page edited right
	// after we read it can carry the same stamp; stopping one minute early
	// re-reads those (unchanged pages are skipped by body hash).
	overlap = time.Minute
)

type config struct {
	RootPages []string `json:"rootPages,omitempty"` // only these pages and everything below them
	Databases []string `json:"databases,omitempty"` // only rows of these databases
}

type conn struct {
	api     *client
	roots   map[string]bool
	dbs     map[string]bool
	parents map[string]parent // ancestor lookups, kept across Pull calls
}

func newConnector(src connector.Source, secret string) (connector.Connector, error) {
	var cfg config
	if len(src.Config) > 0 {
		if err := json.Unmarshal(src.Config, &cfg); err != nil {
			return nil, fmt.Errorf("notion: config: %w", err)
		}
	}
	if secret == "" {
		return nil, errors.New("notion: no token")
	}
	roots, err := idSet(cfg.RootPages)
	if err != nil {
		return nil, err
	}
	dbs, err := idSet(cfg.Databases)
	if err != nil {
		return nil, err
	}
	return &conn{
		api:     &client{http: &http.Client{Timeout: 30 * time.Second}, token: secret, bucket: newBucket(requestsPerSecond)},
		roots:   roots,
		dbs:     dbs,
		parents: map[string]parent{},
	}, nil
}

var hex32 = regexp.MustCompile(`[0-9a-f]{32,}`)

// normID accepts an id with or without dashes, or a notion.so URL, and
// returns the 32 hex digits.
func normID(s string) (string, error) {
	all := hex32.FindAllString(strings.ToLower(strings.ReplaceAll(s, "-", "")), -1)
	if len(all) == 0 {
		return "", fmt.Errorf("notion: %q has no page/database id", s)
	}
	h := all[len(all)-1]
	return h[len(h)-32:], nil // a title ending in hex letters ("…-Page-<id>") runs into the id
}

func idSet(in []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, s := range in {
		id, err := normID(s)
		if err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, nil
}

type parent struct {
	Type         string `json:"type"`
	PageID       string `json:"page_id"`
	DatabaseID   string `json:"database_id"`
	DataSourceID string `json:"data_source_id"`
	BlockID      string `json:"block_id"`
}

type page struct {
	ID             string              `json:"id"`
	URL            string              `json:"url"`
	CreatedTime    string              `json:"created_time"`
	LastEditedTime string              `json:"last_edited_time"`
	InTrash        bool                `json:"in_trash"`
	Parent         parent              `json:"parent"`
	Properties     map[string]property `json:"properties"`
	LastEditedBy   struct {
		ID string `json:"id"`
	} `json:"last_edited_by"`
}

type searchResult struct {
	Results    []page `json:"results"`
	HasMore    bool   `json:"has_more"`
	NextCursor string `json:"next_cursor"`
}

// search lists pages shared with the integration, most recently edited first.
func (c *conn) search(ctx context.Context, cursor string, size int) (searchResult, error) {
	body := map[string]any{
		"filter":    map[string]string{"property": "object", "value": "page"},
		"sort":      map[string]string{"direction": "descending", "timestamp": "last_edited_time"},
		"page_size": size,
	}
	if cursor != "" {
		body["start_cursor"] = cursor
	}
	var out searchResult
	err := c.api.do(ctx, http.MethodPost, "/search", nil, body, &out)
	return out, err
}

// Test checks the token (GET /users/me), counts the pages in scope and
// checks that every configured root page / database was shared.
func (c *conn) Test(ctx context.Context) (connector.Scope, error) {
	var me struct {
		Name string `json:"name"`
		Bot  struct {
			WorkspaceName string `json:"workspace_name"`
		} `json:"bot"`
	}
	if err := c.api.do(ctx, http.MethodGet, "/users/me", nil, nil, &me); err != nil {
		return connector.Scope{}, err
	}
	sc := connector.Scope{Account: firstNonEmpty(me.Bot.WorkspaceName, "notion") + " / " + me.Name}
	sc.Warnings = append(sc.Warnings, "Notion 은 통합의 권한을 API 로 알려 주지 않습니다. 통합 설정에서 '콘텐츠 읽기'만 켜고 쓰기·댓글 권한은 끄세요.")
	res, err := c.search(ctx, "", 100)
	if err != nil {
		return sc, err
	}
	for _, p := range res.Results {
		if ok, err := c.inScope(ctx, p); err != nil {
			return sc, err
		} else if ok {
			sc.Items++
		}
	}
	for _, w := range []struct {
		kind, path string
		ids        map[string]bool
	}{
		{"페이지", "/pages/", c.roots}, {"데이터베이스", "/databases/", c.dbs},
	} {
		for id := range w.ids {
			var ignore json.RawMessage
			err := c.api.do(ctx, http.MethodGet, w.path+id, nil, nil, &ignore)
			if notReachable(err) {
				sc.Warnings = append(sc.Warnings, w.kind+" "+id+" 은(는) 통합에 공유되지 않았습니다.")
			} else if err != nil {
				return sc, err
			}
		}
	}
	return sc, nil
}

// state is the cursor (JSON): Since is the newest last_edited_time already
// collected; High and Search carry a scan in progress (search is newest
// first, so Since only moves up when the scan reaches it).
type state struct {
	Since  string `json:"since,omitempty"`
	High   string `json:"high,omitempty"`
	Search string `json:"search,omitempty"`
}

// Pull reads one search page of pages edited since the cursor.
func (c *conn) Pull(ctx context.Context, cursor string) (connector.Batch, string, error) {
	var st state
	if cursor != "" {
		if err := json.Unmarshal([]byte(cursor), &st); err != nil {
			return connector.Batch{}, "", fmt.Errorf("notion: bad cursor: %w", err)
		}
	}
	res, err := c.search(ctx, st.Search, searchPageSize)
	if err != nil {
		return connector.Batch{}, "", err
	}
	items, reached, err := c.collectPage(ctx, &st, res.Results)
	if err != nil {
		return connector.Batch{}, "", err
	}
	done := reached || !res.HasMore || res.NextCursor == ""
	if err := st.advance(done, res.NextCursor); err != nil {
		return connector.Batch{}, "", err
	}
	next, err := json.Marshal(st)
	return connector.Batch{Items: items, Done: done}, string(next), err
}

// collectPage turns the hits newer than st.Since (minus the overlap) into
// items and tracks the newest stamp in st.High; reached is true once a hit is
// older than that.
func (c *conn) collectPage(ctx context.Context, st *state, hits []page) (items []connector.Item, reached bool, err error) {
	var since time.Time
	if st.Since != "" {
		t, err := time.Parse(time.RFC3339, st.Since)
		if err != nil {
			return nil, false, fmt.Errorf("notion: bad cursor time: %w", err)
		}
		since = t.Add(-overlap)
	}
	for _, p := range hits {
		edited, err := time.Parse(time.RFC3339, p.LastEditedTime)
		if err != nil {
			return nil, false, fmt.Errorf("notion: page %s: bad last_edited_time", p.ID)
		}
		if !since.IsZero() && edited.Before(since) {
			return items, true, nil
		}
		if newer, err := later(p.LastEditedTime, st.High); err != nil {
			return nil, false, err
		} else if newer {
			st.High = p.LastEditedTime
		}
		it, ok, err := c.collect(ctx, p)
		if err != nil {
			return nil, false, err
		}
		if ok {
			items = append(items, it)
		}
	}
	return items, false, nil
}

// advance moves Since up to High when the scan is complete, else remembers
// where the next search page starts.
func (st *state) advance(done bool, searchCursor string) error {
	if !done {
		st.Search = searchCursor
		return nil
	}
	newer, err := later(st.High, st.Since)
	if err != nil {
		return err
	}
	if newer {
		st.Since = st.High
	}
	st.High, st.Search = "", ""
	return nil
}

// later reports a > b for RFC 3339 stamps ("" is the oldest).
func later(a, b string) (bool, error) {
	if a == "" {
		return false, nil
	}
	ta, err := time.Parse(time.RFC3339, a)
	if err != nil {
		return false, err
	}
	if b == "" {
		return true, nil
	}
	tb, err := time.Parse(time.RFC3339, b)
	return ta.After(tb), err
}

// collect turns one search hit into an item; ok is false for trashed pages
// and pages outside the configured roots / databases.
func (c *conn) collect(ctx context.Context, p page) (connector.Item, bool, error) {
	if p.InTrash {
		return connector.Item{}, false, nil
	}
	if ok, err := c.inScope(ctx, p); err != nil || !ok {
		return connector.Item{}, false, err
	}
	md, err := c.api.pageMarkdown(ctx, p.ID)
	if err != nil {
		if notReachable(err) {
			return connector.Item{}, false, nil // unshared since the search ran
		}
		return connector.Item{}, false, err
	}
	row := p.Parent.Type == "database_id" || p.Parent.Type == "data_source_id"
	body := md
	if fm := frontMatter(p.Properties); row && fm != "" {
		body = strings.TrimSpace(fm + "\n\n" + md)
	}
	return connector.Item{
		Kind:             "doc",
		ExternalID:       p.ID,
		ParentExternalID: firstNonEmpty(p.Parent.PageID, p.Parent.DatabaseID, p.Parent.DataSourceID),
		URL:              p.URL,
		CreatedAt:        p.CreatedTime,
		UpdatedAt:        p.LastEditedTime,
		Version:          p.LastEditedTime,
		Title:            pageTitle(p.Properties),
		Body:             body,
		Meta:             map[string]any{"source": "notion", "parentType": p.Parent.Type, "databaseRow": row, "lastEditedBy": p.LastEditedBy.ID},
	}, true, nil
}

// inScope: with no rootPages / databases every shared page counts; otherwise
// the page must be a root, below a root page, or a row of a listed database.
// Ancestors the integration cannot read end the walk as "not in scope".
func (c *conn) inScope(ctx context.Context, p page) (bool, error) {
	if len(c.roots) == 0 && len(c.dbs) == 0 {
		return true, nil
	}
	if id, err := normID(p.ID); err == nil && c.roots[id] {
		return true, nil
	}
	cur := p.Parent
	for i := 0; i < maxAncestors; i++ {
		hit, next, ok, err := c.step(ctx, cur)
		if err != nil || hit {
			return hit, err
		}
		if !ok {
			return false, nil
		}
		cur = next
	}
	return false, nil
}

// step checks one ancestor and returns the one above it (ok false at the top).
func (c *conn) step(ctx context.Context, par parent) (hit bool, next parent, ok bool, err error) {
	var kind, id, path string
	switch par.Type {
	case "page_id":
		kind, id, path = "page", par.PageID, "/pages/"
	case "database_id":
		kind, id, path = "database", par.DatabaseID, "/databases/"
	case "data_source_id":
		if par.DatabaseID != "" { // rows name their database as well
			return c.step(ctx, parent{Type: "database_id", DatabaseID: par.DatabaseID})
		}
		kind, id, path = "data_source", par.DataSourceID, "/data_sources/"
	case "block_id":
		kind, id, path = "block", par.BlockID, "/blocks/"
	default:
		return false, parent{}, false, nil // workspace: the top
	}
	nid, err := normID(id)
	if err != nil {
		return false, parent{}, false, err
	}
	if (kind == "page" && c.roots[nid]) || (kind == "database" && c.dbs[nid]) {
		return true, parent{}, false, nil
	}
	key := kind + ":" + nid
	if up, cached := c.parents[key]; cached {
		return false, up, up.Type != "", nil
	}
	var obj struct {
		Parent parent `json:"parent"`
	}
	if err := c.api.do(ctx, http.MethodGet, path+url.PathEscape(id), nil, nil, &obj); err != nil {
		if notReachable(err) {
			c.parents[key] = parent{}
			return false, parent{}, false, nil
		}
		return false, parent{}, false, err
	}
	c.parents[key] = obj.Parent
	return false, obj.Parent, obj.Parent.Type != "", nil
}
