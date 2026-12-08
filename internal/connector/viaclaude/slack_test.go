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

// fakeCaller answers by tool name with a function of the arguments.
type fakeCaller struct {
	mu    sync.Mutex
	calls []llm.ToolCall
	reply map[string]func(args map[string]any) (string, error)
}

func (f *fakeCaller) Call(_ context.Context, c llm.ToolCall) ([]string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	r, ok := f.reply[c.Tool]
	if !ok {
		return nil, fmt.Errorf("fake: no reply for %s", c.Tool)
	}
	s, err := r(c.Args)
	return []string{s}, err
}

func (f *fakeCaller) count(tool string) int {
	n := 0
	for _, c := range f.calls {
		if c.Tool == tool {
			n++
		}
	}
	return n
}

// wrap mimics the connector: a JSON object with markdown string fields.
func wrap(messages, pagination string) string {
	b, _ := json.Marshal(map[string]string{"messages": messages, "pagination_info": pagination})
	return string(b)
}

const chanPage1 = `Channel: #dev-talk (C0DEV0001)

=== Message from 김가람 - FE <garam@example.com> (U0AAA0001) at 2026-11-25 20:51:10 KST ===
Message TS: 1795607470.349469
> 발표 자료가 올라왔습니다.
> <@U0BBB0002|이나래 - BE> 확인 부탁해요 <https://ex.slack.com/archives/C0DEV0001/p1|링크>
> Reactions: +1 (8), pepe_clap (1)
> Files: deck.pdf (ID: F0001, application/pdf, 19.2 MB)
알 수 없는 줄

=== Message from 이나래 - BE <narae@example.com> (U0BBB0002) at 2026-11-24 21:57:31 KST ===
Message TS: 1795525051.430699
> <!subteam^S0TEAM|@devs> 지도 API 가 종료되었습니다.
>
> 대응 필요합니다!
> Thread: 2 replies (latest: 2026-11-24 22:59:30 KST)`

const chanPage2 = `Channel: #dev-talk (C0DEV0001)

=== Message from 봇 at 2026-11-23 16:00:37 KST ===
Message TS: 1795417237.400619
> 배포 완료`

const threadPage = `=== THREAD PARENT MESSAGE ===
From: 이나래 - BE <narae@example.com> (U0BBB0002)
Time: 2026-11-24 21:57:31 KST
Message TS: 1795525051.430699
> 지도 API 가 종료되었습니다.

=== THREAD REPLIES (2 total) ===

--- Reply 1 of 2 ---
From: 김가람 - FE <garam@example.com> (U0AAA0001)
Time: 2026-11-24 22:03:53 KST
Message TS: 1795525433.202519
> 저희 팀은 영향 없습니다
> Reactions: joy (1)

--- Reply 2 of 2 ---
From: 박다솜 <dasom@example.com> (U0CCC0003)
Time: 2026-11-24 22:59:30 KST
Message TS: 1795528770.930199
> 확인했습니다`

func TestParseSlackChannel(t *testing.T) {
	pg := parseSlack([]string{wrap(chanPage1, "There are more messages available. To view the next page, use cursor: `bmV4dA==`\n")})
	if pg.ChannelName != "dev-talk" || pg.NextCursor != "bmV4dA==" || len(pg.Messages) != 2 {
		t.Fatalf("page = %+v", pg)
	}
	m := pg.Messages[0]
	if m.TS != "1795607470.349469" || m.Author != "김가람 - FE" || m.AuthorID != "U0AAA0001" {
		t.Fatalf("msg0 = %+v", m)
	}
	if strings.Contains(m.Body, "Reactions") || !strings.Contains(m.Body, "Files: deck.pdf") || !strings.Contains(m.Body, "알 수 없는 줄") {
		t.Fatalf("body0 = %q", m.Body)
	}
	if m.Reactions == "" || len(m.Files) != 1 {
		t.Fatalf("meta0 = %+v", m)
	}
	if pg.Messages[1].ReplyCount != 2 || strings.Contains(pg.Messages[1].Body, "Thread:") {
		t.Fatalf("msg1 = %+v", pg.Messages[1])
	}
	if !strings.Contains(pg.Messages[1].Body, "\n\n대응 필요합니다!") {
		t.Fatalf("blank quoted line lost: %q", pg.Messages[1].Body)
	}

	last := parseSlack([]string{wrap(chanPage2, "There are no more messages available.\n")})
	if last.NextCursor != "" || len(last.Messages) != 1 || last.Messages[0].Author != "봇" {
		t.Fatalf("last page = %+v", last)
	}
	plain := parseSlack([]string{chanPage2}) // not JSON-wrapped
	if len(plain.Messages) != 1 {
		t.Fatalf("plain = %+v", plain)
	}
}

