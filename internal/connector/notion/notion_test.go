package notion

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

const tok = "test-notion-token"

// 32-hex ids (dashes are optional in the API).
const (
	pRoot  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa01"
	pChild = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa02"
	pRow   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa03"
	pOut   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa04"
	dbID   = "dddddddddddddddddddddddddddddd01"
	dsID   = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeee01"
	stray  = "ffffffffffffffffffffffffffffff01"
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

type mock struct {
	t         *testing.T
	mu        sync.Mutex
	pages     map[string]map[string]any
	blocks    map[string][]map[string]any
	calls     map[string]int // by "METHOD path"
	blockReqs map[string]int
	fail429   int // block requests answered with 429 first
}

func rt(text string, ann map[string]any, href string) map[string]any {
	a := map[string]any{"bold": false, "italic": false, "strikethrough": false, "code": false}
	for k, v := range ann {
		a[k] = v
	}
	var h any
	if href != "" {
		h = href
	}
	return map[string]any{"plain_text": text, "href": h, "annotations": a}
}

func texts(ss ...string) []any {
	var out []any
	for _, s := range ss {
		out = append(out, rt(s, nil, ""))
	}
	return out
}

func blk(id, typ string, hasChildren bool, body map[string]any) map[string]any {
	return map[string]any{"object": "block", "id": id, "type": typ, "has_children": hasChildren, "in_trash": false, typ: body}
}

func para(id, text string) map[string]any {
	return blk(id, "paragraph", false, map[string]any{"rich_text": texts(text)})
}

func pageObj(id, edited string, parent, props map[string]any) map[string]any {
	return map[string]any{"object": "page", "id": id, "url": "https://www.notion.so/" + id, "created_time": "2026-01-01T00:00:00.000Z",
		"last_edited_time": edited, "in_trash": false, "parent": parent, "properties": props, "last_edited_by": map[string]any{"id": "user-1"}}
}

func titleProp(s string) map[string]any {
	return map[string]any{"type": "title", "title": texts(s)}
}

func newMock(t *testing.T) *mock {
	m := &mock{t: t, calls: map[string]int{}, blockReqs: map[string]int{}, pages: map[string]map[string]any{}, blocks: map[string][]map[string]any{}}
	ws := map[string]any{"type": "workspace", "workspace": true}
	m.pages[pRoot] = pageObj(pRoot, "2026-03-01T10:05:00.000Z", ws, map[string]any{"title": titleProp("루트 페이지")})
	m.pages[pChild] = pageObj(pChild, "2026-03-01T10:04:00.000Z", map[string]any{"type": "page_id", "page_id": pRoot}, map[string]any{"title": titleProp("하위 페이지")})
	m.pages[pRow] = pageObj(pRow, "2026-03-01T10:03:00.000Z", map[string]any{"type": "data_source_id", "data_source_id": dsID, "database_id": dbID}, map[string]any{
		"Name":   titleProp("행 제목"),
		"Status": map[string]any{"type": "select", "select": map[string]any{"name": "진행"}},
		"Tags":   map[string]any{"type": "multi_select", "multi_select": []any{map[string]any{"name": "a"}, map[string]any{"name": "b"}}},
		"Due":    map[string]any{"type": "date", "date": map[string]any{"start": "2026-02-01"}},
		"Done":   map[string]any{"type": "checkbox", "checkbox": true},
	})
	m.pages[pOut] = pageObj(pOut, "2026-03-01T10:02:00.000Z", ws, map[string]any{"title": titleProp("공유됐지만 범위 밖")})
	m.pages[dbID] = map[string]any{"object": "database", "id": dbID, "parent": map[string]any{"type": "page_id", "page_id": stray}}
	m.pages[stray] = pageObj(stray, "2026-01-01T00:00:00.000Z", ws, nil)

	m.blocks[pRoot] = []map[string]any{
		blk("b1", "heading_1", false, map[string]any{"rich_text": texts("제목")}),
		blk("b2", "paragraph", false, map[string]any{"rich_text": []any{rt("굵게", map[string]any{"bold": true}, ""), rt(" 와 ", nil, ""), rt("링크", nil, "https://example.com"), rt(" 그리고 ", nil, ""), rt("code", map[string]any{"code": true}, "")}}),
		blk("b3", "bulleted_list_item", true, map[string]any{"rich_text": texts("항목 A")}),
		blk("b4", "bulleted_list_item", false, map[string]any{"rich_text": texts("항목 B")}),
		blk("b5", "numbered_list_item", false, map[string]any{"rich_text": texts("첫째")}),
		blk("b6", "numbered_list_item", false, map[string]any{"rich_text": texts("둘째")}),
		blk("b7", "to_do", false, map[string]any{"rich_text": texts("끝낸 일"), "checked": true}),
		blk("b8", "to_do", false, map[string]any{"rich_text": texts("할 일"), "checked": false}),
		blk("b9", "quote", false, map[string]any{"rich_text": texts("인용문")}),
		blk("b10", "code", false, map[string]any{"rich_text": texts("x := 1"), "language": "go"}),
		blk("b11", "table", true, map[string]any{"table_width": 2, "has_column_header": true}),
		blk("b12", "divider", false, map[string]any{}),
		blk("b13", "child_page", false, map[string]any{"title": "하위 페이지"}),
		blk("b14", "callout", false, map[string]any{"rich_text": texts("알림"), "icon": map[string]any{"type": "emoji", "emoji": "💡"}}),
	}
	m.blocks["b3"] = []map[string]any{blk("b3a", "bulleted_list_item", false, map[string]any{"rich_text": texts("하위 A1")})}
	row := func(id string, cells ...string) map[string]any {
		var cs []any
		for _, c := range cells {
			cs = append(cs, texts(c))
		}
		return blk(id, "table_row", false, map[string]any{"cells": cs})
	}
	m.blocks["b11"] = []map[string]any{row("r1", "이름", "값"), row("r2", "a", "1")}
	m.blocks[pChild] = []map[string]any{para("c1", "하위 본문 "+"api_key"+` = "k9x8c7v6b5n4m3"`)}
	m.blocks[pRow] = []map[string]any{para("w1", "행 본문")}
	m.blocks[pOut] = []map[string]any{para("o1", "범위 밖 본문")}
	return m
}

func (m *mock) start() *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(m.serve))
	m.t.Cleanup(srv.Close)
	old, oldRate := apiBase, requestsPerSecond
	apiBase, requestsPerSecond = srv.URL+"/v1", 10000
	m.t.Cleanup(func() { apiBase, requestsPerSecond = old, oldRate })
	return srv
}

