package viaclaude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
)

// notion-claude: Notion pages read through the claude.ai Notion connector.
// The pages are the configured ones (and the pages they link to, up to
// `depth` steps) plus the hits of the configured searches. Items match the
// token connector (internal/connector/notion): kind doc, external id = the
// dashed page id, parent = the dashed parent page / database id.

func init() { connector.Register(KindNotion, newNotion) }

const (
	toolNotionSearch  = "mcp__claude_ai_Notion__notion-search"
	toolNotionFetch   = "mcp__claude_ai_Notion__notion-fetch"
	toolNotionGetSelf = "mcp__claude_ai_Notion__notion-get-self"

	notionDefaultMaxPages = 200
	notionHardMaxPages    = 2000
	notionDefaultDepth    = 1
	notionMaxDepth        = 3
	notionSearchSize      = 25
	notionFetchesPerPull  = 5
	notionMaxQueries      = 20
	notionMaxPages        = 200
)

type notionConfig struct {
	Pages          []string `json:"pages,omitempty"`   // page ids or URLs
	Queries        []string `json:"queries,omitempty"` // notion-search queries
	MaxPagesPerRun int      `json:"maxPagesPerRun,omitempty"`
	Depth          *int     `json:"depth,omitempty"` // link steps followed from a configured page (default 1)
}

type notionConn struct {
	caller   Caller
	pages    []string // dashed ids
	queries  []string
	maxPages int
	depth    int
}

func newNotion(src connector.Source, _ string) (connector.Connector, error) {
	var cfg notionConfig
	if len(src.Config) > 0 {
		if err := json.Unmarshal(src.Config, &cfg); err != nil {
			return nil, fmt.Errorf("notion-claude: config: %w", err)
		}
	}
	var queries []string
	for _, q := range cfg.Queries {
		if q = strings.TrimSpace(q); q != "" {
			queries = append(queries, q)
		}
	}
	if len(cfg.Pages) == 0 && len(queries) == 0 {
		return nil, errors.New("notion-claude: set pages or queries")
	}
	if len(cfg.Pages) > notionMaxPages || len(queries) > notionMaxQueries {
		return nil, fmt.Errorf("notion-claude: at most %d pages and %d queries", notionMaxPages, notionMaxQueries)
	}
	var pages []string
	for _, p := range cfg.Pages {
		id, err := notionID(p)
		if err != nil {
			return nil, err
		}
		pages = append(pages, id)
	}
	maxPages := cfg.MaxPagesPerRun
	if maxPages <= 0 {
		maxPages = notionDefaultMaxPages
	}
	depth := notionDefaultDepth
	if cfg.Depth != nil {
		depth = *cfg.Depth
	}
	if depth < 0 || depth > notionMaxDepth {
		return nil, fmt.Errorf("notion-claude: depth must be 0..%d", notionMaxDepth)
	}
	return &notionConn{caller: newCaller(), pages: pages, queries: queries, maxPages: min(maxPages, notionHardMaxPages), depth: depth}, nil
}

var notionHex32 = regexp.MustCompile(`[0-9a-f]{32,}`)

