// Package confluence is the Confluence Cloud connector (DESIGN §5.2, kind
// "confluence"): page bodies of the configured spaces through REST v2
// (/wiki/api/v2/spaces/{id}/pages?body-format=storage), converted to markdown.
// Read-only.
package confluence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/connector/atlassian"
)

// Kind is the sources.kind this package registers.
const Kind = "confluence"

func init() {
	connector.Register(Kind, func(src connector.Source, secret string) (connector.Connector, error) {
		return New(src, secret)
	})
}

// Config is sources.config_json of a Confluence source.
type Config struct {
	Site   string   `json:"site"`
	Email  string   `json:"email"`
	Spaces []string `json:"spaces"` // space keys
	// Since limits the first pull: "2006-01-02" or RFC 3339.
	Since string `json:"since,omitempty"`
}

// Connector pulls one Confluence site.
type Connector struct {
	cfg    Config
	c      *atlassian.Client
	spaces []space         // resolved once per connector
	nodes  map[string]node // ancestor cache: "<type>:<id>"
}

type space struct{ ID, Key string }

// node is the part of a content item needed to build a page path.
type node struct {
	ID, Title, ParentID, ParentType string
}

// New builds the connector from a source row and its API token.
func New(src connector.Source, token string) (*Connector, error) {
	var cfg Config
	if err := json.Unmarshal(src.Config, &cfg); err != nil {
		return nil, fmt.Errorf("confluence: config: %w", err)
	}
	if len(cfg.Spaces) == 0 {
		return nil, errors.New("confluence: config.spaces is empty")
	}
	c, err := atlassian.New(cfg.Site, cfg.Email, token)
	if err != nil {
		return nil, err
	}
	return &Connector{cfg: cfg, c: c, nodes: map[string]node{}}, nil
}

// Test proves the token works and counts the visible spaces.
func (cf *Connector) Test(ctx context.Context) (connector.Scope, error) {
	var me struct {
		AccountID   string `json:"accountId"`
		DisplayName string `json:"displayName"`
	}
	if err := cf.c.GetJSON(ctx, "/wiki/rest/api/user/current", nil, &me); err != nil {
		return connector.Scope{}, err
	}
	scope := connector.Scope{Account: me.DisplayName}
	if scope.Account == "" {
		scope.Account = me.AccountID
	}
	n, err := cf.countSpaces(ctx)
	if err != nil {
		return scope, err
	}
	scope.Items = n
	_, missing, err := cf.resolveSpaces(ctx)
	if err != nil {
		return scope, err
	}
	if len(missing) > 0 {
		scope.Warnings = append(scope.Warnings, "볼 수 없는 스페이스: "+strings.Join(missing, ", "))
	}
	return scope, nil
}

// maxSpacePages bounds the visible-space count (250 per page).
const maxSpacePages = 40