func write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (m *mock) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/v1")
	m.calls[r.Method+" "+path]++
	if r.Header.Get("Authorization") != "Bearer "+tok || r.Header.Get("Notion-Version") != apiVersion {
		m.t.Errorf("bad auth/version headers on %s", path)
	}
	switch {
	case r.Method == "GET" && path == "/users/me":
		write(w, map[string]any{"name": "atlas-bot", "bot": map[string]any{"workspace_name": "Acme"}})
	case r.Method == "POST" && path == "/search":
		m.search(w, r)
	case strings.HasPrefix(path, "/blocks/") && strings.HasSuffix(path, "/children"):
		m.children(w, strings.TrimSuffix(strings.TrimPrefix(path, "/blocks/"), "/children"))
	case r.Method == "GET" && strings.HasPrefix(path, "/pages/"), r.Method == "GET" && strings.HasPrefix(path, "/databases/"):
		id := path[strings.LastIndex(path, "/")+1:]
		if obj, ok := m.pages[id]; ok {
			write(w, obj)
			return
		}
		w.WriteHeader(404)
		write(w, map[string]any{"object": "error", "status": 404, "code": "object_not_found"})
	default:
		m.t.Errorf("unexpected request %s %s (read-only connector)", r.Method, path)
		w.WriteHeader(500)
	}
}

