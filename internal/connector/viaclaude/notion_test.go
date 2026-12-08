package viaclaude

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
)

const (
	idRoot  = "61ad9ea5-f0e8-495b-9429-1d949892d942"
	idChild = "11111111-2222-3333-4444-555555555555"
	idHit   = "32ccd8df-bf5f-804a-b9d0-d732051bf86a"
	idDB    = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
)

func fetchJSON(id, title, edited, ancestors, props, content string) string {
	h := strings.ReplaceAll(id, "-", "")
	text := "Here is the result of \"fetch\" for the Page with URL https://app.notion.com/p/" + h + " as of " + edited + ":\n" +
		`<page url="https://app.notion.com/p/` + h + `" icon="x">` + "\n<ancestor-path>" + ancestors + "</ancestor-path>\n<properties>\n" + props +
		"\n</properties>\n<iconMetadata>{\"url\":\"https://s3.example.com/a.png?X-Amz-Signature=secret\"}</iconMetadata>\n<content>\n" + content + "\n</content>\n</page>"
	b, _ := json.Marshal(map[string]any{
		"metadata": map[string]string{"type": "page"}, "title": title, "url": "https://app.notion.com/p/" + h + "?pvs=204",
		"text": text, "page_last_edited_at": edited,
	})
	return string(b)
}

type notionFixture struct {
	rootEdited string
	hitStamp   string
	hitEdited  string // default 2026-03-23T05:47:10.000Z
}

func (fx *notionFixture) caller() *fakeCaller {
	return &fakeCaller{reply: map[string]func(map[string]any) (string, error){
		toolNotionSearch: func(map[string]any) (string, error) {
			b, _ := json.Marshal(map[string]any{"type": "workspace_search", "results": []map[string]any{
				{"id": idHit, "title": "검색 결과", "type": "page", "timestamp": fx.hitStamp},
				{"id": idDB, "title": "DB", "type": "database", "timestamp": fx.hitStamp},
			}})
			return string(b), nil
		},
		toolNotionFetch: func(a map[string]any) (string, error) {
			switch a["id"] {
			case idRoot:
				return fetchJSON(idRoot, "루트 문서 ", fx.rootEdited, "", `{"title":"루트 문서"}`,
					"# 개요\n본문 ![img](https://s3.example.com/f.png?X-Amz-Algorithm=A&X-Amz-Signature=secret)\n"+
						`<page url="https://app.notion.com/p/`+strings.ReplaceAll(idChild, "-", "")+`">하위 문서</page>`+"\n"+
						`<mention-page url="https://app.notion.com/p/`+strings.ReplaceAll(idRoot, "-", "")+`"/>`), nil
			case idChild:
				return fetchJSON(idChild, "하위 문서", "2026-11-20T01:02:03.000Z",
					"\n"+`<parent-page url="https://app.notion.com/p/`+strings.ReplaceAll(idRoot, "-", "")+`" title="루트 문서"/>`+"\n",
					`{"title":"하위 문서"}`, "하위 본문"), nil
			case idHit:
				return fetchJSON(idHit, "검색 결과", slackFirst(fx.hitEdited, "2026-03-23T05:47:10.000Z"),
					"\n"+`<parent-database url="https://app.notion.com/p/`+strings.ReplaceAll(idDB, "-", "")+`" title="DB"/>`+"\n",
					`{"title":"검색 결과","상태":"진행 중","담당":["가람"]}`, "행 본문"), nil
			}
			return "", context.DeadlineExceeded
		},
		toolNotionGetSelf: func(map[string]any) (string, error) {
			return `{"workspace":{"id":"w","name":"팀 노션"},"user":{"type":"person","id":"u","name":"가람"}}`, nil
		},
	}}
}

func pullAll(t *testing.T, c connector.Connector, cursor string) ([]connector.Item, string) {
	t.Helper()
	var items []connector.Item
	for i := 0; i < 20; i++ {
		b, next, err := c.Pull(context.Background(), cursor)
		if err != nil {
			t.Fatal(err)
		}
		items, cursor = append(items, b.Items...), next
		if b.Done {
			return items, cursor
		}
	}
	t.Fatal("pull never finished")
	return nil, ""
}

