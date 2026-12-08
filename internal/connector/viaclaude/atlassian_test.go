package viaclaude

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/llm"
)

const atlCloud = "a654c8f0-0667-4fa0-b293-14443c8999b9"

// atlFake answers tool calls with canned result texts and records them.
type atlFake struct {
	mu     sync.Mutex
	calls  []llm.ToolCall
	answer func(call llm.ToolCall) (string, error)
}

func (f *atlFake) Call(_ context.Context, call llm.ToolCall) ([]string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
	s, err := f.answer(call)
	if err != nil {
		return nil, err
	}
	return []string{s}, nil
}

func (f *atlFake) tools() []string {
	var out []string
	for _, c := range f.calls {
		out = append(out, atlShortTool(c.Tool))
	}
	return out
}

func src(kind string, cfg any) connector.Source {
	b, _ := json.Marshal(cfg)
	return connector.Source{ID: "s1", Kind: kind, Config: b}
}

const atlResources = `{"data":{"resources":[{"cloudId":"` + atlCloud + `","url":"https://acme.atlassian.net",` +
	`"products":[{"id":"jira","access":"read-write"},{"id":"confluence","access":"read-write"}]}]}}`

// Jira page 1: an issue whose description came back as HTML and whose
// comments were cut (total 2, one inline); page 2: a markdown issue.
const jiraPage1 = `{"data":{"issues":[{"id":"93504","key":"PM-11990","fields":{"summary":"[서버] 체중 목표 달성 뱃지",` +
	`"issuetype":{"name":"Task"},"parent":{"key":"PM-915","fields":{"issuetype":{"name":"에픽"}}},` +
	`"created":"2026-11-20T13:50:18.812+0900","description":"<p data-local-id=\"f0\">이슈 &quot;달성&quot;</p><ol><li><p>되돌림</p></li></ol>",` +
	`"project":{"key":"PM"},"reporter":{"accountId":"r1","displayName":"성지윤"},"labels":["SUS"],` +
	`"comment":{"comments":[{"id":"92444","author":{"displayName":"김현수A"},"body":"<p>preview-3 배포</p>","created":"2026-11-25T15:23:25.122+0900"}],"total":2},` +
	`"issuelinks":[{"type":{"name":"Relates","inward":"relates to","outward":"relates to"},"inwardIssue":{"key":"PM-11667"}},` +
	`{"type":{"name":"Blocks","inward":"is blocked by","outward":"blocks"},"outwardIssue":{"key":"PM-11991"}}],` +
	`"assignee":{"displayName":"김현수A"},"updated":"2026-11-25T16:12:55.857+0900",` +
	`"status":{"name":"완료","statusCategory":{"key":"done","name":"Done"}}}}],` +
	`"nextPageToken":"TOKEN2","isLast":false,"appliedContentFormat":"html"}}`

const jiraPage2 = `{"data":{"issues":[{"id":"93505","key":"PM-11991","fields":{"summary":"[앱] 뱃지","issuetype":{"name":"Task"},` +
	`"created":"2026-11-20T13:50:30.242+0900","description":"**굵게** 설명","project":{"key":"PM"},"labels":[],` +
	`"comment":{"comments":[],"total":0},"issuelinks":[],"updated":"2026-11-25T16:18:41.870+0900",` +
	`"status":{"name":"진행 중","statusCategory":{"name":"In Progress"}}}}],"isLast":true,"appliedContentFormat":"markdown"}}`

const jiraComments = `{"data":{"startAt":0,"maxResults":100,"total":2,"isLast":true,"appliedContentFormat":"markdown","comments":[` +
	`{"id":"92444","author":{"displayName":"김현수A"},"body":"preview-3 배포","created":"2026-11-25T15:23:25.122+0900"},` +
	`{"id":"92450","author":{"displayName":"조민서"},"body":"확인","created":"2026-11-25T16:00:00.000+0900"}]}}`

