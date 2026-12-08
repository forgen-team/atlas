package viaclaude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/connector/atlassian"
	"github.com/forgen-team/atlas/internal/connector/confluence"
	"github.com/forgen-team/atlas/internal/llm"
)

// Atlassian plugin tools used by jira-claude and confluence-claude.
const (
	toolResources   = "mcp__plugin_atlassian_atlassian__getAccessibleAtlassianResources"
	toolUserInfo    = "mcp__plugin_atlassian_atlassian__atlassianUserInfo"
	toolSearchJQL   = "mcp__plugin_atlassian_atlassian__searchJiraIssuesUsingJql"
	toolComments    = "mcp__plugin_atlassian_atlassian__listJiraIssueComments"
	toolGetIssue    = "mcp__plugin_atlassian_atlassian__getJiraIssue"
	toolSearchCQL   = "mcp__plugin_atlassian_atlassian__searchConfluence"
	toolConfContent = "mcp__plugin_atlassian_atlassian__getConfluenceContent"
)

// site is the Atlassian site a source reads: the cloudId every tool takes and
// the base URL items link to.
type atlSite struct {
	cloudID string
	base    string // https://x.atlassian.net
}

type atlResource struct {
	CloudID  string `json:"cloudId"`
	URL      string `json:"url"`
	Products []struct {
		ID string `json:"id"`
	} `json:"products"`
}

var atlCloudIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// atlCheckSite validates the optional site and cloudId of a config.
func atlCheckSite(siteURL, cloudID string) error {
	if siteURL != "" {
		if _, err := atlassian.ParseSite(siteURL); err != nil {
			return err
		}
	}
	if cloudID != "" && !atlCloudIDPattern.MatchString(cloudID) {
		return fmt.Errorf("viaclaude: invalid cloudId %q", cloudID)
	}
	return nil
}

// atlResolveSite returns the site without a call when both site and cloudId are
// configured; otherwise it lists the accessible resources and picks the one
// matching site or cloudId (or the only one). product ("jira", "confluence")
// must be granted on it.
func atlResolveSite(ctx context.Context, c Caller, siteURL, cloudID, product string, check bool) (atlSite, error) {
	if siteURL != "" && cloudID != "" && !check {
		u, err := atlassian.ParseSite(siteURL)
		if err != nil {
			return atlSite{}, err
		}
		return atlSite{cloudID: cloudID, base: u.String()}, nil
	}
	var res struct {
		Resources []atlResource `json:"resources"`
	}
	if err := atlCallJSON(ctx, c, toolResources, map[string]any{}, &res); err != nil {
		return atlSite{}, err
	}
	pick, err := atlPickResource(res.Resources, siteURL, cloudID)
	if err != nil {
		return atlSite{}, err
	}
	granted := false
	for _, p := range pick.Products {
		granted = granted || p.ID == product
	}
	if !granted {
		return atlSite{}, fmt.Errorf("viaclaude: no %[2]s access on %[1]s", pick.URL, product)
	}
	u, err := atlassian.ParseSite(pick.URL)
	if err != nil {
		return atlSite{}, err
	}
	return atlSite{cloudID: pick.CloudID, base: u.String()}, nil
}

func atlPickResource(rs []atlResource, siteURL, cloudID string) (atlResource, error) {
	host := ""
	if siteURL != "" {
		u, err := atlassian.ParseSite(siteURL)
		if err != nil {
			return atlResource{}, err
		}
		host = u.Host
	}
	var match []atlResource
	for _, r := range rs {
		u, err := atlassian.ParseSite(r.URL)
		if err != nil {
			continue
		}
		if (cloudID == "" || r.CloudID == cloudID) && (host == "" || strings.EqualFold(u.Host, host)) {
			match = append(match, r)
		}
	}
	switch {
	case len(match) == 1:
		return match[0], nil
	case len(match) == 0:
		return atlResource{}, errors.New("viaclaude: none of the Atlassian sites connected to Claude matches the config")
	default:
		return atlResource{}, errors.New("viaclaude: there are several Atlassian sites; set site or cloudId in the config")
	}
}

// account names the Atlassian user Claude is logged in as (its accountId).
func atlAccount(ctx context.Context, c Caller) (string, error) {
	var me struct {
		AccountID   string `json:"accountId"`
		DisplayName string `json:"displayName"`
	}
	if err := atlCallJSON(ctx, c, toolUserInfo, map[string]any{}, &me); err != nil {
		return "", err
	}
	if me.DisplayName != "" {
		return me.DisplayName, nil
	}
	return me.AccountID, nil
}

