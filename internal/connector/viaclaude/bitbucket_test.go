package viaclaude

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/llm"
)

func bbPRJSON(id int, updated, state string, comments int, merge string) string {
	mc := ""
	if merge != "" {
		mc = `"merge_commit":{"hash":"` + merge + `"},`
	}
	return fmt.Sprintf(`{"id":%d,"title":"PR %d","description":"설명 %d","state":"%s","draft":false,"comment_count":%d,`+
		`"created_on":"2026-11-23T05:57:35.409582+00:00","updated_on":"%s","author":{"display_name":"최수아"},`+
		`"source":{"branch":{"name":"feat/x-%d"}},"destination":{"branch":{"name":"develop"}},%s`+
		`"participants":[{"approved":true,"user":{"display_name":"허태정"}},{"approved":false,"user":{"display_name":"남"}}],`+
		`"links":{"html":{"href":"https://bitbucket.org/acme-team/api/pull-requests/%d"}}}`,
		id, id, id, state, comments, updated, id, mc, id)
}

// bbFake serves repo "api" in two pages (newest first) and repo "web" in one.
func bbFake(t *testing.T) *atlFake {
	return &atlFake{answer: func(call llm.ToolCall) (string, error) {
		switch atlShortTool(call.Tool) {
		case "getAccessibleAtlassianResources":
			return `{"data":{"resources":[{"cloudId":"` + atlCloud + `","url":"https://acme.atlassian.net","products":[{"id":"bitbucket"}]}]}}`, nil
		case "atlassianUserInfo":
			return `{"data":{"accountId":"712020:me"}}`, nil
		case "executeRead":
		default:
			return "", fmt.Errorf("unexpected %s", call.Tool)
		}
		in := call.Args["inputs"].(map[string]any)
		if in["workspaceId"] != "acme-team" || call.Args["cloudId"] != atlCloud {
			t.Errorf("args = %v", call.Args)
		}
		switch call.Args["name"] {
		case "listBitbucketRepoPullRequests":
			q, _ := in["q"].(string)
			switch {
			case in["repoId"] == "web":
				return `{"data":{"values":[` + bbPRJSON(7, "2026-11-25T01:00:00.000000+00:00", "DECLINED", 0, "") + `]}}`, nil
			case strings.Contains(q, "updated_on <= 2026-11-26T05:22:28.724106Z"):
				return `{"data":{"values":[` + bbPRJSON(3466, "2026-11-26T05:22:28.724106+00:00", "MERGED", 0, "c27233619b68") + `,` +
					bbPRJSON(3400, "2026-11-24T00:00:00.000000+00:00", "OPEN", 0, "") + `,` +
					bbPRJSON(3300, "2026-11-21T00:00:00.000000+00:00", "SUPERSEDED", 0, "") + `]}}`, nil
			}
			return `{"data":{"values":[` + bbPRJSON(3392, "2026-11-26T05:23:16.621385+00:00", "OPEN", 2, "") + `,` +
				bbPRJSON(3466, "2026-11-26T05:22:28.724106+00:00", "MERGED", 0, "c27233619b68") +
				`],"next":"https://api.bitbucket.org/!api/2.0/repositories/acme-team/api/pullrequests?page=2"}}`, nil
		case "listBitbucketRepoPullRequestComments":
			if in["prId"] != 3392 {
				t.Errorf("comments of %v", in["prId"])
			}
			return `{"data":{"values":[{"id":907930039,"content":{"raw":"리뷰 결과"},"user":{"display_name":"허태정"},` +
				`"created_on":"2026-11-23T09:10:11.322682+00:00","pending":false},` +
				`{"id":907930046,"content":{"raw":"[minor] 산식"},"user":{"display_name":"허태정"},"created_on":"2026-11-23T09:10:12.104598+00:00",` +
				`"updated_on":"2026-11-23T10:00:00.000000+00:00","inline":{"path":"test/a.spec.ts","to":12},"parent":{"id":907930039},` +
				`"links":{"html":{"href":"https://bitbucket.org/c/2"}}},` +
				`{"id":9,"deleted":true,"content":{"raw":""},"created_on":"2026-11-23T09:10:12.104598+00:00"}]}}`, nil
		}
		return "", fmt.Errorf("unexpected op %v", call.Args["name"])
	}}
}

func bbSource(cfg map[string]any) connector.Source {
	cfg["workspace"] = "acme-team"
	return src(KindBitbucket, cfg)
}