func jiraAnswer(call llm.ToolCall) (string, error) {
	switch atlShortTool(call.Tool) {
	case "getAccessibleAtlassianResources":
		return atlResources, nil
	case "searchJiraIssuesUsingJql":
		if call.Args["nextPageToken"] == "TOKEN2" {
			return jiraPage2, nil
		}
		return jiraPage1, nil
	case "listJiraIssueComments":
		return jiraComments, nil
	}
	return "", fmt.Errorf("unexpected tool %s", call.Tool)
}

func TestAtlJiraPullPagesCursorAndItems(t *testing.T) {
	f := &atlFake{answer: jiraAnswer}
	useFake(t, f)
	c, err := connector.New(src(KindJira, map[string]any{"site": "acme.atlassian.net", "projects": []string{"PM"},
		"since": "2026-11-25"}), "ignored")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	b1, cur1, err := c.Pull(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if b1.Done || len(b1.Items) != 3 {
		t.Fatalf("page 1: done=%v items=%d", b1.Done, len(b1.Items))
	}
	search := f.calls[1]
	if got := search.Args["jql"]; got != `project in ("PM") AND updated >= "2026-11-25" ORDER BY updated ASC` {
		t.Fatalf("jql = %v", got)
	}
	if search.Args["cloudId"] != atlCloud || search.Args["view"] != "full" {
		t.Fatalf("search args = %v", search.Args)
	}
	is := b1.Items[0]
	if is.Kind != "issue" || is.ExternalID != "PM-11990" || is.URL != "https://acme.atlassian.net/browse/PM-11990" {
		t.Fatalf("issue item = %+v", is)
	}
	if !strings.HasPrefix(is.Body, "상태: 완료\n유형: Task\n담당: 김현수A\n\n") || !strings.Contains(is.Body, `이슈 "달성"`) ||
		strings.Contains(is.Body, "<p") {
		t.Fatalf("issue body = %q", is.Body)
	}
	m := is.Meta
	if m["key"] != "PM-11990" || m["project"] != "PM" || m["status"] != "완료" || m["status_category"] != "Done" ||
		m["assignee"] != "김현수A" || m["reporter"] != "성지윤" || m["parent"] != "PM-915" || m["epic"] != "PM-915" {
		t.Fatalf("meta = %v", m)
	}
	links := m["links"].([]map[string]string)
	if len(links) != 2 || links[0]["key"] != "PM-11667" || links[1]["relation"] != "blocks" || links[1]["key"] != "PM-11991" {
		t.Fatalf("links = %v", links)
	}
	cm := b1.Items[2]
	if cm.Kind != "issue_comment" || cm.ExternalID != "92450" || cm.ParentExternalID != "PM-11990" ||
		cm.Meta["issue"] != "PM-11990" || cm.UpdatedAt != "2026-11-25T16:00:00.000+0900" ||
		!strings.HasSuffix(cm.URL, "/browse/PM-11990?focusedCommentId=92450") {
		t.Fatalf("comment item = %+v", cm)
	}
	if got := f.tools(); strings.Join(got, ",") != "getAccessibleAtlassianResources,searchJiraIssuesUsingJql,listJiraIssueComments" {
		t.Fatalf("tools = %v", got)
	}

	b2, cur2, err := c.Pull(ctx, cur1)
	if err != nil {
		t.Fatal(err)
	}
	if !b2.Done || len(b2.Items) != 1 || b2.Items[0].Body != "상태: 진행 중\n유형: Task\n담당: \n\n**굵게** 설명" {
		t.Fatalf("page 2: done=%v items=%+v", b2.Done, b2.Items)
	}
	if f.calls[3].Args["nextPageToken"] != "TOKEN2" {
		t.Fatalf("page 2 args = %v", f.calls[3].Args)
	}
	if cur2 != `{"since":"2026-11-25T16:18:41.870+0900","seen":["PM-11991"]}` {
		t.Fatalf("cursor = %s", cur2)
	}
	// the next pass reaches a day back and drops what the last pass took
	b3, _, err := c.Pull(ctx, cur2)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.calls[len(f.calls)-1].Args["jql"]; got != `project in ("PM") AND updated >= "2026-11-24" ORDER BY updated ASC` {
		t.Fatalf("next jql = %v", got)
	}
	if len(b3.Items) != 0 {
		t.Fatalf("re-collected %d items", len(b3.Items))
	}
}

func TestAtlJiraMaxIssuesPerRunEndsPass(t *testing.T) {
	f := &atlFake{answer: jiraAnswer}
	useFake(t, f)
	c, err := NewJira(src(KindJira, map[string]any{"site": "https://acme.atlassian.net", "cloudId": atlCloud,
		"projects": []string{"PM"}, "maxIssuesPerRun": 1}))
	if err != nil {
		t.Fatal(err)
	}
	b, cur, err := c.Pull(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !b.Done || cur != `{"since":"2026-11-25T16:12:55.857+0900","seen":["PM-11990"]}` {
		t.Fatalf("done=%v cursor=%s", b.Done, cur)
	}
	if f.tools()[0] != "searchJiraIssuesUsingJql" { // site+cloudId given: no resource lookup
		t.Fatalf("tools = %v", f.tools())
	}
}

// TestAtlJiraNoGapAcrossZones: the watermark and the issues carry different
// offsets; nothing at or after the watermark is lost, nothing before it (or
// seen on it) is taken again, and the JQL date is before the watermark in
// every zone JQL might read it in.
func TestAtlJiraNoGapAcrossZones(t *testing.T) {
	issue := func(key, updated string) string {
		return `{"key":"` + key + `","fields":{"summary":"s","project":{"key":"PM"},"status":{"name":"할 일"},` +
			`"comment":{"comments":[],"total":0},"updated":"` + updated + `"}}`
	}
	page := `{"data":{"issues":[` + strings.Join([]string{
		issue("PM-1", "2026-11-26T10:29:00.000+0000"), // before the watermark
		issue("PM-2", "2026-11-27T00:00:00.000+1400"), // 10:00Z, before
		issue("PM-3", "2026-11-26T23:30:00.000+1300"), // 10:30Z, on it, seen
		issue("PM-4", "2026-11-26T23:30:00.000+1300"), // 10:30Z, on it, new
		issue("PM-5", "2026-11-26T01:00:00.000-1000"), // 11:00Z, after
	}, ",") + `],"isLast":true}}`
	f := &atlFake{answer: func(call llm.ToolCall) (string, error) { return page, nil }}
	useFake(t, f)
	c, err := NewJira(src(KindJira, map[string]any{"site": "acme.atlassian.net", "cloudId": atlCloud, "projects": []string{"PM"}}))
	if err != nil {
		t.Fatal(err)
	}
	wm := "2026-11-25T23:30:00.000-1100" // 2026-11-26T10:30Z
	b, cur, err := c.Pull(context.Background(), `{"since":"`+wm+`","seen":["PM-3"]}`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range b.Items {
		got = append(got, it.ExternalID)
	}
	if strings.Join(got, ",") != "PM-4,PM-5" || !b.Done {
		t.Fatalf("items = %v done=%v", got, b.Done)
	}
	if cur != `{"since":"2026-11-26T01:00:00.000-1000","seen":["PM-5"]}` {
		t.Fatalf("cursor = %s", cur)
	}
	if jql := f.calls[0].Args["jql"]; jql != `project in ("PM") AND updated >= "2026-11-25" ORDER BY updated ASC` {
		t.Fatalf("jql = %v", jql)
	}
	for _, w := range []string{wm, "2026-11-26T00:00:00.000+1400", "2026-11-26T23:59:59.999-1200", "2026-03-01T00:00:00.000+0000"} {
		q, err := jiraJQL([]string{"PM"}, w)
		if err != nil {
			t.Fatal(err)
		}
		date := q[strings.Index(q, `>= "`)+4 : strings.Index(q, `>= "`)+14]
		wt, _ := atlParseTime(w, time.UTC)
		for off := -12; off <= 14; off++ {
			mid, _ := time.ParseInLocation("2006-01-02", date, time.FixedZone("z", off*3600))
			if !mid.Before(wt) {
				t.Errorf("watermark %s: bound %s in UTC%+d is %s, not before it", w, date, off, mid.UTC())
			}
		}
	}
}

func TestAtlRejectsInjectionAndBadConfig(t *testing.T) {
	useFake(t, &atlFake{answer: jiraAnswer})
	bad := []connector.Source{
		src(KindJira, map[string]any{"projects": []string{`PM") OR project = "X`}}),
		src(KindJira, map[string]any{"projects": []string{"PM ORDER"}}),
		src(KindJira, map[string]any{"projects": []string{}}),
		src(KindJira, map[string]any{"projects": []string{"PM"}, "site": "http://evil.example"}),
		src(KindJira, map[string]any{"projects": []string{"PM"}, "cloudId": `x" OR`}),
		src(KindJira, map[string]any{"projects": []string{"PM"}, "since": "어제"}),
		src(KindConfluence, map[string]any{"spaces": []string{`ENG" OR space = "HR`}}),
		src(KindConfluence, map[string]any{"spaces": []string{`ENG\`}}),
		src(KindConfluence, map[string]any{"spaces": []string{}}),
	}
	for _, s := range bad {
		if _, err := connector.New(s, ""); err == nil {
			t.Errorf("accepted %s %s", s.Kind, s.Config)
		}
	}
	if _, err := connector.New(src(KindConfluence, map[string]any{"spaces": []string{"ENG", "~712020-abc"}}), ""); err != nil {
		t.Errorf("rejected a personal space key: %v", err)
	}
}

func TestAtlWriteToolRefusedBeforeCall(t *testing.T) {
	f := &atlFake{answer: func(llm.ToolCall) (string, error) { return "{}", nil }}
	for _, tool := range []string{
		"mcp__plugin_atlassian_atlassian__createJiraIssue",
		"mcp__plugin_atlassian_atlassian__addOrEditJiraIssueComment",
		"mcp__plugin_atlassian_atlassian__executeRead",
		"mcp__plugin_atlassian_atlassian__updateConfluenceContent",
	} {
		var out any
		if err := atlCallJSON(context.Background(), f, tool, map[string]any{}, &out); err == nil {
			t.Errorf("%s was allowed", tool)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("caller reached: %v", f.tools())
	}
	for _, tool := range []string{toolResources, toolUserInfo, toolSearchJQL, toolComments, toolSearchCQL, toolConfContent} {
		if !ReadOnlyTools[tool] {
			t.Errorf("%s missing from ReadOnlyTools", tool)
		}
	}
}

func TestAtlToolErrorPayload(t *testing.T) {
	f := &atlFake{answer: func(llm.ToolCall) (string, error) {
		return `{"error":{"message":"The value 'NOPE' does not exist for the field 'project'."}}`, nil
	}}
	var out any
	err := atlCallJSON(context.Background(), f, toolSearchJQL, map[string]any{}, &out)
	if err == nil || !strings.Contains(err.Error(), "NOPE") {
		t.Fatalf("err = %v", err)
	}
	f.answer = func(llm.ToolCall) (string, error) { return "Output too large, saved to /tmp/x", nil }
	if err := atlCallJSON(context.Background(), f, toolSearchJQL, map[string]any{}, &out); err == nil {
		t.Fatal("non-JSON result accepted")
	}
}

func TestAtlJiraTestScope(t *testing.T) {
	f := &atlFake{answer: func(call llm.ToolCall) (string, error) {
		switch atlShortTool(call.Tool) {
		case "getAccessibleAtlassianResources":
			return atlResources, nil
		case "atlassianUserInfo":
			return `{"data":{"accountId":"712020:me"}}`, nil
		case "searchJiraIssuesUsingJql":
			if strings.Contains(call.Args["jql"].(string), `"GONE"`) {
				return `{"error":"project GONE does not exist"}`, nil
			}
			return `{"data":{"issues":[{"key":"PM-1"}],"isLast":true}}`, nil
		}
		return "", fmt.Errorf("unexpected %s", call.Tool)
	}}
	useFake(t, f)
	c, err := connector.New(src(KindJira, map[string]any{"projects": []string{"PM", "GONE"}}), "")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := c.Test(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sc.Account != "712020:me" || sc.Items != 1 || len(sc.Warnings) != 1 || !strings.Contains(sc.Warnings[0], "GONE") {
		t.Fatalf("scope = %+v", sc)
	}
}

func TestAtlSiteResolution(t *testing.T) {
	two := `{"data":{"resources":[{"cloudId":"c1","url":"https://a.atlassian.net","products":[{"id":"jira"}]},` +
		`{"cloudId":"c2","url":"https://b.atlassian.net","products":[{"id":"confluence"}]}]}}`
	f := &atlFake{answer: func(llm.ToolCall) (string, error) { return two, nil }}
	ctx := context.Background()
	if _, err := atlResolveSite(ctx, f, "", "", "jira", false); err == nil {
		t.Error("ambiguous site accepted")
	}
	s, err := atlResolveSite(ctx, f, "https://b.atlassian.net/wiki", "", "confluence", false)
	if err != nil || s.cloudID != "c2" || s.base != "https://b.atlassian.net" {
		t.Errorf("site = %+v, %v", s, err)
	}
	if _, err := atlResolveSite(ctx, f, "", "c2", "jira", false); err == nil {
		t.Error("site without jira accepted")
	}
}

// Confluence: page 1 has a page older than the watermark (skipped without a
// body fetch), one on the watermark already seen (skipped) and a new one;
// page 2 has one more.
func confAnswer(fetched *[]string) func(llm.ToolCall) (string, error) {
	hit := func(id, title, mod string) string {
		return `{"content":{"id":"` + id + `","type":"page","status":"current","title":"` + title + `","_links":{"webui":"/spaces/ENG/pages/` + id + `/x"}},` +
			`"title":"` + title + `","url":"/spaces/ENG/pages/` + id + `/x","resultGlobalContainer":{"title":"운영","displayUrl":"/spaces/ENG"},"lastModified":"` + mod + `"}`
	}
	return func(call llm.ToolCall) (string, error) {
		switch atlShortTool(call.Tool) {
		case "getAccessibleAtlassianResources":
			return atlResources, nil
		case "searchConfluence":
			if call.Args["cursor"] == "C2" {
				return `{"data":{"results":[` + hit("300", "셋", "2026-11-26T05:11:06.000Z") + `],"_links":{"base":"https://acme.atlassian.net/wiki"}}}`, nil
			}
			return `{"data":{"results":[` + hit("100", "옛것", "2026-11-24T23:00:00.000Z") + `,` +
				hit("150", "경계", "2026-11-25T00:00:00.000Z") + `,` + hit("200", "둘", "2026-11-25T06:35:00.000Z") +
				`],"_links":{"next":"/rest/api/search?next=true&cursor=C2&limit=10"}}}`, nil
		case "getConfluenceContent":
			id := call.Args["content_id"].(string)
			*fetched = append(*fetched, id)
			body := `{"format":"markdown","value":"- 회고 일정\n"}`
			if id == "300" {
				body = `{"format":"html","value":"<h2>제목</h2><p>본문 &amp; 끝</p>"}`
			}
			return `{"data":{"id":"` + id + `","type":"page","title":"T` + id + `","status":"current","spaceId":"130252836","body":` + body +
				`,"metadata":{"createdAt":"2026-11-25T06:35:00.687Z","authorId":"a1","version":{"number":3,"createdAt":"2026-11-25T06:35:00.687Z","author":{"accountId":"a2"}}}}}`, nil
		}
		return "", fmt.Errorf("unexpected %s", call.Tool)
	}
}

func TestAtlConfluencePullPagesCursorAndItems(t *testing.T) {
	var fetched []string
	f := &atlFake{answer: confAnswer(&fetched)}
	useFake(t, f)
	c, err := connector.New(src(KindConfluence, map[string]any{"spaces": []string{"ENG"}}), "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	start := `{"since":"2026-11-25T00:00:00Z","seen":["150"]}`
	b1, cur1, err := c.Pull(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.calls[1].Args["cql"]; got != `space in ("ENG") AND type=page AND lastmodified >= "2026-11-24" ORDER BY lastmodified ASC` {
		t.Fatalf("cql = %v", got)
	}
	if b1.Done || len(b1.Items) != 1 || strings.Join(fetched, ",") != "200" {
		t.Fatalf("page 1: done=%v items=%d fetched=%v", b1.Done, len(b1.Items), fetched)
	}
	d := b1.Items[0]
	if d.Kind != "doc" || d.ExternalID != "200" || d.URL != "https://acme.atlassian.net/wiki/spaces/ENG/pages/200/x" ||
		d.Version != "3" || d.Author != "a1" || d.Body != "- 회고 일정" || d.Title != "T200" ||
		d.Meta["space"] != "ENG" || d.Meta["space_id"] != "130252836" || d.Meta["version_by"] != "a2" || d.Meta["path"] != "T200" {
		t.Fatalf("doc = %+v", d)
	}
	b2, cur2, err := c.Pull(ctx, cur1)
	if err != nil {
		t.Fatal(err)
	}
	if !b2.Done || len(b2.Items) != 1 || !strings.Contains(b2.Items[0].Body, "## 제목") || !strings.Contains(b2.Items[0].Body, "본문 & 끝") {
		t.Fatalf("page 2: done=%v items=%+v", b2.Done, b2.Items)
	}
	if cur2 != `{"since":"2026-11-26T05:11:06Z","seen":["300"]}` {
		t.Fatalf("cursor = %s", cur2)
	}
}

func TestAtlConfluenceMaxPagesPerRun(t *testing.T) {
	var fetched []string
	f := &atlFake{answer: confAnswer(&fetched)}
	useFake(t, f)
	c, err := NewConfluence(src(KindConfluence, map[string]any{"spaces": []string{"ENG"}, "maxPagesPerRun": 2,
		"since": "2026-11-24", "site": "acme.atlassian.net", "cloudId": atlCloud}))
	if err != nil {
		t.Fatal(err)
	}
	b, cur, err := c.Pull(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !b.Done || len(b.Items) != 2 || cur != `{"since":"2026-11-25T00:00:00Z","seen":["150"]}` || strings.Join(fetched, ",") != "100,150" {
		t.Fatalf("done=%v items=%d cursor=%s", b.Done, len(b.Items), cur)
	}
}

// TestAtlSmokeReal reads a few real PM issues through the logged-in Claude.
// ATLAS_VIACLAUDE_SMOKE=1 only: it spends a few minutes and model calls.
func TestAtlSmokeReal(t *testing.T) {
	if os.Getenv("ATLAS_VIACLAUDE_SMOKE") != "1" {
		t.Skip("ATLAS_VIACLAUDE_SMOKE=1 to run")
	}
	since := time.Now().AddDate(0, 0, -3).Format("2006-01-02")
	c, err := NewJira(src(KindJira, map[string]any{"projects": []string{"PM"}, "since": since, "maxIssuesPerRun": 5}))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	b, cur, err := c.Pull(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	issues := 0
	for _, it := range b.Items {
		if it.Kind == "issue" {
			issues++
			if it.ExternalID == "" || it.Meta["status"] == "" || !strings.Contains(it.URL, "/browse/") {
				t.Errorf("bad issue item %+v", it)
			}
		}
	}
	t.Logf("[실측] jira-claude 1페이지: issue %d, items %d, done=%v, %s, cursor=%s",
		issues, len(b.Items), b.Done, time.Since(start).Round(time.Second), cur)
	if issues == 0 {
		t.Fatal("no issue collected")
	}
}

func TestAtlRetriesOnceWhenCallRefused(t *testing.T) {
	n := 0
	f := &atlFake{answer: func(llm.ToolCall) (string, error) {
		n++
		if n == 1 {
			return "", llm.ErrToolRefused
		}
		return `{"data":{"accountId":"a"}}`, nil
	}}
	var out struct{ AccountID string }
	if err := atlCallJSON(context.Background(), f, toolUserInfo, map[string]any{}, &out); err != nil || out.AccountID != "a" || n != 2 {
		t.Fatalf("err=%v out=%+v calls=%d", err, out, n)
	}
	n = -10 // keeps refusing
	f.answer = func(llm.ToolCall) (string, error) { return "", llm.ErrToolRefused }
	if err := atlCallJSON(context.Background(), f, toolUserInfo, map[string]any{}, &out); err == nil || len(f.calls) != 4 {
		t.Fatalf("err=%v calls=%d", err, len(f.calls))
	}
}