// ErrTooLarge means the claude CLI did not pass the tool result on because
// it was over its output limit ("... exceeds maximum allowed tokens. Output
// has been saved to ..."). Callers ask again for less.
var ErrTooLarge = errors.New("viaclaude: tool result too large")

func atlTooLargeText(s string) bool {
	// Two CLI forms seen in real pulls (2026-11-26): the token cap message,
	// and a large result spilled to a file ("<persisted-output> Output too
	// large (61.8KB). Full output saved to: ..."). Both mean: ask for less.
	return strings.Contains(s, "exceeds maximum allowed tokens") ||
		strings.Contains(s, "<persisted-output>") || strings.Contains(s, "Output too large (")
}

// atlShrink halves a page size (at least 1); atlGrow raises it again by half
// (at least 1) up to def after a page went through.
func atlShrink(n int) int { return max(1, n/2) }

func atlGrow(n, def int) int {
	if n <= 0 || n >= def {
		return def
	}
	return min(def, n+max(1, n/2))
}

// atlCallJSON makes one read-only call and decodes its result. The Atlassian
// plugin wraps payloads in {"data": ...}; an {"error": ...} payload is an error.
func atlCallJSON(ctx context.Context, c Caller, tool string, args map[string]any, out any) error {
	if tool == toolExecuteRead {
		if name, _ := args["name"].(string); !bbReadOps[name] {
			return fmt.Errorf("viaclaude: executeRead operation %q is not on the read list", args["name"])
		}
	}
	parts, err := call(ctx, c, tool, args)
	if errors.Is(err, llm.ErrToolRefused) {
		// the model pressed the button with other arguments; a read is safe to ask again
		parts, err = call(ctx, c, tool, args)
	}
	if err != nil {
		if atlTooLargeText(err.Error()) {
			return fmt.Errorf("%w: %s", ErrTooLarge, atlShortTool(tool))
		}
		return err
	}
	raw := strings.TrimSpace(strings.Join(parts, ""))
	if !strings.HasPrefix(raw, "{") && atlTooLargeText(raw) {
		return fmt.Errorf("%w: %s", ErrTooLarge, atlShortTool(tool))
	}
	var env struct {
		Data  json.RawMessage `json:"data"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return fmt.Errorf("viaclaude: %s: result is not JSON (%s)", atlShortTool(tool), atlSnippet(raw))
	}
	if len(env.Error) > 0 && string(env.Error) != "null" {
		return fmt.Errorf("viaclaude: %s: %s", atlShortTool(tool), atlSnippet(string(env.Error)))
	}
	body := env.Data
	if len(body) == 0 {
		body = json.RawMessage(raw)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("viaclaude: %s: decode: %w", atlShortTool(tool), err)
	}
	return nil
}

func atlShortTool(tool string) string {
	return tool[strings.LastIndex(tool, "__")+2:]
}

func atlSnippet(s string) string {
	r := []rune(s)
	if len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}

// atlValidKey keeps JQL/CQL injection out: project and space keys are letters,
// digits and _ (personal space keys also have ~ and -). No quote, backslash or
// space can get into the query.
func atlValidKey(k string) bool {
	if k == "" || len(k) > 255 {
		return false
	}
	for _, r := range k {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '~' || r == '-') {
			return false
		}
	}
	return true
}

func atlQuoteKeys(keys []string) string {
	q := make([]string, len(keys))
	for i, k := range keys {
		q[i] = `"` + k + `"`
	}
	return strings.Join(q, ", ")
}

// atlParseTime reads a config since: "2006-01-02" (local midnight of loc) or RFC 3339.
func atlParseTime(s string, loc *time.Location) (time.Time, error) {
	for _, layout := range []string{"2006-01-02T15:04:05.000-0700", time.RFC3339Nano, "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("viaclaude: bad time %q", s)
}

// atlRichText turns a body the plugin returned as markdown or HTML into text:
// markdown is kept, HTML goes through the Confluence storage converter (tags
// stripped when that fails).
func atlRichText(s string) string {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "<") || !strings.Contains(t, "</") {
		return t
	}
	if md, err := confluence.StorageToMarkdown(t); err == nil {
		return md
	}
	return strings.TrimSpace(html.UnescapeString(atlTagPattern.ReplaceAllString(t, " ")))
}

var atlTagPattern = regexp.MustCompile(`<[^>]*>`)

// limit is a positive per-run cap or the default.
func atlLimit(n, def int) int {
	if n > 0 {
		return n
	}
	return def
}

var _ connector.Connector = (*JiraConnector)(nil)
var _ connector.Connector = (*ConfluenceConnector)(nil)