func (m *mock) search(w http.ResponseWriter, r *http.Request) {
	var body struct {
		StartCursor string `json:"start_cursor"`
		PageSize    int    `json:"page_size"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	var all []map[string]any
	for id, p := range m.pages {
		if p["object"] == "page" && p["properties"] != nil && id != stray {
			all = append(all, p)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i]["last_edited_time"].(string) > all[j]["last_edited_time"].(string) })
	from, _ := strconv.Atoi(body.StartCursor)
	to := min(from+2, len(all)) // two per page, whatever page_size says
	next := ""
	if to < len(all) {
		next = strconv.Itoa(to)
	}
	write(w, map[string]any{"results": all[from:to], "has_more": next != "", "next_cursor": nilIfEmpty(next)})
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (m *mock) children(w http.ResponseWriter, id string) {
	m.blockReqs[id]++
	if m.fail429 > 0 {
		m.fail429--
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(429)
		write(w, map[string]any{"object": "error", "status": 429, "code": "rate_limited"})
		return
	}
	write(w, map[string]any{"results": m.blocks[id], "has_more": false, "next_cursor": nil})
}

func sleeps(t *testing.T) *[]time.Duration {
	var waits []time.Duration
	old := sleep
	sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	t.Cleanup(func() { sleep = old })
	return &waits
}

func addSource(t *testing.T, db *sql.DB, cfg map[string]any) connector.Source {
	t.Helper()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO credentials (id, kind, label, storage, ref, created_at) VALUES ('cred','notion','t','env','X','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	src, err := connector.AddSource(ctx, db, "ws", Kind, "notion-test", cfg, "cred")
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func run(t *testing.T, db *sql.DB, id string) connector.UpsertResult {
	t.Helper()
	res, err := connector.Run(context.Background(), db, id, func(context.Context, *sql.DB, string) (string, error) { return tok, nil })
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func body(t *testing.T, db *sql.DB, id string) (title, text string) {
	t.Helper()
	if err := db.QueryRow(`SELECT title, body FROM raw_items WHERE kind='doc' AND external_id=?`, id).Scan(&title, &text); err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	return title, text
}

const wantRoot = "# 제목\n\n**굵게** 와 [링크](https://example.com) 그리고 `code`\n\n- 항목 A\n  - 하위 A1\n- 항목 B\n\n1. 첫째\n2. 둘째\n\n" +
	"- [x] 끝낸 일\n- [ ] 할 일\n\n> 인용문\n\n```go\nx := 1\n```\n\n| 이름 | 값 |\n| --- | --- |\n| a | 1 |\n\n---\n\n[하위 페이지: 하위 페이지]\n\n> 💡 알림"

func TestMarkdownIncrementalAndMasking(t *testing.T) {
	m := newMock(t)
	m.start()
	waits := sleeps(t)
	m.fail429 = 1
	db := openWS(t)
	src := addSource(t, db, map[string]any{})

	res := run(t, db, src.ID)
	if res.Inserted != 4 || res.Updated != 0 || res.Redactions != 1 {
		t.Fatalf("first run = %+v", res)
	}
	if len(*waits) != 1 || (*waits)[0] != 3*time.Second {
		t.Fatalf("429 handling: waits = %v, want [3s]", *waits)
	}
	if title, got := body(t, db, pRoot); title != "루트 페이지" || got != wantRoot {
		t.Errorf("markdown mismatch:\n%q\nwant\n%q", got, wantRoot)
	}
	if _, got := body(t, db, pRow); got != "---\nDone: true\nDue: 2026-02-01\nStatus: 진행\nTags: a, b\n---\n\n행 본문" {
		t.Errorf("row body = %q", got)
	}
	var parent string
	if err := db.QueryRow(`SELECT parent_external_id FROM raw_items WHERE external_id=?`, pChild).Scan(&parent); err != nil || parent != pRoot {
		t.Errorf("child parent = %q, %v", parent, err)
	}
	if _, got := body(t, db, pChild); strings.Contains(got, "k9x8c7v6b5n4m3") || !strings.Contains(got, "«SECRET:") {
		t.Errorf("secret not masked: %q", got)
	}

	// Second run: nothing changed.
	if res = run(t, db, src.ID); res.Inserted != 0 || res.Updated != 0 {
		t.Fatalf("second run = %+v", res)
	}

	// Edit the root page: only it is updated.
	m.mu.Lock()
	m.pages[pRoot]["last_edited_time"] = "2026-03-02T09:00:00.000Z"
	m.blocks[pRoot] = append(m.blocks[pRoot], para("b15", "추가 문단"))
	m.mu.Unlock()
	if res = run(t, db, src.ID); res.Updated != 1 || res.Inserted != 0 {
		t.Fatalf("third run = %+v", res)
	}
	if _, got := body(t, db, pRoot); !strings.HasSuffix(got, "> 💡 알림\n\n추가 문단") {
		t.Errorf("edit not stored: %q", got)
	}
}

func TestScopeLimitsToRootPagesAndDatabases(t *testing.T) {
	m := newMock(t)
	m.start()
	sleeps(t)
	db := openWS(t)
	src := addSource(t, db, map[string]any{"rootPages": []string{pRoot}, "databases": []string{"https://www.notion.so/acme/Tasks-" + dbID + "?v=1"}})
	res := run(t, db, src.ID)
	if res.Inserted != 3 {
		t.Fatalf("run = %+v, want root + child + row", res)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM raw_items WHERE external_id=?`, pOut).Scan(&n); err != nil || n != 0 {
		t.Errorf("out-of-scope page stored (n=%d, %v)", n, err)
	}
	if m.blockReqs[pOut] != 0 {
		t.Errorf("blocks of an out-of-scope page were read")
	}
}

