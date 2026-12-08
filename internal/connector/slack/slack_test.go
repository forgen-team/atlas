package slack

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/store"
	wsmig "github.com/forgen-team/atlas/migrations/workspace"
)

const (
	picked  = "C1AAAAAA"
	other   = "C2BBBBBB"
	noAcc   = "C3CCCCCC"
	userTok = "test-user-token"
)

func openWS(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(context.Background(), wsmig.Files); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st.DB()
}

// mock is a fake Slack Web API with one picked channel; any request for a
// channel outside `allowed` fails the test.
type mock struct {
	t        *testing.T
	mu       sync.Mutex
	msgs     []map[string]any // history, any order
	replies  map[string][]map[string]any
	allowed  map[string]bool
	calls    map[string]int
	pageLen  int
	limit429 int // history requests answered with 429 first
	scopes   string
}

func msg(ts, user, text string, extra map[string]any) map[string]any {
	m := map[string]any{"ts": ts, "user": user, "text": text}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func newMock(t *testing.T) (*mock, *httptest.Server) {
	m := &mock{t: t, replies: map[string][]map[string]any{}, allowed: map[string]bool{picked: true}, calls: map[string]int{},
		pageLen: 2, scopes: "channels:history,users:read"}
	srv := httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(srv.Close)
	old := apiBase
	apiBase = srv.URL + "/api"
	t.Cleanup(func() { apiBase = old })
	return m, srv
}

func (m *mock) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	method := strings.TrimPrefix(r.URL.Path, "/api/")
	m.calls[method]++
	if r.Header.Get("Authorization") != "Bearer "+userTok {
		m.t.Errorf("%s: bad Authorization header", method)
	}
	q := r.URL.Query()
	if ch := q.Get("channel"); ch != "" && !m.allowed[ch] {
		m.t.Errorf("request for channel %s that was not picked (%s)", ch, method)
		writeJSON(w, map[string]any{"ok": false, "error": "channel_not_found"})
		return
	}
	switch method {
	case "auth.test":
		w.Header().Set("X-OAuth-Scopes", m.scopes)
		writeJSON(w, map[string]any{"ok": true, "url": "https://acme.slack.com/", "team": "acme", "user": "alice"})
	case "conversations.info":
		if q.Get("channel") == noAcc {
			writeJSON(w, map[string]any{"ok": false, "error": "channel_not_found"})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "channel": map[string]any{"id": q.Get("channel"), "name": "dev"}})
	case "users.info":
		names := map[string]string{"U1": "Alice", "U2": "Bob"}
		n, ok := names[q.Get("user")]
		if !ok {
			writeJSON(w, map[string]any{"ok": false, "error": "user_not_found"})
			return
		}
		writeJSON(w, map[string]any{"ok": true, "user": map[string]any{"name": strings.ToLower(n), "profile": map[string]any{"display_name": n}}})
	case "conversations.history":
		if m.limit429 > 0 {
			m.limit429--
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		m.history(w, q)
	case "conversations.replies":
		root := q.Get("ts")
		writeJSON(w, map[string]any{"ok": true, "has_more": false, "messages": m.replies[root]})
	default:
		m.t.Errorf("unexpected API method %s (read-only connector)", method)
	}
}

