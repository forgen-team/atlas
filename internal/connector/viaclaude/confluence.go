package viaclaude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
)

func init() {
	connector.Register(KindConfluence, func(src connector.Source, _ string) (connector.Connector, error) {
		return NewConfluence(src)
	})
}

// ConfluenceConfig is sources.config_json of a confluence-claude source.
type ConfluenceConfig struct {
	Site    string   `json:"site,omitempty"`
	CloudID string   `json:"cloudId,omitempty"`
	Spaces  []string `json:"spaces"` // space keys
	// Since limits the first pull: "2006-01-02" (UTC) or RFC 3339.
	Since          string `json:"since,omitempty"`
	MaxPagesPerRun int    `json:"maxPagesPerRun,omitempty"`
}

const (
	confPageSize      = 10
	confDefaultMaxRun = 50 // every page body is one more ~25s call
)

// ConfluenceConnector reads Confluence pages through the Atlassian plugin
// connected to Claude.
type ConfluenceConnector struct {
	cfg  ConfluenceConfig
	c    Caller
	site *atlSite
}

// NewConfluence builds the connector; there is no secret.
func NewConfluence(src connector.Source) (*ConfluenceConnector, error) {
	var cfg ConfluenceConfig
	if err := json.Unmarshal(src.Config, &cfg); err != nil {
		return nil, fmt.Errorf("confluence-claude: config: %w", err)
	}
	if len(cfg.Spaces) == 0 {
		return nil, errors.New("confluence-claude: config.spaces is empty")
	}
	for _, k := range cfg.Spaces {
		if !atlValidKey(k) {
			return nil, fmt.Errorf("confluence-claude: invalid space key %q", k)
		}
	}
	if err := atlCheckSite(cfg.Site, cfg.CloudID); err != nil {
		return nil, err
	}
	if cfg.Since != "" {
		if _, err := atlParseTime(cfg.Since, time.UTC); err != nil {
			return nil, fmt.Errorf("confluence-claude: since: %w", err)
		}
	}
	return &ConfluenceConnector{cfg: cfg, c: newCaller()}, nil
}

func (cf *ConfluenceConnector) ensureSite(ctx context.Context) (atlSite, error) {
	if cf.site != nil {
		return *cf.site, nil
	}
	s, err := atlResolveSite(ctx, cf.c, cf.cfg.Site, cf.cfg.CloudID, "confluence", false)
	if err != nil {
		return atlSite{}, err
	}
	cf.site = &s
	return s, nil
}

// Test checks that Claude reaches the site with Confluence and sees every space.
func (cf *ConfluenceConnector) Test(ctx context.Context) (connector.Scope, error) {
	s, err := atlResolveSite(ctx, cf.c, cf.cfg.Site, cf.cfg.CloudID, "confluence", true)
	if err != nil {
		return connector.Scope{}, err
	}
	cf.site = &s
	acc, err := atlAccount(ctx, cf.c)
	if err != nil {
		return connector.Scope{}, err
	}
	scope := connector.Scope{Account: acc, Granted: []string{"Claude Atlassian 커넥터(" + s.base + ")"}}
	var missing []string
	for _, k := range cf.cfg.Spaces {
		var res struct {
			TotalSize int               `json:"totalSize"`
			Results   []json.RawMessage `json:"results"`
		}
		err := atlCallJSON(ctx, cf.c, toolSearchCQL, map[string]any{
			"cloudId": s.cloudID, "cql": `space = "` + k + `" AND type=page`, "limit": 1,
		}, &res)
		if err != nil || len(res.Results) == 0 {
			missing = append(missing, k)
			continue
		}
		scope.Items++
	}
	if len(missing) > 0 {
		scope.Warnings = append(scope.Warnings, "볼 수 없는 스페이스: "+strings.Join(missing, ", "))
	}
	return scope, nil
}

// confState is the persisted cursor. Since is the watermark of the previous
// pass (UTC) and Seen the pages modified exactly at it; Max/MSeen are the
// next ones while the pass runs. Cursor continues the search; N counts pages
// collected this pass.
type confState struct {
	Since  string   `json:"since,omitempty"`
	Seen   []string `json:"seen,omitempty"`
	Cursor string   `json:"cursor,omitempty"`
	Max    string   `json:"max,omitempty"`
	MSeen  []string `json:"mseen,omitempty"`
	N      int      `json:"n,omitempty"`
	PS     int      `json:"ps,omitempty"` // search page size when smaller than confPageSize
}