// notionID accepts an id with or without dashes, or a notion URL, and
// returns the dashed form the Notion API (and the token connector) uses.
func notionID(s string) (string, error) {
	all := notionHex32.FindAllString(strings.ToLower(strings.ReplaceAll(s, "-", "")), -1)
	if len(all) == 0 {
		return "", fmt.Errorf("notion-claude: %q has no page id", s)
	}
	h := all[len(all)-1]
	h = h[len(h)-32:] // a title ending in hex letters ("…-Page-<id>") runs into the id
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

// Test asks the connector who is signed in.
func (c *notionConn) Test(ctx context.Context) (connector.Scope, error) {
	parts, err := call(ctx, c.caller, toolNotionGetSelf, map[string]any{})
	if err != nil {
		return connector.Scope{}, err
	}
	var self struct {
		Workspace struct {
			Name string `json:"name"`
		} `json:"workspace"`
		User struct {
			Name string `json:"name"`
		} `json:"user"`
	}
	if err := json.Unmarshal([]byte(strings.Join(parts, "")), &self); err != nil || self.User.Name == "" && self.Workspace.Name == "" {
		return connector.Scope{}, fmt.Errorf("notion-claude: unexpected notion-get-self result: %s", viaTrunc(strings.Join(parts, ""), 120))
	}
	return connector.Scope{
		Account:  slackFirst(self.Workspace.Name, "notion") + " / " + self.User.Name,
		Items:    len(c.pages) + len(c.queries),
		Warnings: []string{"페이지 내용이 Claude(Anthropic)를 거쳐 수집됩니다. 커넥터가 볼 수 있는 페이지는 Claude 에 연결한 Notion 계정의 권한을 따릅니다."},
	}, nil
}

// notionState is the cursor (JSON). Seen keeps each page's last edit as it
// was fetched and Fetched when we fetched it; a run first plans its queue (configured pages and the search
// hits whose edit time moved), then fetches a few pages per Pull.
type notionState struct {
	Seen    map[string]string `json:"seen,omitempty"`    // dashed id -> page_last_edited_at
	Fetched map[string]string `json:"fetched,omitempty"` // dashed id -> when we fetched it (RFC 3339)
	Queue   []notionTask      `json:"queue,omitempty"`
	Visited map[string]bool   `json:"visited,omitempty"` // this run
	Planned bool              `json:"planned,omitempty"`
	N       int               `json:"n,omitempty"`   // pages fetched this run
	SPS     int               `json:"sps,omitempty"` // search page_size after a too-large result
	// Skipped lists the queries the last plan could not search (even one hit
	// was too large), so the gap stays visible in the source's cursor.
	Skipped []string `json:"skipped,omitempty"`
}

type notionTask struct {
	ID     string `json:"id"`
	Depth  int    `json:"d"`           // link steps still allowed below this page
	Parent string `json:"p,omitempty"` // the page that linked to it
	// The search hit that queued the page: the stand-in when the page is too
	// large to fetch through the CLI.
	Title   string `json:"t,omitempty"`
	URL     string `json:"u,omitempty"`
	Excerpt string `json:"x,omitempty"`
	Stamp   string `json:"s,omitempty"`
}

// Pull plans the run on its first call, then fetches up to
// notionFetchesPerPull pages.
func (c *notionConn) Pull(ctx context.Context, cursor string) (connector.Batch, string, error) {
	var st notionState
	if cursor != "" {
		if err := json.Unmarshal([]byte(cursor), &st); err != nil {
			return connector.Batch{}, "", fmt.Errorf("notion-claude: bad cursor: %w", err)
		}
	}
	if st.Seen == nil {
		st.Seen = map[string]string{}
	}
	if st.Fetched == nil {
		st.Fetched = map[string]string{}
	}
	if st.Visited == nil {
		st.Visited = map[string]bool{}
	}
	if !st.Planned {
		if err := c.plan(ctx, &st); err != nil {
			return connector.Batch{}, "", err
		}
	}
	var items []connector.Item
	for fetched := 0; fetched < notionFetchesPerPull && len(st.Queue) > 0 && st.N < c.maxPages; {
		t := st.Queue[0]
		st.Queue = st.Queue[1:]
		if st.Visited[t.ID] {
			continue
		}
		st.Visited[t.ID] = true
		it, links, changed, err := c.fetch(ctx, &st, t)
		fetched++
		st.N++
		if err != nil {
			return connector.Batch{}, "", err
		}
		if changed {
			items = append(items, it)
		}
		if t.Depth > 0 {
			for _, l := range links {
				if !st.Visited[l] {
					st.Queue = append(st.Queue, notionTask{ID: l, Depth: t.Depth - 1, Parent: t.ID})
				}
			}
		}
	}
	done := len(st.Queue) == 0 || st.N >= c.maxPages
	switch {
	case len(st.Queue) == 0:
		st.Queue, st.Visited, st.Planned, st.N = nil, nil, false, 0
	case done:
		st.N = 0 // the cap ended this run; the next one resumes the queue
	}
	next, err := json.Marshal(st)
	return connector.Batch{Items: items, Done: done}, string(next), err
}

// plan queues the configured pages and the search hits that changed since
// they were last fetched (search times are rounded to the minute).
func (c *notionConn) plan(ctx context.Context, st *notionState) error {
	st.Queue, st.Skipped = st.Queue[:0], nil
	for _, id := range c.pages {
		st.Queue = append(st.Queue, notionTask{ID: id, Depth: c.depth})
	}
	for _, q := range c.queries {
		parts, err := readShrinking(ctx, c.caller, toolNotionSearch, map[string]any{"query": q}, "page_size", &st.SPS, notionSearchSize, notionSearchSize, nil)
		if errors.Is(err, ErrTooLarge) {
			log.Printf("notion-claude: query %q skipped: even one search hit is too large to pass through the claude CLI", q)
			st.Skipped = append(st.Skipped, q)
			continue
		}
		if err != nil {
			return err
		}
		hits, err := parseNotionSearch(parts)
		if err != nil {
			return err
		}
		for _, h := range hits {
			if h.Type != "" && h.Type != "page" {
				continue
			}
			id, err := notionID(h.ID)
			if err != nil {
				continue
			}
			if unchangedSince(st.Seen[id], st.Fetched[id], h.Timestamp) {
				continue
			}
			st.Queue = append(st.Queue, notionTask{ID: id, Title: strings.TrimSpace(h.Title), URL: h.URL, Excerpt: h.Highlight, Stamp: h.Timestamp})
		}
	}
	st.Planned = true
	return nil
}

// unchangedSince: the search stamp has minute precision, so an edit made in
// the minute we fetched the page carries that minute. The hit is skipped only
// when its stamp is before the minute of our fetch (cursors without a fetch
// time fall back to the minute of the edit we already have).
func unchangedSince(seen, fetched, hit string) bool {
	if seen == "" || hit == "" {
		return false
	}
	h, err := time.Parse(time.RFC3339, hit)
	if err != nil {
		return false
	}
	if fetched != "" {
		f, err := time.Parse(time.RFC3339, fetched)
		return err == nil && h.Before(f.Truncate(time.Minute))
	}
	s, err := time.Parse(time.RFC3339, seen)
	return err == nil && !h.After(s.Truncate(time.Minute))
}

// notionNow is the clock used for fetch times; tests replace it.
var notionNow = time.Now

type notionHit struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Highlight string `json:"highlight"`
}