func (cf *Connector) countSpaces(ctx context.Context) (int, error) {
	total, cursor := 0, ""
	for i := 0; i < maxSpacePages; i++ {
		q := url.Values{"limit": {"250"}, "status": {"current"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var res struct {
			Results []space `json:"results"`
			Links   links   `json:"_links"`
		}
		if err := cf.c.GetJSON(ctx, "/wiki/api/v2/spaces", q, &res); err != nil {
			return 0, err
		}
		total += len(res.Results)
		if cursor = res.Links.cursor(); cursor == "" {
			break
		}
	}
	return total, nil
}

type links struct {
	Next  string `json:"next"`
	WebUI string `json:"webui"`
}

// cursor extracts the opaque cursor from the relative `next` link.
func (l links) cursor() string {
	if l.Next == "" {
		return ""
	}
	u, err := url.Parse(l.Next)
	if err != nil {
		return ""
	}
	return u.Query().Get("cursor")
}

// resolveSpaces maps the configured keys to ids (config order).
func (cf *Connector) resolveSpaces(ctx context.Context) (found []space, missing []string, err error) {
	var res struct {
		Results []space `json:"results"`
	}
	q := url.Values{"keys": {strings.Join(cf.cfg.Spaces, ",")}, "limit": {"250"}}
	if err := cf.c.GetJSON(ctx, "/wiki/api/v2/spaces", q, &res); err != nil {
		return nil, nil, err
	}
	byKey := map[string]space{}
	for _, s := range res.Results {
		byKey[s.Key] = s
	}
	for _, k := range cf.cfg.Spaces {
		if s, ok := byKey[k]; ok {
			found = append(found, s)
		} else {
			missing = append(missing, k)
		}
	}
	return found, missing, nil
}

func (cf *Connector) spaceList(ctx context.Context) ([]space, error) {
	if cf.spaces != nil {
		return cf.spaces, nil
	}
	found, missing, err := cf.resolveSpaces(ctx)
	if err != nil {
		return nil, err
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("confluence: spaces not found or not visible: %s", strings.Join(missing, ", "))
	}
	cf.spaces = found
	return found, nil
}

// state is the persisted cursor.
//
// Pages are read newest first, so a pass stops at the first page older than
// the watermark Wm (the newest modification of the previous pass). Seen holds
// id -> version of the pages modified exactly at Wm, so a page on the boundary
// is skipped when its version did not change. Nm/NSeen are the next Wm/Seen
// while a pass is running; Si/Cursor say where in which space it is.
type state struct {
	Wm     string         `json:"wm,omitempty"`
	Seen   map[string]int `json:"seen,omitempty"`
	Nm     string         `json:"nm,omitempty"`
	NSeen  map[string]int `json:"nseen,omitempty"`
	Si     int            `json:"si,omitempty"`
	Cursor string         `json:"cursor,omitempty"`
}

func parseState(cursor string) (state, error) {
	var st state
	if cursor == "" {
		return st, nil
	}
	if err := json.Unmarshal([]byte(cursor), &st); err != nil {
		return st, fmt.Errorf("confluence: bad cursor: %w", err)
	}
	return st, nil
}

func encode(st state) string {
	b, err := json.Marshal(st)
	if err != nil { // strings, ints and maps of them cannot fail to marshal
		panic(err)
	}
	return string(b)
}

// startPass seeds the running watermark with the previous one.
func (st *state) startPass(since string) error {
	if st.Wm == "" && since != "" {
		t, err := parseSince(since)
		if err != nil {
			return err
		}
		st.Wm = t.Format(time.RFC3339Nano)
	}
	if st.Nm == "" {
		st.Nm = st.Wm
		st.NSeen = map[string]int{}
		for id, v := range st.Seen {
			st.NSeen[id] = v
		}
	}
	return nil
}

func parseSince(s string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("confluence: bad since %q", s)
}

// observe records a page seen in this pass.
func (st *state) observe(id string, version int, mod time.Time) {
	nm, _ := time.Parse(time.RFC3339, st.Nm)
	switch {
	case st.Nm == "" || mod.After(nm):
		st.Nm = mod.Format(time.RFC3339Nano)
		st.NSeen = map[string]int{id: version}
	case mod.Equal(nm):
		st.NSeen[id] = version
	}
}

// unchanged reports whether a page on the watermark boundary is the version
// already collected.
func (st *state) unchanged(id string, version int, mod time.Time) bool {
	wm, err := time.Parse(time.RFC3339, st.Wm)
	return err == nil && mod.Equal(wm) && st.Seen[id] == version
}

type page struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	SpaceID    string `json:"spaceId"`
	ParentID   string `json:"parentId"`
	ParentType string `json:"parentType"`
	AuthorID   string `json:"authorId"`
	CreatedAt  string `json:"createdAt"`
	Version    struct {
		Number    int    `json:"number"`
		CreatedAt string `json:"createdAt"`
		AuthorID  string `json:"authorId"`
	} `json:"version"`
	Body struct {
		Storage struct {
			Value string `json:"value"`
		} `json:"storage"`
	} `json:"body"`
	Links links `json:"_links"`
}

type pageList struct {
	Results []page `json:"results"`
	Links   links  `json:"_links"`
}

// Pull reads one page of one space, newest modification first.
func (cf *Connector) Pull(ctx context.Context, cursor string) (connector.Batch, string, error) {
	st, err := parseState(cursor)
	if err != nil {
		return connector.Batch{}, "", err
	}
	if err := st.startPass(cf.cfg.Since); err != nil {
		return connector.Batch{}, "", err
	}
	spaces, err := cf.spaceList(ctx)
	if err != nil {
		return connector.Batch{}, "", err
	}
	if st.Si >= len(spaces) {
		return connector.Batch{Done: true}, encode(finish(st)), nil
	}
	sp := spaces[st.Si]
	list, err := cf.listPages(ctx, sp.ID, st.Cursor)
	if err != nil {
		return connector.Batch{}, "", err
	}
	items, reachedOld, err := cf.collect(ctx, &st, sp, list.Results)
	if err != nil {
		return connector.Batch{}, "", err
	}
	if next := list.Links.cursor(); next != "" && !reachedOld {
		st.Cursor = next
		return connector.Batch{Items: items}, encode(st), nil
	}
	st.Si++
	st.Cursor = ""
	if st.Si >= len(spaces) {
		return connector.Batch{Items: items, Done: true}, encode(finish(st)), nil
	}
	return connector.Batch{Items: items}, encode(st), nil
}

// finish turns a completed pass into the state of the next one.
func finish(st state) state {
	return state{Wm: st.Nm, Seen: st.NSeen}
}

func (cf *Connector) listPages(ctx context.Context, spaceID, cursor string) (pageList, error) {
	q := url.Values{
		"body-format": {"storage"},
		"sort":        {"-modified-date"},
		"status":      {"current"},
		"limit":       {strconv.Itoa(atlassian.PageSize)},
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var list pageList
	err := cf.c.GetJSON(ctx, "/wiki/api/v2/spaces/"+url.PathEscape(spaceID)+"/pages", q, &list)
	return list, err
}

// collect converts the pages newer than the watermark; reachedOld is true
// once a page older than it shows up (everything after is older too).
func (cf *Connector) collect(ctx context.Context, st *state, sp space, pages []page) (items []connector.Item, reachedOld bool, err error) {
	wm, _ := time.Parse(time.RFC3339, st.Wm)
	for _, p := range pages {
		mod, perr := time.Parse(time.RFC3339, p.Version.CreatedAt)
		if perr != nil {
			return nil, false, fmt.Errorf("confluence: page %s: bad modified time: %w", p.ID, perr)
		}
		if st.Wm != "" && mod.Before(wm) {
			return items, true, nil
		}
		cf.nodes["page:"+p.ID] = node{p.ID, p.Title, p.ParentID, p.ParentType}
		st.observe(p.ID, p.Version.Number, mod)
		if st.unchanged(p.ID, p.Version.Number, mod) {
			continue
		}
		it, err := cf.pageItem(ctx, sp, p)
		if err != nil {
			return nil, false, err
		}
		items = append(items, it)
	}
	return items, false, nil
}
