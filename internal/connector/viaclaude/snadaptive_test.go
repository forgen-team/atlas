package viaclaude

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/llm"
)

func tooLargeErr() error {
	return fmt.Errorf("%w: <persisted-output> Output too large (61.8KB)", llm.ErrToolOutputTooLarge)
}

func TestSlackShrinksPageAndGrowsBack(t *testing.T) {
	f := slackFake()
	page := f.reply[toolSlackReadChannel]
	f.reply[toolSlackReadChannel] = func(a map[string]any) (string, error) {
		if a["limit"].(int) > 25 {
			return "", tooLargeErr()
		}
		return page(a)
	}
	useFake(t, f)
	c, _ := connector.New(connector.Source{Kind: KindSlack, Config: json.RawMessage(`{"channels":["C0DEV0001"]}`)}, "")
	b, cursor, err := c.Pull(context.Background(), "")
	if err != nil || len(b.Items) == 0 {
		t.Fatalf("items=%d err=%v", len(b.Items), err)
	}
	var limits []int
	for _, call := range f.calls {
		if call.Tool == toolSlackReadChannel {
			limits = append(limits, call.Args["limit"].(int))
			if call.Args["cursor"] != nil {
				t.Fatalf("retry moved the cursor: %+v", call.Args)
			}
		}
	}
	if fmt.Sprint(limits) != "[100 50 25]" {
		t.Fatalf("limits = %v", limits)
	}
	var st slackState
	_ = json.Unmarshal([]byte(cursor), &st)
	if st.PS != 37 { // 25 went through: grow by half
		t.Fatalf("remembered size = %d", st.PS)
	}

	f.calls = nil
	if _, _, err := c.Pull(context.Background(), cursor); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[0].Args["limit"]; got != 37 || f.calls[0].Args["cursor"] != "p2" {
		t.Fatalf("next page asked with %+v", f.calls[0].Args)
	}
}

func TestSlackTooLargeNoticeInResultText(t *testing.T) {
	f := slackFake()
	page := f.reply[toolSlackReadChannel]
	f.reply[toolSlackReadChannel] = func(a map[string]any) (string, error) {
		if a["limit"].(int) > 50 {
			return "<persisted-output>\nOutput too large (61.8KB). Full output saved to: /tmp/x.txt", nil
		}
		return page(a)
	}
	useFake(t, f)
	c, _ := connector.New(connector.Source{Kind: KindSlack, Config: json.RawMessage(`{"channels":["C0DEV0001"]}`)}, "")
	if b, _, err := c.Pull(context.Background(), ""); err != nil || len(b.Items) == 0 {
		t.Fatalf("items=%d err=%v", len(b.Items), err)
	}
}