func parseNotionSearch(parts []string) ([]notionHit, error) {
	var res struct {
		Results []notionHit `json:"results"`
	}
	raw := strings.TrimSpace(strings.Join(parts, ""))
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return nil, fmt.Errorf("notion-claude: search result is not JSON: %s", viaTrunc(raw, 120))
	}
	return res.Results, nil
}

// notionPage is a parsed notion-fetch result.
type notionPage struct {
	ID         string
	Title      string
	URL        string
	Type       string
	LastEdited string
	Parent     string // dashed id
	ParentType string // page_id, database_id, data_source_id
	Properties map[string]any
	Content    string
	Links      []string // dashed ids of pages linked from the content
}

var (
	reNotionTag = func(name string) *regexp.Regexp {
		return regexp.MustCompile(`(?s)<` + name + `>\n?(.*?)\n?</` + name + `>`)
	}
	reNotionContent  = reNotionTag("content")
	reNotionProps    = reNotionTag("properties")
	reNotionAncestor = reNotionTag("ancestor-path")
	reNotionAsOf     = regexp.MustCompile(`as of (\d{4}-\d\d-\d\dT[0-9:.]+Z)`)
	reNotionParent   = regexp.MustCompile(`<(parent-[a-z-]+)[^>]*url="([^"]+)"`)
	reNotionAnyURL   = regexp.MustCompile(`url="([^"]+)"`)
	reNotionLink     = regexp.MustCompile(`<(?:page|mention-page)\s[^>]*url="([^"]+)"`)
	// Signed S3 links carry short-lived credentials; keep the object path only.
	reSignedURL = regexp.MustCompile(`(https://[^\s"'<>()?]+)\?[^\s"'<>()]*X-Amz-[^\s"'<>()]*`)
)

func parseNotionFetch(parts []string) (notionPage, error) {
	raw := strings.TrimSpace(strings.Join(parts, ""))
	var res struct {
		Metadata struct {
			Type string `json:"type"`
		} `json:"metadata"`
		Title      string `json:"title"`
		URL        string `json:"url"`
		Text       string `json:"text"`
		LastEdited string `json:"page_last_edited_at"`
	}
	if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Text == "" {
		return notionPage{}, fmt.Errorf("notion-claude: fetch result is not a page: %s", viaTrunc(raw, 120))
	}
	p := notionPage{Title: strings.TrimSpace(res.Title), Type: res.Metadata.Type, LastEdited: res.LastEdited}
	p.URL, _, _ = strings.Cut(res.URL, "?")
	if id, err := notionID(p.URL); err == nil {
		p.ID = id
	}
	if p.LastEdited == "" {
		if m := reNotionAsOf.FindStringSubmatch(res.Text); m != nil {
			p.LastEdited = m[1]
		}
	}
	if m := reNotionAncestor.FindStringSubmatch(res.Text); m != nil {
		p.Parent, p.ParentType = notionParent(m[1])
	}
	if m := reNotionProps.FindStringSubmatch(res.Text); m != nil {
		_ = json.Unmarshal([]byte(strings.TrimSpace(m[1])), &p.Properties) // properties are optional; text stays usable
	}
	content := res.Text
	if m := reNotionContent.FindStringSubmatch(res.Text); m != nil {
		content = m[1]
	}
	p.Content = strings.TrimSpace(reSignedURL.ReplaceAllString(content, "$1"))
	seen := map[string]bool{p.ID: true}
	for _, m := range reNotionLink.FindAllStringSubmatch(content, -1) {
		if id, err := notionID(m[1]); err == nil && !seen[id] {
			seen[id] = true
			p.Links = append(p.Links, id)
		}
	}
	return p, nil
}