func (m *mock) history(w http.ResponseWriter, q map[string][]string) {
	oldest, latest := 0.0, 1e18
	if v := q["oldest"]; len(v) > 0 {
		oldest, _ = strconv.ParseFloat(v[0], 64)
	}
	if v := q["latest"]; len(v) > 0 {
		latest, _ = strconv.ParseFloat(v[0], 64)
	}
	var in []map[string]any
	for _, x := range m.msgs {
		ts, _ := strconv.ParseFloat(x["ts"].(string), 64)
		if ts > oldest && ts < latest {
			in = append(in, x)
		}
	}
	sort.Slice(in, func(i, j int) bool { return in[i]["ts"].(string) > in[j]["ts"].(string) })
	more := len(in) > m.pageLen
	if more {
		in = in[:m.pageLen]
	}
	writeJSON(w, map[string]any{"ok": true, "messages": in, "has_more": more})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (m *mock) count(method string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls[method]
}

func fixture(m *mock) {
	fakeSecret := "token: xoxp-" + strings.Repeat("1", 12)
	m.msgs = []map[string]any{
		msg("1700000001.000000", "U1", "첫 글 <https://example.com/pr/1|PR 1> &amp; `code`\n```\nx := 1\n```", nil),
		msg("1700000002.000000", "U1", "논의 시작 <@U2>", map[string]any{"thread_ts": "1700000002.000000", "reply_count": 2}),
		msg("1700000003.000000", "U2", fakeSecret, nil),
		msg("1700000004.000000", "", "joined", map[string]any{"subtype": "channel_join"}),
		msg("1700000005.000000", "", "배포 알림", map[string]any{"bot_profile": map[string]any{"name": "deploybot"}}),
	}
	m.replies["1700000002.000000"] = []map[string]any{
		m.msgs[1],
		msg("1700000010.000000", "U2", "답글 1", map[string]any{"thread_ts": "1700000002.000000"}),
		msg("1700000011.000000", "U1", "답글 2", map[string]any{"thread_ts": "1700000002.000000"}),
	}
}

func noSleep(t *testing.T) *[]time.Duration {
	var waits []time.Duration
	old := sleep
	sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	t.Cleanup(func() { sleep = old })
	return &waits
}

func addSource(t *testing.T, db *sql.DB, cfg map[string]any) connector.Source {
	t.Helper()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO credentials (id, kind, label, storage, ref, created_at) VALUES ('cred','slack','t','env','X','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	src, err := connector.AddSource(ctx, db, "ws", Kind, "slack-test", cfg, "cred")
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func resolve(context.Context, *sql.DB, string) (string, error) { return userTok, nil }

func run(t *testing.T, db *sql.DB, id string) connector.UpsertResult {
	t.Helper()
	res, err := connector.Run(context.Background(), db, id, resolve)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestCollectsOnlyPickedChannelAndIsIncremental(t *testing.T) {
	m, _ := newMock(t)
	fixture(m)
	waits := noSleep(t)
	m.limit429 = 1
	db := openWS(t)
	src := addSource(t, db, map[string]any{"channels": []string{picked}, "since": "2020-01-01"})

	res := run(t, db, src.ID)
	// 3 top-level + bot message + 2 replies; channel_join is skipped.
	if res.Inserted != 6 || res.Updated != 0 || res.Redactions < 1 {
		t.Fatalf("first run = %+v", res)
	}
	if len(*waits) != 1 || (*waits)[0] != 7*time.Second {
		t.Fatalf("429 handling: waits = %v, want [7s]", *waits)
	}
	check := func(ext string) (author, parent, body, url string) {
		t.Helper()
		var p sql.NullString
		if err := db.QueryRow(`SELECT author, parent_external_id, body, url FROM raw_items WHERE kind='slack_msg' AND external_id=?`, picked+":"+ext).
			Scan(&author, &p, &body, &url); err != nil {
			t.Fatalf("%s: %v", ext, err)
		}
		return author, p.String, body, url
	}
	a, _, body, _ := check("1700000001.000000")
	if a != "Alice" || !strings.Contains(body, "[PR 1](https://example.com/pr/1) & `code`") || !strings.Contains(body, "```\nx := 1\n```") {
		t.Errorf("link/code not preserved: author=%q body=%q", a, body)
	}
	if _, _, body, _ = check("1700000002.000000"); body != "논의 시작 @Bob" {
		t.Errorf("mention body = %q", body)
	}
	_, parent, _, url := check("1700000010.000000")
	if parent != picked+":1700000002.000000" || !strings.HasPrefix(url, "https://acme.slack.com/archives/"+picked+"/p1700000010000000?thread_ts=") {
		t.Errorf("reply parent=%q url=%q", parent, url)
	}
	if a, _, _, _ = check("1700000005.000000"); a != "deploybot" {
		t.Errorf("bot author = %q", a)
	}
	// Masking sample: the fake token is stored as a placeholder.
	_, _, body, _ = check("1700000003.000000")
	if strings.Contains(body, "xoxp-") || !strings.Contains(body, "«SECRET:slack_token»") {
		t.Errorf("secret not masked: %q", body)
	}

	// Second run: nothing new, no reply fetch for the unchanged thread.
	replyCalls := m.count("conversations.replies")
	if res = run(t, db, src.ID); res.Inserted != 0 || res.Updated != 0 {
		t.Fatalf("second run = %+v", res)
	}
	if got := m.count("conversations.replies"); got != replyCalls {
		t.Errorf("replies fetched again for an unchanged thread (%d -> %d)", replyCalls, got)
	}

	// A new answer in the old thread and a new message: exactly those two are
	// inserted, and the thread root is updated (its reply_count meta changed).
	m.mu.Lock()
	m.msgs[1]["reply_count"] = 3
	m.replies["1700000002.000000"] = append(m.replies["1700000002.000000"], msg("1700000020.000000", "U1", "답글 3", map[string]any{"thread_ts": "1700000002.000000"}))
	m.msgs = append(m.msgs, msg("1700000021.000000", "U2", "새 글", nil))
	m.mu.Unlock()
	if res = run(t, db, src.ID); res.Inserted != 2 || res.Updated != 1 {
		t.Fatalf("third run = %+v", res)
	}
	if got := m.count("conversations.replies"); got != replyCalls+1 {
		t.Errorf("replies calls = %d, want %d", got, replyCalls+1)
	}
}

func TestRunCapContinuesNextRun(t *testing.T) {
	m, _ := newMock(t)
	fixture(m)
	noSleep(t)
	db := openWS(t)
	src := addSource(t, db, map[string]any{"channels": []string{picked}, "since": "2020-01-01", "maxMessagesPerRun": 2})
	total := 0
	for i := 0; i < 10; i++ {
		total += run(t, db, src.ID).Inserted
	}
	if total != 6 {
		t.Fatalf("total inserted over capped runs = %d, want 6", total)
	}
}

func TestTestConnection(t *testing.T) {
	m, _ := newMock(t)
	m.allowed[noAcc] = true
	m.scopes = "channels:history,chat:write,users:read"
	c, err := newConnector(connector.Source{Config: json.RawMessage(`{"channels":["` + picked + `","` + noAcc + `"]}`)}, userTok)
	if err != nil {
		t.Fatal(err)
	}
	sc, err := c.Test(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sc.Account != "alice@acme" || sc.Items != 1 || len(sc.Granted) != 3 {
		t.Errorf("scope = %+v", sc)
	}
	joined := strings.Join(sc.Warnings, "|")
	if !strings.Contains(joined, "chat:write") || !strings.Contains(joined, noAcc) {
		t.Errorf("warnings = %v", sc.Warnings)
	}
}

func TestConfigValidation(t *testing.T) {
	for _, cfg := range []string{`{}`, `{"channels":["general"]}`, `{"channels":["C1AAAAAA"],"since":"어제"}`} {
		if _, err := newConnector(connector.Source{Config: json.RawMessage(cfg)}, userTok); err == nil {
			t.Errorf("config %s accepted", cfg)
		}
	}
	if _, err := newConnector(connector.Source{Config: json.RawMessage(`{"channels":["C1AAAAAA"]}`)}, ""); err == nil {
		t.Error("empty token accepted")
	}
}
