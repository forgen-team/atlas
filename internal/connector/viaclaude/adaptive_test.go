package viaclaude

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/llm"
)

const tooLargeText = "Error: result (59,624 characters across 1 line) exceeds maximum allowed tokens. " +
	"Output has been saved to /tmp/x/tool-results/mcp-1.txt"

func TestAtlTooLargeIsMarked(t *testing.T) {
	f := &atlFake{answer: func(llm.ToolCall) (string, error) { return tooLargeText, nil }}
	var out any
	if err := atlCallJSON(context.Background(), f, toolSearchJQL, map[string]any{}, &out); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("text result: err = %v", err)
	}
	f.answer = func(llm.ToolCall) (string, error) { return "", fmt.Errorf("toolcall: tool error: %s", tooLargeText) }
	if err := atlCallJSON(context.Background(), f, toolSearchJQL, map[string]any{}, &out); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("error result: err = %v", err)
	}
	f.answer = func(llm.ToolCall) (string, error) { return "Error: something else", nil }
	if err := atlCallJSON(context.Background(), f, toolSearchJQL, map[string]any{}, &out); err == nil || errors.Is(err, ErrTooLarge) {
		t.Fatalf("other error: err = %v", err)
	}
	if atlGrow(1, 10) != 2 || atlGrow(2, 10) != 3 || atlGrow(8, 10) != 10 || atlShrink(1) != 1 || atlShrink(5) != 2 {
		t.Fatal("grow/shrink")
	}
}

func jiraIssueJSON(key, updated, desc string, comments string) string {
	return `{"key":"` + key + `","fields":{"summary":"s","project":{"key":"PM"},"status":{"name":"할 일"},"issuetype":{"name":"Task"},` +
		`"description":"` + desc + `",` + comments + `"updated":"` + updated + `"}}`
}

func TestAtlJiraShrinksPageAndRemembersSize(t *testing.T) {
	var sizes []any
	f := &atlFake{answer: func(call llm.ToolCall) (string, error) {
		sizes = append(sizes, call.Args["maxResults"])
		if call.Args["maxResults"].(int) > 3 && call.Args["nextPageToken"] == nil {
			return tooLargeText, nil
		}
		c := `"comment":{"comments":[],"total":0},`
		if call.Args["nextPageToken"] == "T2" {
			return `{"data":{"issues":[` + jiraIssueJSON("PM-3", "2026-11-25T12:00:00.000+0900", "셋", c) + `],"isLast":true}}`, nil
		}
		return `{"data":{"issues":[` + jiraIssueJSON("PM-1", "2026-11-25T10:00:00.000+0900", "하나", c) + `,` +
			jiraIssueJSON("PM-2", "2026-11-25T11:00:00.000+0900", "둘", c) + `],"nextPageToken":"T2"}}`, nil
	}}
	useFake(t, f)
	c, err := NewJira(src(KindJira, map[string]any{"site": "acme.atlassian.net", "cloudId": atlCloud, "projects": []string{"PM"}}))
	if err != nil {
		t.Fatal(err)
	}
	b1, cur1, err := c.Pull(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sizes, []any{30, 15, 7, 3}) || len(b1.Items) != 2 || b1.Done {
		t.Fatalf("sizes=%v items=%d done=%v", sizes, len(b1.Items), b1.Done)
	}
	if !strings.Contains(cur1, `"token":"T2"`) || !strings.Contains(cur1, `"ps":3`) {
		t.Fatalf("cursor = %s", cur1)
	}
	b2, cur2, err := c.Pull(context.Background(), cur1)
	if err != nil || !b2.Done || len(b2.Items) != 1 {
		t.Fatalf("page 2: %v %v %d", err, b2.Done, len(b2.Items))
	}
	if sizes[4] != 3 || !strings.Contains(cur2, `"ps":4`) { // starts at the remembered size, then grows
		t.Fatalf("sizes=%v cursor=%s", sizes, cur2)
	}
}