func TestNormID(t *testing.T) {
	const want = "61ad9ea5f0e8495b94291d949892d942"
	for _, in := range []string{
		want,
		"61ad9ea5-f0e8-495b-9429-1d949892d942",
		"https://www.notion.so/My-Page-61ad9ea5f0e8495b94291d949892d942?pvs=4",
		"https://www.notion.so/team/Deface-Cafe-61ad9ea5f0e8495b94291d949892d942",
	} {
		if got, err := normID(in); err != nil || got != want {
			t.Errorf("normID(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := normID("https://www.notion.so/no-id"); err == nil {
		t.Error("want error for a url without id")
	}
}

func TestTestConnection(t *testing.T) {
	m := newMock(t)
	m.start()
	c, err := newConnector(connector.Source{Config: json.RawMessage(`{"rootPages":["` + pRoot + `","99999999999999999999999999999999"]}`)}, tok)
	if err != nil {
		t.Fatal(err)
	}
	sc, err := c.Test(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(sc.Warnings, "|")
	if sc.Account != "Acme / atlas-bot" || sc.Items != 2 || !strings.Contains(joined, "99999999999999999999999999999999") {
		t.Errorf("scope = %+v", sc)
	}
}

func TestBucketPacesRequests(t *testing.T) {
	b := newBucket(50) // burst 50, then 50/s
	start := time.Now()
	for i := 0; i < 55; i++ {
		if err := b.wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 80*time.Millisecond {
		t.Errorf("55 requests took %v; the bucket did not slow the last 5", d)
	}
}

func TestConfigValidation(t *testing.T) {
	if _, err := newConnector(connector.Source{Config: json.RawMessage(`{"rootPages":["not-an-id"]}`)}, tok); err == nil {
		t.Error("bad page id accepted")
	}
	if _, err := newConnector(connector.Source{Config: json.RawMessage(`{}`)}, ""); err == nil {
		t.Error("empty token accepted")
	}
}