func TestSlackThreadTooLargeMarksParent(t *testing.T) {
	f := slackFake()
	f.reply[toolSlackReadThread] = func(map[string]any) (string, error) { return "", tooLargeErr() }
	useFake(t, f)
	c, _ := connector.New(connector.Source{Kind: KindSlack, Config: json.RawMessage(`{"channels":["C0DEV0001"]}`)}, "")
	b, cursor, err := c.Pull(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	var parent connector.Item
	for _, it := range b.Items {
		if it.ExternalID == "C0DEV0001:1795525051.430699" {
			parent = it
		}
		if it.ParentExternalID != "" {
			t.Fatalf("unexpected reply %+v", it)
		}
	}
	if parent.Meta["truncated"] != true {
		t.Fatalf("parent = %+v", parent)
	}
	last := f.calls[len(f.calls)-1]
	if last.Tool != toolSlackReadThread || last.Args["limit"] != 1 || last.Args["response_format"] != "concise" {
		t.Fatalf("last try = %+v", last)
	}
	var st slackState
	_ = json.Unmarshal([]byte(cursor), &st)
	if st.Threads["C0DEV0001:1795525051.430699"] != 2 || st.TPS != 1 {
		t.Fatalf("state = %+v tps=%d", st.Threads, st.TPS)
	}
}

func TestNotionSearchShrinksAndFetchStandsIn(t *testing.T) {
	fixClock(t, "2026-11-26T08:00:00Z")
	fx := &notionFixture{hitStamp: "2026-03-23T05:47:00.000Z"}
	f := fx.caller()
	f.reply[toolNotionSearch] = func(a map[string]any) (string, error) {
		if a["page_size"].(int) > 6 {
			return "", tooLargeErr()
		}
		b, _ := json.Marshal(map[string]any{"type": "workspace_search", "results": []map[string]any{
			{"id": idHit, "title": "큰 문서 ", "type": "page", "timestamp": fx.hitStamp, "url": "https://app.notion.com/p/32ccd8dfbf5f804ab9d0d732051bf86a?pvs=204", "highlight": "**개발** 발췌"},
		}})
		return string(b), nil
	}
	f.reply[toolNotionFetch] = func(map[string]any) (string, error) { return "", tooLargeErr() }
	useFake(t, f)
	c, _ := connector.New(connector.Source{Kind: KindNotion, Config: json.RawMessage(`{"queries":["개발"]}`)}, "")
	items, cursor := pullAll(t, c, "")
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	it := items[0]
	if it.ExternalID != idHit || it.Title != "큰 문서" || it.Body != notionTooLargeBody+"\n\n**개발** 발췌" || it.Meta["skipped_reason"] != "too_large" || it.Meta["truncated"] != true ||
		it.URL != "https://app.notion.com/p/32ccd8dfbf5f804ab9d0d732051bf86a" || it.Version != fx.hitStamp {
		t.Fatalf("stand-in = %+v", it)
	}
	var sizes []any
	for _, call := range f.calls {
		if call.Tool == toolNotionSearch {
			sizes = append(sizes, call.Args["page_size"])
		}
	}
	if fmt.Sprint(sizes) != "[25 12 6]" {
		t.Fatalf("page sizes = %v", sizes)
	}
	var st notionState
	_ = json.Unmarshal([]byte(cursor), &st)
	if st.SPS != 9 {
		t.Fatalf("remembered page_size = %d", st.SPS)
	}

	// Unedited: the next run neither fetches nor re-emits it.
	f.calls = nil
	items, _ = pullAll(t, c, cursor)
	if len(items) != 0 || f.count(toolNotionFetch) != 0 || f.calls[0].Args["page_size"] != 9 {
		t.Fatalf("second run: items=%d calls=%+v", len(items), f.calls)
	}
}

func TestNotionSearchTooLargeAtOneSkipsQuery(t *testing.T) {
	f := (&notionFixture{}).caller()
	f.reply[toolNotionSearch] = func(map[string]any) (string, error) { return "", tooLargeErr() }
	useFake(t, f)
	c, _ := connector.New(connector.Source{Kind: KindNotion, Config: json.RawMessage(`{"pages":["` + idChild + `"],"queries":["개발"]}`)}, "")
	items, cursor := pullAll(t, c, "")
	if len(items) != 1 || items[0].ExternalID != idChild {
		t.Fatalf("items = %+v", items)
	}
	var st notionState
	_ = json.Unmarshal([]byte(cursor), &st)
	if len(st.Skipped) != 1 || st.Skipped[0] != "개발" {
		t.Fatalf("skipped = %v", st.Skipped)
	}
}

// A configured page (no search hit behind it) that is too large still
// leaves an item, so the gap is visible.
func TestNotionConfiguredPageTooLargeLeavesItem(t *testing.T) {
	f := (&notionFixture{}).caller()
	f.reply[toolNotionFetch] = func(map[string]any) (string, error) { return "", tooLargeErr() }
	useFake(t, f)
	c, _ := connector.New(connector.Source{Kind: KindNotion, Config: json.RawMessage(`{"pages":["` + idRoot + `"]}`)}, "")
	items, _ := pullAll(t, c, "")
	if len(items) != 1 {
		t.Fatalf("items = %+v", items)
	}
	it := items[0]
	if it.ExternalID != idRoot || it.Body != notionTooLargeBody || it.Meta["truncated"] != true || it.Meta["skipped_reason"] != "too_large" ||
		it.URL != "https://app.notion.com/p/61ad9ea5f0e8495b94291d949892d942" {
		t.Fatalf("item = %+v", it)
	}
}