func TestAtlJiraOneIssueTooLargeGoesLean(t *testing.T) {
	var commentSizes []any
	f := &atlFake{answer: func(call llm.ToolCall) (string, error) {
		switch atlShortTool(call.Tool) {
		case "searchJiraIssuesUsingJql":
			if reflect.DeepEqual(call.Args["fields"], jiraLeanFields) {
				return `{"data":{"issues":[` + jiraIssueJSON("PM-9", "2026-11-25T10:00:00.000+0900", "", "") + `],"isLast":true}}`, nil
			}
			return tooLargeText, nil
		case "getJiraIssue":
			if call.Args["issueIdOrKey"] != "PM-9" || !reflect.DeepEqual(call.Args["fields"], []any{"description"}) {
				t.Errorf("getJiraIssue args = %v", call.Args)
			}
			return tooLargeText, nil
		case "listJiraIssueComments":
			commentSizes = append(commentSizes, call.Args["maxResults"])
			if call.Args["startAt"] == 0 {
				return tooLargeText, nil // the first comment alone is too large
			}
			return `{"data":{"total":2,"isLast":true,"comments":[{"id":"c2","author":{"displayName":"김"},"body":"작은 댓글",` +
				`"created":"2026-11-25T10:30:00.000+0900"}]}}`, nil
		}
		return "", fmt.Errorf("unexpected %s", call.Tool)
	}}
	useFake(t, f)
	c, err := NewJira(src(KindJira, map[string]any{"site": "acme.atlassian.net", "cloudId": atlCloud, "projects": []string{"PM"}}))
	if err != nil {
		t.Fatal(err)
	}
	b, cur, err := c.Pull(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Items) != 2 || !b.Done {
		t.Fatalf("items=%+v done=%v", b.Items, b.Done)
	}
	is := b.Items[0]
	if is.ExternalID != "PM-9" || is.Meta["truncated"] != true || is.Body != "상태: 할 일\n유형: Task\n담당: " {
		t.Fatalf("issue = %+v", is)
	}
	if b.Items[1].ExternalID != "c2" || b.Items[1].Body != "작은 댓글" {
		t.Fatalf("comment = %+v", b.Items[1])
	}
	if !reflect.DeepEqual(commentSizes, []any{100, 50, 25, 12, 6, 3, 1, 1}) {
		t.Fatalf("comment sizes = %v", commentSizes)
	}
	if !strings.Contains(cur, `"ps":1`) {
		t.Fatalf("cursor = %s", cur)
	}
}

func TestAtlJiraLeanIssueGetsDescription(t *testing.T) {
	f := &atlFake{answer: func(call llm.ToolCall) (string, error) {
		switch atlShortTool(call.Tool) {
		case "searchJiraIssuesUsingJql":
			if reflect.DeepEqual(call.Args["fields"], jiraLeanFields) {
				return `{"data":{"issues":[` + jiraIssueJSON("PM-9", "2026-11-25T10:00:00.000+0900", "", "") + `],"isLast":true}}`, nil
			}
			return tooLargeText, nil
		case "getJiraIssue":
			return `{"data":{"key":"PM-9","appliedContentFormat":"html","fields":{"description":"<p>긴 설명</p>"}}}`, nil
		case "listJiraIssueComments":
			return `{"data":{"total":0,"isLast":true,"comments":[]}}`, nil
		}
		return "", fmt.Errorf("unexpected %s", call.Tool)
	}}
	useFake(t, f)
	c, _ := NewJira(src(KindJira, map[string]any{"site": "acme.atlassian.net", "cloudId": atlCloud, "projects": []string{"PM"}}))
	b, _, err := c.Pull(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Items) != 1 || !strings.HasSuffix(b.Items[0].Body, "\n\n긴 설명") || b.Items[0].Meta["truncated"] != nil {
		t.Fatalf("items = %+v", b.Items)
	}
}