func TestAtlBitbucketPullPagesCursorAndItems(t *testing.T) {
	f := bbFake(t)
	useFake(t, f)
	c, err := connector.New(bbSource(map[string]any{"repos": []string{"api", "web"}, "since": "2026-11-20"}), "ignored")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	b1, cur1, err := c.Pull(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	list := f.calls[1]
	in := list.Args["inputs"].(map[string]any)
	if list.Args["name"] != "listBitbucketRepoPullRequests" || in["repoId"] != "api" || in["page"] != 1 ||
		in["q"] != `updated_on > 2026-11-20T00:00:00Z AND (state = "OPEN" OR state = "MERGED" OR state = "DECLINED" OR state = "SUPERSEDED")` {
		t.Fatalf("list args = %v", list.Args)
	}
	if b1.Done || len(b1.Items) != 4 {
		t.Fatalf("page 1: done=%v items=%d", b1.Done, len(b1.Items))
	}
	pr := b1.Items[0]
	wantMeta := map[string]any{"repo": "api", "id": 3392, "state": "OPEN", "draft": false, "source_branch": "feat/x-3392",
		"destination_branch": "develop", "merge_commit": "", "author": "최수아", "approvers": []string{"허태정"}, "comment_count": 2}
	if pr.Kind != "pr" || pr.ExternalID != "api#3392" || pr.Version != pr.UpdatedAt || !reflect.DeepEqual(pr.Meta, wantMeta) ||
		pr.Body != "state: OPEN\nbranch: feat/x-3392 -> develop\n\n설명 3392" {
		t.Fatalf("pr = %+v", pr)
	}
	cm := b1.Items[2]
	if cm.Kind != "pr_comment" || cm.ExternalID != "api#3392/c907930046" || cm.ParentExternalID != "api#3392" ||
		cm.Meta["parent_comment_id"] != 907930039 || cm.Meta["inline"].(map[string]any)["path"] != "test/a.spec.ts" ||
		cm.UpdatedAt != "2026-11-23T10:00:00.000000+00:00" {
		t.Fatalf("comment = %+v", cm)
	}
	if b1.Items[1].UpdatedAt != "2026-11-23T09:10:11.322682+00:00" { // no updated_on: created_on
		t.Fatalf("comment 1 = %+v", b1.Items[1])
	}
	merged := b1.Items[3]
	if merged.Meta["merge_commit"] != "c27233619b68" || !strings.Contains(merged.Body, "merge_commit: c27233619b68\n") {
		t.Fatalf("merged pr = %+v", merged)
	}

	if cur1 != `{"i":0,"m":"2026-11-26T05:23:16.621385+00:00","b":"2026-11-26T05:22:28.724106+00:00","s":[3466],"n":2}` {
		t.Fatalf("cursor 1 = %s", cur1)
	}
	b2, cur2, err := c.Pull(ctx, cur1)
	if err != nil || b2.Done || len(b2.Items) != 2 || b2.Items[0].ExternalID != "api#3400" {
		t.Fatalf("page 2: %v done=%v items=%d", err, b2.Done, len(b2.Items))
	}
	if cur2 != `{"i":1,"u":{"api":"2026-11-26T05:23:16.621385+00:00"},"n":4}` {
		t.Fatalf("cursor after api = %s", cur2)
	}
	b3, cur3, err := c.Pull(ctx, cur2)
	if err != nil || !b3.Done || len(b3.Items) != 1 || b3.Items[0].ExternalID != "web#7" {
		t.Fatalf("web: %v done=%v items=%+v", err, b3.Done, b3.Items)
	}
	if cur3 != `{"i":2,"u":{"api":"2026-11-26T05:23:16.621385+00:00","web":"2026-11-25T01:00:00.000000+00:00"}}` {
		t.Fatalf("cursor = %s", cur3)
	}
	// a new run restarts at the first repo from its watermark
	if _, _, err := c.Pull(ctx, cur3); err != nil {
		t.Fatal(err)
	}
	var last map[string]any
	for _, call := range f.calls {
		if call.Args["name"] == "listBitbucketRepoPullRequests" {
			last = call.Args["inputs"].(map[string]any)
		}
	}
	if last["repoId"] != "api" || !strings.HasPrefix(last["q"].(string), "updated_on > 2026-11-26T05:23:16.621385Z AND") {
		t.Fatalf("next run = %v", last)
	}
}

func TestAtlBitbucketMaxPrsPerRunContinuesBelow(t *testing.T) {
	f := bbFake(t)
	useFake(t, f)
	c, err := NewBitbucket(bbSource(map[string]any{"repos": []string{"api"}, "since": "2026-11-20", "maxPrsPerRun": 2,
		"site": "https://acme.atlassian.net", "cloudId": atlCloud}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	b1, cur1, err := c.Pull(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if !b1.Done || cur1 != `{"i":0,"m":"2026-11-26T05:23:16.621385+00:00","b":"2026-11-26T05:22:28.724106+00:00","s":[3466]}` {
		t.Fatalf("run 1: done=%v cursor=%s", b1.Done, cur1)
	}
	b2, cur2, err := c.Pull(ctx, cur1)
	if err != nil {
		t.Fatal(err)
	}
	q := f.calls[len(f.calls)-1].Args["inputs"].(map[string]any)["q"].(string)
	if !strings.Contains(q, "updated_on > 2026-11-20T00:00:00Z AND updated_on <= 2026-11-26T05:22:28.724106Z AND") {
		t.Fatalf("q = %s", q)
	}
	if !b2.Done || len(b2.Items) != 2 || cur2 != `{"i":1,"u":{"api":"2026-11-26T05:23:16.621385+00:00"}}` {
		t.Fatalf("run 2: done=%v items=%d cursor=%s", b2.Done, len(b2.Items), cur2)
	}
}

func TestAtlBitbucketRejectsBadConfigAndOps(t *testing.T) {
	useFake(t, bbFake(t))
	bad := []connector.Source{
		src(KindBitbucket, map[string]any{"workspace": "acme-team/../x", "repos": []string{"api"}}),
		src(KindBitbucket, map[string]any{"workspace": "", "repos": []string{"api"}}),
		bbSource(map[string]any{"repos": []string{`api" OR`}}),
		bbSource(map[string]any{"repos": []string{"a b"}}),
		bbSource(map[string]any{"repos": []string{}}),
		bbSource(map[string]any{"repos": []string{"api"}, "since": "2026-11-20 OR state"}),
	}
	for _, s := range bad {
		if _, err := connector.New(s, ""); err == nil {
			t.Errorf("accepted %s", s.Config)
		}
	}
	f := &atlFake{answer: func(llm.ToolCall) (string, error) { return "{}", nil }}
	for _, op := range []string{"mergeBitbucketRepoPullRequest", "addBitbucketRepoPullRequestComment", "", "listJiraProjects"} {
		var out any
		err := atlCallJSON(context.Background(), f, toolExecuteRead, map[string]any{"name": op, "inputs": map[string]any{}}, &out)
		if err == nil {
			t.Errorf("executeRead %q allowed", op)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("caller reached: %v", f.calls)
	}
	for _, tool := range []string{"mcp__plugin_atlassian_atlassian__executeWrite", "mcp__plugin_atlassian_atlassian__executeDestructive"} {
		if ReadOnlyTools[tool] {
			t.Errorf("%s is on the read-only list", tool)
		}
	}
}

func TestAtlBitbucketTestScope(t *testing.T) {
	useFake(t, bbFake(t))
	c, err := connector.New(bbSource(map[string]any{"repos": []string{"api", "web"}}), "")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := c.Test(context.Background())
	if err != nil || sc.Account != "712020:me" || sc.Items != 2 || len(sc.Warnings) != 0 {
		t.Fatalf("scope = %+v, %v", sc, err)
	}
}

// TestAtlBitbucketSmokeReal reads the 3 most recently updated PRs of one real
// repository. ATLAS_VIACLAUDE_SMOKE=1 only.
func TestAtlBitbucketSmokeReal(t *testing.T) {
	if os.Getenv("ATLAS_VIACLAUDE_SMOKE") != "1" {
		t.Skip("ATLAS_VIACLAUDE_SMOKE=1 to run")
	}
	c, err := NewBitbucket(bbSource(map[string]any{"repos": []string{"acme-shop-backend"}, "maxPrsPerRun": 3,
		"since": time.Now().AddDate(0, 0, -7).Format("2006-01-02")}))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	b, cur, err := c.Pull(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	prs, comments := 0, 0
	for _, it := range b.Items {
		switch it.Kind {
		case "pr":
			prs++
			if !strings.Contains(it.ExternalID, "#") || it.Meta["state"] == "" || it.UpdatedAt == "" {
				t.Errorf("bad pr item %+v", it)
			}
		case "pr_comment":
			comments++
		}
	}
	t.Logf("[실측] bitbucket-claude: pr %d, pr_comment %d, done=%v, %s, cursor=%s",
		prs, comments, b.Done, time.Since(start).Round(time.Second), cur)
	if prs != 3 {
		t.Fatalf("want 3 PRs, got %d", prs)
	}
}