func TestNotionConfig(t *testing.T) {
	useFake(t, &fakeCaller{})
	for _, cfg := range []string{`{}`, `{"queries":["  "]}`, `{"pages":["not-an-id"]}`, `{"pages":["` + idRoot + `"],"depth":9}`} {
		if _, err := connector.New(connector.Source{Kind: KindNotion, Config: json.RawMessage(cfg)}, ""); err == nil {
			t.Errorf("config %s: want error", cfg)
		}
	}
	id, err := notionID("https://www.notion.so/My-Page-61ad9ea5f0e8495b94291d949892d942?pvs=4")
	if err != nil || id != idRoot {
		t.Fatalf("notionID = %q %v", id, err)
	}
}

func fixClock(t *testing.T, at string) {
	t.Helper()
	now, err := time.Parse(time.RFC3339, at)
	if err != nil {
		t.Fatal(err)
	}
	old := notionNow
	notionNow = func() time.Time { return now }
	t.Cleanup(func() { notionNow = old })
}

func TestNotionPull(t *testing.T) {
	fixClock(t, "2026-11-26T08:00:00Z")
	fx := &notionFixture{rootEdited: "2026-11-25T10:00:00.000Z", hitStamp: "2026-03-23T05:47:00.000Z"}
	f := fx.caller()
	useFake(t, f)
	c, err := connector.New(connector.Source{Kind: KindNotion, Config: json.RawMessage(`{"pages":["https://app.notion.com/p/61ad9ea5f0e8495b94291d949892d942"],"queries":["개발"]}`)}, "")
	if err != nil {
		t.Fatal(err)
	}
	items, cursor := pullAll(t, c, "")
	byID := map[string]connector.Item{}
	for _, it := range items {
		if it.Kind != "doc" {
			t.Fatalf("kind %q", it.Kind)
		}
		byID[it.ExternalID] = it
	}
	if len(items) != 3 {
		t.Fatalf("items = %d: %+v", len(items), items)
	}
	root := byID[idRoot]
	if root.Title != "루트 문서" || root.URL != "https://app.notion.com/p/61ad9ea5f0e8495b94291d949892d942" || root.Version != fx.rootEdited ||
		root.ParentExternalID != "" || strings.Contains(root.Body, "X-Amz") || strings.Contains(root.Body, "iconMetadata") || !strings.HasPrefix(root.Body, "# 개요") {
		t.Fatalf("root = %+v", root)
	}
	if child := byID[idChild]; child.ParentExternalID != idRoot || child.Meta["parentType"] != "page_id" || child.Body != "하위 본문" {
		t.Fatalf("child = %+v", child)
	}
	hit := byID[idHit]
	if hit.ParentExternalID != idDB || hit.Meta["databaseRow"] != true || !strings.HasPrefix(hit.Body, "---\n담당: [\"가람\"]\n상태: 진행 중\n---\n\n행 본문") {
		t.Fatalf("hit = %+v", hit)
	}
	if n := f.count(toolNotionFetch); n != 3 {
		t.Fatalf("fetches = %d (the self-mention must not be fetched again)", n)
	}

	// Next run: nothing changed. The search hit is skipped by its stamp; the
	// configured page and its child are fetched but yield no items.
	f.calls = nil
	items, cursor = pullAll(t, c, cursor)
	if len(items) != 0 || f.count(toolNotionFetch) != 2 {
		t.Fatalf("unchanged run: items=%d fetches=%d", len(items), f.count(toolNotionFetch))
	}

	// The root and the hit change.
	fx.rootEdited, fx.hitStamp = "2026-11-26T09:00:00.000Z", "2026-11-26T09:00:00.000Z"
	f.calls = nil
	items, _ = pullAll(t, c, cursor)
	if len(items) != 1 || items[0].ExternalID != idRoot || f.count(toolNotionFetch) != 3 {
		t.Fatalf("changed run: items=%+v fetches=%d", items, f.count(toolNotionFetch))
	}
}

func TestUnchangedSince(t *testing.T) {
	for _, c := range []struct {
		seen, fetched, hit string
		want               bool
	}{
		{"", "", "2026-11-26T10:00:00Z", false},
		{"2026-11-26T10:00:10Z", "2026-11-26T10:00:30Z", "2026-11-26T10:00:00Z", false}, // same minute as our fetch
		{"2026-11-26T10:00:10Z", "2026-11-26T10:01:05Z", "2026-11-26T10:00:00Z", true},
		{"2026-11-26T10:00:10Z", "2026-11-26T10:01:05Z", "2026-11-26T10:01:00Z", false},
		{"2026-11-26T10:00:10Z", "", "2026-11-26T10:00:00Z", true}, // old cursor: edit minute
		{"2026-11-26T10:00:10Z", "", "2026-11-26T10:01:00Z", false},
	} {
		if got := unchangedSince(c.seen, c.fetched, c.hit); got != c.want {
			t.Errorf("unchangedSince(%q, %q, %q) = %v", c.seen, c.fetched, c.hit, got)
		}
	}
}