func TestParseSlackThread(t *testing.T) {
	pg := parseSlack([]string{wrap(threadPage, "There are more messages in this thread. To view the next page, use cursor: `dGhy`\n")})
	if len(pg.Messages) != 3 || pg.NextCursor != "dGhy" {
		t.Fatalf("thread = %+v", pg)
	}
	if pg.Messages[0].ThreadReply || !pg.Messages[1].ThreadReply || pg.Messages[2].Author != "박다솜" {
		t.Fatalf("thread msgs = %+v", pg.Messages)
	}
}

func TestSlackReadable(t *testing.T) {
	got := slackReadable("<@U1|홍길동> <@U2> <#C1|general> <!here> <!subteam^S1> <https://a.b|라벨> <https://c.d> <mailto:x@y.z|x@y.z> a &amp; b")
	want := "@홍길동 @U2 #general @here @subteam [라벨](https://a.b) https://c.d [x@y.z](mailto:x@y.z) a & b"
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestSlackConfig(t *testing.T) {
	useFake(t, &fakeCaller{})
	for _, cfg := range []string{`{}`, `{"channels":["general"]}`, `{"channels":["C0DEV0001"],"since":"yesterday"}`, `{"channels":["C0DEV0001"],"workspaceUrl":"http://x"}`} {
		if _, err := connector.New(connector.Source{Kind: KindSlack, Config: json.RawMessage(cfg)}, ""); err == nil {
			t.Errorf("config %s: want error", cfg)
		}
	}
	if _, err := connector.New(connector.Source{Kind: KindSlack, Config: json.RawMessage(`{"channels":["C0DEV0001"],"since":"2026-11-20","maxMessagesPerRun":20}`)}, ""); err != nil {
		t.Fatal(err)
	}
}

func TestCallRefusesWriteTools(t *testing.T) {
	f := &fakeCaller{reply: map[string]func(map[string]any) (string, error){
		"mcp__claude_ai_Slack__slack_send_message": func(map[string]any) (string, error) { return "sent", nil },
	}}
	for _, tool := range []string{"mcp__claude_ai_Slack__slack_send_message", "mcp__claude_ai_Notion__notion-update-page"} {
		if _, err := call(context.Background(), f, tool, nil); err == nil {
			t.Errorf("%s: want refusal", tool)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("caller reached: %+v", f.calls)
	}
}

func slackFake() *fakeCaller {
	return &fakeCaller{reply: map[string]func(map[string]any) (string, error){
		toolSlackReadChannel: func(a map[string]any) (string, error) {
			if a["cursor"] == "p2" {
				return wrap(chanPage2, "There are no more messages available.\n"), nil
			}
			return wrap(chanPage1, "There are more messages available. To view the next page, use cursor: `p2`\n"), nil
		},
		toolSlackReadThread: func(map[string]any) (string, error) {
			return wrap(threadPage, "There are no more messages in this thread.\n"), nil
		},
	}}
}

func TestSlackPull(t *testing.T) {
	f := slackFake()
	useFake(t, f)
	c, err := connector.New(connector.Source{Kind: KindSlack, Config: json.RawMessage(`{"channels":["C0DEV0001"],"since":"2026-11-01"}`)}, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var items []connector.Item
	cursor := ""
	for i := 0; ; i++ {
		b, next, err := c.Pull(ctx, cursor)
		if err != nil {
			t.Fatal(err)
		}
		items, cursor = append(items, b.Items...), next
		if b.Done {
			break
		}
		if i > 5 {
			t.Fatal("pull never finished")
		}
	}
	if len(items) != 5 { // 3 messages + 2 replies
		t.Fatalf("items = %d: %+v", len(items), items)
	}
	byID := map[string]connector.Item{}
	for _, it := range items {
		if it.Kind != "slack_msg" {
			t.Fatalf("kind %q", it.Kind)
		}
		byID[it.ExternalID] = it
	}
	root := byID["C0DEV0001:1795607470.349469"]
	if root.URL != "https://ex.slack.com/archives/C0DEV0001/p1795607470349469" || root.Author != "김가람 - FE" ||
		root.Meta["channelName"] != "dev-talk" || root.CreatedAt != "2026-11-25T11:51:10Z" || !strings.Contains(root.Body, "@이나래 - BE 확인 부탁해요 [링크](") {
		t.Fatalf("root = %+v", root)
	}
	reply := byID["C0DEV0001:1795528770.930199"]
	if reply.ParentExternalID != "C0DEV0001:1795525051.430699" || !strings.HasSuffix(reply.URL, "?thread_ts=1795525051.430699&cid=C0DEV0001") {
		t.Fatalf("reply = %+v", reply)
	}
	if _, ok := byID["C0DEV0001:1795525051.430699"]; !ok {
		t.Fatal("thread parent missing")
	}
	if f.count(toolSlackReadThread) != 1 {
		t.Fatalf("thread reads = %d", f.count(toolSlackReadThread))
	}
	if f.calls[0].Args["oldest"] != slackMicroTs(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).UnixMicro()) {
		t.Fatalf("first oldest = %v", f.calls[0].Args["oldest"])
	}

	var st slackState
	if err := json.Unmarshal([]byte(cursor), &st); err != nil {
		t.Fatal(err)
	}
	if cs := st.Ch["C0DEV0001"]; cs.Last != "1795607470.349469" || cs.Cursor != "" || st.Threads["C0DEV0001:1795525051.430699"] != 2 {
		t.Fatalf("state = %+v %+v", cs, st.Threads)
	}

	// The next run re-reads the lookback window but not the unchanged thread.
	if _, _, err := c.Pull(ctx, cursor); err != nil {
		t.Fatal(err)
	}
	if f.count(toolSlackReadThread) != 1 {
		t.Fatalf("unchanged thread read again")
	}
	want := slackMicroTs(mustMicro(t, "1795607470.349469") - 7*24*int64(time.Hour/time.Microsecond))
	if got := f.calls[len(f.calls)-1].Args["oldest"]; got != want {
		t.Fatalf("second oldest = %v, want %v", got, want)
	}
}

func TestSlackPullStopsAtCap(t *testing.T) {
	useFake(t, slackFake())
	c, err := connector.New(connector.Source{Kind: KindSlack, Config: json.RawMessage(`{"channels":["C0DEV0001"],"maxMessagesPerRun":2}`)}, "")
	if err != nil {
		t.Fatal(err)
	}
	b, cursor, err := c.Pull(context.Background(), "")
	if err != nil || !b.Done {
		t.Fatalf("done=%v err=%v", b.Done, err)
	}
	var st slackState
	_ = json.Unmarshal([]byte(cursor), &st)
	if st.Ch["C0DEV0001"].Cursor != "p2" {
		t.Fatalf("scan position lost: %+v", st.Ch["C0DEV0001"])
	}
}

func TestSlackTest(t *testing.T) {
	f := slackFake()
	f.reply[toolSlackReadChannel] = func(a map[string]any) (string, error) {
		if a["channel_id"] == "C0GONE001" {
			return "", fmt.Errorf("tool error: channel_not_found")
		}
		return wrap(chanPage2, ""), nil
	}
	useFake(t, f)
	c, _ := connector.New(connector.Source{Kind: KindSlack, Config: json.RawMessage(`{"channels":["C0DEV0001","C0GONE001"]}`)}, "")
	sc, err := c.Test(context.Background())
	if err != nil || sc.Items != 1 || len(sc.Warnings) != 2 {
		t.Fatalf("scope=%+v err=%v", sc, err)
	}
}

func mustMicro(t *testing.T, ts string) int64 {
	t.Helper()
	m, err := slackTsMicro(ts)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestSlackSmoke reads one real channel through Claude (ATLAS_VIACLAUDE_SMOKE=1).
func TestSlackSmoke(t *testing.T) {
	if os.Getenv("ATLAS_VIACLAUDE_SMOKE") != "1" {
		t.Skip("set ATLAS_VIACLAUDE_SMOKE=1")
	}
	ch := os.Getenv("ATLAS_VIACLAUDE_SLACK_CHANNEL")
	if ch == "" {
		ch = "CLQCW83AL"
	}
	since := time.Now().AddDate(0, 0, -3).Format("2006-01-02")
	c, err := connector.New(connector.Source{Kind: KindSlack, Config: json.RawMessage(`{"channels":["` + ch + `"],"since":"` + since + `","maxMessagesPerRun":20}`)}, "")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	b, _, err := c.Pull(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	replies := 0
	for _, it := range b.Items {
		if it.ParentExternalID != "" {
			replies++
		}
	}
	t.Logf("slack-claude: %d items (%d replies), done=%v, %s", len(b.Items), replies, b.Done, time.Since(start).Round(time.Second))
	if len(b.Items) == 0 {
		t.Fatal("no items")
	}
}

func TestSlackNeverCollectsDMs(t *testing.T) {
	for _, c := range []struct {
		id, name string
		want     bool
	}{{"D012345678", "", true}, {"G0123456", "mpdm-a--b--c-1", true}, {"G0123456", "#mpdm-x-1", true},
		{"C0123456", "a_06_개발", false}, {"G0123456", "private-team", false}} {
		if got := isPrivateConversation(c.id, c.name); got != c.want {
			t.Errorf("%s %q = %v", c.id, c.name, got)
		}
	}
	if _, err := newSlack(connector.Source{Config: []byte(`{"channels":["D0123456"]}`)}, ""); err == nil {
		t.Error("a DM id was accepted in config")
	}
}