func (st *confState) observe(id string, mod time.Time) {
	m, err := time.Parse(time.RFC3339Nano, st.Max)
	switch {
	case err != nil || mod.After(m):
		st.Max, st.MSeen = mod.UTC().Format(time.RFC3339Nano), []string{id}
	case mod.Equal(m):
		st.MSeen = append(st.MSeen, id)
	}
}

// collected reports whether the previous pass already took this page.
func (st *confState) collected(id string, mod time.Time) bool {
	if st.Since == "" {
		return false
	}
	since, err := time.Parse(time.RFC3339Nano, st.Since)
	if err != nil {
		return false
	}
	return mod.Before(since) || mod.Equal(since) && slices.Contains(st.Seen, id)
}

type confHit struct {
	Content struct {
		ID     string `json:"id"`
		Type   string `json:"type"`
		Status string `json:"status"`
		Title  string `json:"title"`
		Links  struct {
			WebUI string `json:"webui"`
		} `json:"_links"`
	} `json:"content"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	LastModified string `json:"lastModified"`
	Excerpt      string `json:"excerpt"`
	Container    struct {
		DisplayURL string `json:"displayUrl"`
	} `json:"resultGlobalContainer"`
}

type confSearch struct {
	Results []confHit `json:"results"`
	Links   struct {
		Next string `json:"next"`
	} `json:"_links"`
}

// Pull reads one search page of pages modified since the cursor, oldest
// first, and fetches each new page's body.
func (cf *ConfluenceConnector) Pull(ctx context.Context, cursor string) (connector.Batch, string, error) {
	var st confState
	if cursor != "" {
		if err := json.Unmarshal([]byte(cursor), &st); err != nil {
			return connector.Batch{}, "", fmt.Errorf("confluence-claude: bad cursor: %w", err)
		}
	}
	if st.Since == "" && cf.cfg.Since != "" {
		t, err := atlParseTime(cf.cfg.Since, time.UTC)
		if err != nil {
			return connector.Batch{}, "", err
		}
		st.Since = t.UTC().Format(time.RFC3339Nano)
	}
	s, err := cf.ensureSite(ctx)
	if err != nil {
		return connector.Batch{}, "", err
	}
	cql, err := confCQL(cf.cfg.Spaces, st.Since)
	if err != nil {
		return connector.Batch{}, "", err
	}
	capN := atlLimit(cf.cfg.MaxPagesPerRun, confDefaultMaxRun)
	args := map[string]any{"cloudId": s.cloudID, "cql": cql}
	if st.Cursor != "" {
		args["cursor"] = st.Cursor
	}
	want := st.PS
	if want <= 0 {
		want = confPageSize
	}
	// a result too large for the CLI is asked again at the same cursor with half as many
	var res confSearch
	size := want
	for {
		args["limit"] = size
		res = confSearch{}
		err = atlCallJSON(ctx, cf.c, toolSearchCQL, args, &res)
		if !errors.Is(err, ErrTooLarge) || size == 1 {
			break
		}
		size = atlShrink(size)
	}
	if err != nil {
		return connector.Batch{}, "", err
	}
	if size == want {
		size = atlGrow(size, confPageSize)
	}
	if size == confPageSize {
		size = 0
	}
	var items []connector.Item
	for _, h := range res.Results {
		if st.N >= capN {
			break
		}
		if h.Content.ID == "" || (h.Content.Type != "" && h.Content.Type != "page") {
			continue
		}
		mod, err := time.Parse(time.RFC3339Nano, h.LastModified)
		if err != nil {
			return connector.Batch{}, "", fmt.Errorf("confluence-claude: page %s: bad lastModified %q", h.Content.ID, h.LastModified)
		}
		if st.collected(h.Content.ID, mod) {
			continue
		}
		it, err := cf.pageItem(ctx, s, h)
		if err != nil {
			return connector.Batch{}, "", err
		}
		items = append(items, it)
		st.observe(h.Content.ID, mod)
		st.N++
	}
	next := confNextCursor(res.Links.Next)
	if next == "" || st.N >= capN {
		done := confState{Since: st.Since, Seen: st.Seen}
		if st.Max != "" {
			done.Since, done.Seen = st.Max, st.MSeen
			if st.Max == st.Since { // nothing newer: keep the boundary pages seen before too
				done.Seen = append(slices.Clone(st.Seen), st.MSeen...)
			}
		}
		done.PS = size
		return connector.Batch{Items: items, Done: true}, atlEncode(done), nil
	}
	st.Cursor, st.PS = next, size
	return connector.Batch{Items: items}, atlEncode(st), nil
}

// confCQL builds `space in (...) AND type=page AND lastmodified >= "<date>"
// ORDER BY lastmodified ASC`. CQL dates are read in a zone the connector does
// not know, so the bound is the day before the watermark; pages older than
// the watermark are skipped without fetching their body.
func confCQL(spaces []string, since string) (string, error) {
	q := "space in (" + atlQuoteKeys(spaces) + ") AND type=page"
	if since != "" {
		t, err := time.Parse(time.RFC3339Nano, since)
		if err != nil {
			return "", fmt.Errorf("confluence-claude: bad cursor since %q", since)
		}
		q += ` AND lastmodified >= "` + t.UTC().AddDate(0, 0, -1).Format("2006-01-02") + `"`
	}
	return q + " ORDER BY lastmodified ASC", nil
}

// confNextCursor extracts the cursor parameter of the relative next link.
func confNextCursor(next string) string {
	if next == "" {
		return ""
	}
	u, err := url.Parse(next)
	if err != nil {
		return ""
	}
	return u.Query().Get("cursor")
}

type confContent struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	SpaceID string `json:"spaceId"`
	Excerpt string `json:"excerpt"`
	Body    struct {
		Format string `json:"format"`
		Value  string `json:"value"`
	} `json:"body"`
	Metadata struct {
		CreatedAt string `json:"createdAt"`
		AuthorID  string `json:"authorId"`
		Version   struct {
			Number    int    `json:"number"`
			CreatedAt string `json:"createdAt"`
			Author    struct {
				AccountID string `json:"accountId"`
			} `json:"author"`
		} `json:"version"`
	} `json:"metadata"`
}