// An edit made in the same minute as our fetch keeps the search stamp of
// that minute; the next run must still fetch the page again.
func TestNotionSameMinuteEdit(t *testing.T) {
	fixClock(t, "2026-11-26T10:00:30Z")
	fx := &notionFixture{hitStamp: "2026-11-26T10:00:00.000Z", hitEdited: "2026-11-26T10:00:10.000Z"}
	f := fx.caller()
	useFake(t, f)
	c, _ := connector.New(connector.Source{Kind: KindNotion, Config: json.RawMessage(`{"queries":["개발"]}`)}, "")
	items, cursor := pullAll(t, c, "")
	if len(items) != 1 {
		t.Fatalf("first run: %+v", items)
	}

	fx.hitEdited = "2026-11-26T10:00:50.000Z" // edited after our fetch, same minute
	fixClock(t, "2026-11-26T10:05:00Z")
	items, cursor = pullAll(t, c, cursor)
	if len(items) != 1 || items[0].Version != fx.hitEdited {
		t.Fatalf("same-minute edit missed: %+v", items)
	}

	f.calls = nil // now our fetch (10:05) is after the stamp's minute
	items, _ = pullAll(t, c, cursor)
	if len(items) != 0 || f.count(toolNotionFetch) != 0 {
		t.Fatalf("settled page fetched again: items=%d fetches=%d", len(items), f.count(toolNotionFetch))
	}
}

func TestNotionCapResumes(t *testing.T) {
	fx := &notionFixture{rootEdited: "2026-11-25T10:00:00.000Z", hitStamp: "2026-03-23T05:47:00.000Z"}
	useFake(t, fx.caller())
	c, _ := connector.New(connector.Source{Kind: KindNotion, Config: json.RawMessage(`{"pages":["` + idRoot + `"],"queries":["개발"],"maxPagesPerRun":1}`)}, "")
	b, cursor, err := c.Pull(context.Background(), "")
	if err != nil || !b.Done || len(b.Items) != 1 {
		t.Fatalf("first: %+v %v", b, err)
	}
	b, _, err = c.Pull(context.Background(), cursor)
	if err != nil || len(b.Items) != 1 || b.Items[0].ExternalID != idHit {
		t.Fatalf("resume: %+v %v", b.Items, err)
	}
}

func TestNotionTest(t *testing.T) {
	useFake(t, (&notionFixture{}).caller())
	c, _ := connector.New(connector.Source{Kind: KindNotion, Config: json.RawMessage(`{"queries":["개발"]}`)}, "")
	sc, err := c.Test(context.Background())
	if err != nil || sc.Account != "팀 노션 / 가람" {
		t.Fatalf("scope=%+v err=%v", sc, err)
	}
}

// TestNotionSmoke searches one query through Claude and fetches up to 2 pages
// (ATLAS_VIACLAUDE_SMOKE=1).
func TestNotionSmoke(t *testing.T) {
	if os.Getenv("ATLAS_VIACLAUDE_SMOKE") != "1" {
		t.Skip("set ATLAS_VIACLAUDE_SMOKE=1")
	}
	q := os.Getenv("ATLAS_VIACLAUDE_NOTION_QUERY")
	if q == "" {
		q = "개발"
	}
	cfg, _ := json.Marshal(map[string]any{"queries": []string{q}, "maxPagesPerRun": 2})
	c, err := connector.New(connector.Source{Kind: KindNotion, Config: cfg}, "")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	items, _ := pullAll(t, c, "")
	for _, it := range items {
		t.Logf("notion-claude: %s %q body=%d runes", it.ExternalID, it.Title, len([]rune(it.Body)))
	}
	t.Logf("notion-claude: %d pages, %s", len(items), time.Since(start).Round(time.Second))
	if len(items) == 0 {
		t.Fatal("no items")
	}
}