// notionParent reads the nearest ancestor from <ancestor-path>.
func notionParent(path string) (id, typ string) {
	if m := reNotionParent.FindStringSubmatch(path); m != nil {
		if pid, err := notionID(m[2]); err == nil {
			switch {
			case strings.Contains(m[1], "data-source"):
				return pid, "data_source_id"
			case strings.Contains(m[1], "database"):
				return pid, "database_id"
			}
			return pid, "page_id"
		}
	}
	if m := reNotionAnyURL.FindStringSubmatch(path); m != nil {
		if pid, err := notionID(m[1]); err == nil {
			return pid, "page_id"
		}
	}
	return "", ""
}

// fetch reads one page; changed is false when its last edit equals the one
// already collected (the links are still returned so children are visited).
func (c *notionConn) fetch(ctx context.Context, st *notionState, t notionTask) (connector.Item, []string, bool, error) {
	fetchedAt := notionNow().UTC().Format(time.RFC3339)
	parts, err := snCall(ctx, c.caller, toolNotionFetch, map[string]any{"id": t.ID})
	if errors.Is(err, ErrTooLarge) {
		st.Fetched[t.ID] = fetchedAt
		it, ok := notionStandIn(st, t)
		return it, nil, ok, nil
	}
	if err != nil {
		return connector.Item{}, nil, false, fmt.Errorf("notion-claude: fetch %s: %w", t.ID, err)
	}
	st.Fetched[t.ID] = fetchedAt
	p, err := parseNotionFetch(parts)
	if err != nil {
		return connector.Item{}, nil, false, err
	}
	if p.Type != "" && p.Type != "page" {
		return connector.Item{}, nil, false, nil // databases and the like are not docs
	}
	if p.ID == "" {
		p.ID = t.ID
	}
	if p.Parent == "" && t.Parent != "" {
		p.Parent, p.ParentType = t.Parent, "page_id"
	}
	if p.LastEdited != "" && st.Seen[t.ID] == p.LastEdited {
		return connector.Item{}, p.Links, false, nil
	}
	st.Seen[t.ID] = p.LastEdited
	row := p.ParentType == "database_id" || p.ParentType == "data_source_id"
	body := p.Content
	if fm := notionFrontMatter(p.Properties); fm != "" {
		body = strings.TrimSpace(fm + "\n\n" + body)
	}
	return connector.Item{
		Kind:             "doc",
		ExternalID:       p.ID,
		ParentExternalID: p.Parent,
		URL:              p.URL,
		UpdatedAt:        p.LastEdited,
		Version:          p.LastEdited,
		Title:            slackFirst(p.Title, notionTitleProp(p.Properties)),
		Body:             body,
		Meta:             map[string]any{"source": "notion", "parentType": p.ParentType, "databaseRow": row, "via": "claude"},
	}, p.Links, true, nil
}

// notionFrontMatter lists the properties other than the title (database rows).
func notionFrontMatter(props map[string]any) string {
	var keys []string
	for k := range props {
		if k != "title" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("---\n")
	for _, k := range keys {
		v := props[k]
		s, ok := v.(string)
		if !ok {
			j, _ := json.Marshal(v)
			s = string(j)
		}
		b.WriteString(k + ": " + s + "\n")
	}
	b.WriteString("---")
	return b.String()
}

func notionTitleProp(props map[string]any) string {
	s, _ := props["title"].(string)
	return strings.TrimSpace(s)
}

// notionTooLargeBody stands in for a page body the CLI would not pass on.
const notionTooLargeBody = "(내용이 너무 커서 가져오지 못함)"

// notionStandIn is the item for a page too large to fetch, so the gap shows:
// the notice plus whatever the search hit gave (title, URL, stamp, excerpt),
// marked truncated with a skipped_reason. Seen takes the hit's stamp so the
// page is not planned again until it is edited; a later full fetch carries a
// finer stamp and replaces the item.
func notionStandIn(st *notionState, t notionTask) (connector.Item, bool) {
	if t.Stamp != "" && st.Seen[t.ID] == t.Stamp {
		return connector.Item{}, false
	}
	st.Seen[t.ID] = t.Stamp
	link, _, _ := strings.Cut(t.URL, "?")
	if link == "" {
		link = "https://app.notion.com/p/" + strings.ReplaceAll(t.ID, "-", "")
	}
	body := notionTooLargeBody
	if t.Excerpt != "" {
		body += "\n\n" + t.Excerpt
	}
	parentType := ""
	if t.Parent != "" {
		parentType = "page_id"
	}
	return connector.Item{
		Kind:             "doc",
		ExternalID:       t.ID,
		ParentExternalID: t.Parent,
		URL:              link,
		UpdatedAt:        t.Stamp,
		Version:          t.Stamp,
		Title:            t.Title,
		Body:             body,
		Meta: map[string]any{"source": "notion", "parentType": parentType, "databaseRow": false, "via": "claude",
			"truncated": true, "skipped_reason": "too_large"},
	}, true
}