// pageItem fetches one page body and maps it to a doc item (same kind, id
// and meta keys as the token connector "confluence"; the plugin gives no
// parent chain, so path is the title alone and ancestors is empty).
func (cf *ConfluenceConnector) pageItem(ctx context.Context, s atlSite, h confHit) (connector.Item, error) {
	var c confContent
	args := map[string]any{"cloudId": s.cloudID, "content_id": h.Content.ID, "content_format": "markdown", "detail": "full"}
	err := atlCallJSON(ctx, cf.c, toolConfContent, args, &c)
	truncated := false
	if errors.Is(err, ErrTooLarge) {
		// the body is too large to pass: keep the summary (title and excerpt)
		truncated, c = true, confContent{}
		args["detail"] = "summary"
		if err = atlCallJSON(ctx, cf.c, toolConfContent, args, &c); errors.Is(err, ErrTooLarge) {
			err = nil
		}
	}
	if err != nil {
		return connector.Item{}, err
	}
	title := atlFirst(c.Title, h.Content.Title, h.Title)
	body := c.Body.Value
	if c.Body.Format != "markdown" {
		body = atlRichText(body)
	}
	if truncated {
		body = atlFirst(body, c.Excerpt, h.Excerpt)
	}
	webui := atlFirst(h.Content.Links.WebUI, h.URL)
	updated := atlFirst(c.Metadata.Version.CreatedAt, h.LastModified)
	meta := map[string]any{
		"space":      cf.spaceKey(h),
		"space_id":   c.SpaceID,
		"version":    c.Metadata.Version.Number,
		"status":     atlFirst(c.Status, h.Content.Status),
		"path":       title,
		"ancestors":  []map[string]string{},
		"version_by": c.Metadata.Version.Author.AccountID,
	}
	if truncated {
		meta["truncated"] = true
	}
	return connector.Item{
		Kind:       "doc",
		ExternalID: h.Content.ID,
		URL:        s.base + "/wiki" + webui,
		Author:     c.Metadata.AuthorID,
		CreatedAt:  c.Metadata.CreatedAt,
		UpdatedAt:  updated,
		Version:    strconv.Itoa(c.Metadata.Version.Number),
		Title:      title,
		Body:       strings.TrimSpace(body),
		Meta:       meta,
	}, nil
}

// spaceKey reads the key from the hit's container ("/spaces/<key>").
func (cf *ConfluenceConnector) spaceKey(h confHit) string {
	if k, ok := strings.CutPrefix(h.Container.DisplayURL, "/spaces/"); ok && k != "" {
		k, _, _ = strings.Cut(k, "/")
		return k
	}
	if len(cf.cfg.Spaces) == 1 {
		return cf.cfg.Spaces[0]
	}
	return ""
}