func TestAtlConfluenceShrinksSearchAndCutsBody(t *testing.T) {
	var limits []any
	f := &atlFake{answer: func(call llm.ToolCall) (string, error) {
		switch atlShortTool(call.Tool) {
		case "searchConfluence":
			limits = append(limits, call.Args["limit"])
			if call.Args["limit"].(int) > 5 {
				return tooLargeText, nil
			}
			return `{"data":{"results":[{"content":{"id":"1","type":"page","title":"큰 페이지","_links":{"webui":"/spaces/medi/pages/1/x"}},` +
				`"excerpt":"요약 글","resultGlobalContainer":{"displayUrl":"/spaces/medi"},"lastModified":"2026-11-25T06:35:00.000Z"}]}}`, nil
		case "getConfluenceContent":
			if call.Args["detail"] == "full" {
				return tooLargeText, nil
			}
			return `{"data":{"id":"1","title":"큰 페이지","excerpt":"요약 글 전체","spaceId":"9","metadata":{"version":{"number":4}}}}`, nil
		}
		return "", fmt.Errorf("unexpected %s", call.Tool)
	}}
	useFake(t, f)
	c, _ := NewConfluence(src(KindConfluence, map[string]any{"site": "acme.atlassian.net", "cloudId": atlCloud, "spaces": []string{"medi"}}))
	b, cur, err := c.Pull(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(limits, []any{10, 5}) || len(b.Items) != 1 || !b.Done || !strings.Contains(cur, `"ps":5`) {
		t.Fatalf("limits=%v items=%d done=%v cursor=%s", limits, len(b.Items), b.Done, cur)
	}
	d := b.Items[0]
	if d.Meta["truncated"] != true || d.Body != "요약 글 전체" || d.Version != "4" {
		t.Fatalf("doc = %+v", d)
	}
}

func TestAtlBitbucketShrinksAndGoesLean(t *testing.T) {
	var listSizes, commentSizes []any
	f := &atlFake{answer: func(call llm.ToolCall) (string, error) {
		in := call.Args["inputs"].(map[string]any)
		switch call.Args["name"] {
		case "listBitbucketRepoPullRequests":
			listSizes = append(listSizes, in["pagelen"])
			if !reflect.DeepEqual(call.Args["responseFields"], bbLeanPRFields) {
				return tooLargeText, nil
			}
			pr := strings.Replace(bbPRJSON(5, "2026-11-25T01:00:00.000000+00:00", "OPEN", 1, ""), `"description":"설명 5",`, "", 1)
			return `{"data":{"values":[` + pr + `]}}`, nil
		case "getBitbucketRepoPullRequest":
			return `{"data":{"description":"따로 받은 설명"}}`, nil
		case "listBitbucketRepoPullRequestComments":
			commentSizes = append(commentSizes, in["pagelen"])
			if in["pagelen"].(int) > 50 {
				return tooLargeText, nil
			}
			return `{"data":{"values":[{"id":1,"content":{"raw":"댓글"},"created_on":"2026-11-25T01:00:00.000000+00:00"}]}}`, nil
		}
		return "", fmt.Errorf("unexpected %v", call.Args["name"])
	}}
	useFake(t, f)
	c, err := NewBitbucket(bbSource(map[string]any{"repos": []string{"api"}, "site": "https://acme.atlassian.net", "cloudId": atlCloud}))
	if err != nil {
		t.Fatal(err)
	}
	b, cur, err := c.Pull(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(listSizes, []any{30, 15, 7, 3, 1, 1}) || !reflect.DeepEqual(commentSizes, []any{100, 50}) {
		t.Fatalf("list sizes=%v comment sizes=%v", listSizes, commentSizes)
	}
	if len(b.Items) != 2 || !strings.HasSuffix(b.Items[0].Body, "\n따로 받은 설명") || b.Items[0].Meta["truncated"] != nil || !b.Done {
		t.Fatalf("items = %+v", b.Items)
	}
	if !strings.Contains(cur, `"ps":1`) {
		t.Fatalf("cursor = %s", cur)
	}
	for _, c := range []struct{ off, want, got int }{{0, 50, 50}, {100, 50, 50}, {7, 5, 1}, {6, 5, 3}, {10, 0, 1}} {
		if g := bbFit(c.off, c.want); g != c.got {
			t.Errorf("bbFit(%d,%d) = %d, want %d", c.off, c.want, g, c.got)
		}
	}
}

func TestAtlTooLargePersistedOutput(t *testing.T) {
	if !atlTooLargeText("<persisted-output>\nOutput too large (61.8KB). Full output saved to: /x/y.txt") {
		t.Fatal("persisted-output form not recognized")
	}
	if atlTooLargeText(`{"data":{"issues":[]}}`) {
		t.Fatal("normal result taken as too large")
	}
}
