package jira_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/connector"
	_ "github.com/forgen-team/atlas/internal/connector/jira"
	"github.com/forgen-team/atlas/internal/store"
	wsmig "github.com/forgen-team/atlas/migrations/workspace"
)

const token = "ATATT-secret-token-0123456789"

func adf(text string) map[string]any {
	return map[string]any{"type": "doc", "version": 1, "content": []any{
		map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text}}}}}
}

// fakeJira serves the few endpoints the connector reads.
type fakeJira struct {
	mu        sync.Mutex
	issues    []map[string]any // sorted by updated ASC
	jqls      []string
	tokens    []string
	throttle  bool // answer the first search with 429
	extraCmts []map[string]any
}

func (f *fakeJira) issue(key, updated, status string, desc map[string]any) map[string]any {
	return map[string]any{
		"id": key, "key": key,
		"fields": map[string]any{
			"summary": "요약 " + key, "description": desc,
			"status":    map[string]any{"name": status, "statusCategory": map[string]any{"name": "In Progress"}},
			"issuetype": map[string]any{"name": "Story"},
			"assignee":  map[string]any{"accountId": "u1", "displayName": "담당자"},
			"reporter":  map[string]any{"accountId": "u2", "displayName": "보고자"},
			"created":   "2025-03-01T09:00:00.000+0900", "updated": updated,
			"labels":  []string{"결제"},
			"project": map[string]any{"key": "ABC"},
			"parent":  map[string]any{"key": "ABC-1", "fields": map[string]any{"issuetype": map[string]any{"name": "Epic"}}},
			"issuelinks": []any{map[string]any{
				"type":         map[string]any{"name": "Blocks", "inward": "is blocked by", "outward": "blocks"},
				"outwardIssue": map[string]any{"key": "ABC-9"}}},
			"comment": map[string]any{"total": 1, "comments": []any{map[string]any{
				"id": "c-" + key, "author": map[string]any{"displayName": "댓글러"}, "body": adf("댓글 " + key),
				"created": updated, "updated": updated}}},
		},
		"changelog": map[string]any{"histories": []any{
			map[string]any{"created": "2025-03-02T10:00:00.000+0900", "author": map[string]any{"displayName": "담당자"},
				"items": []any{map[string]any{"field": "status", "fromString": "To Do", "toString": "In Progress"},
					map[string]any{"field": "assignee", "fromString": "", "toString": "담당자"}}},
			map[string]any{"created": "2025-03-01T10:00:00.000+0900", "author": map[string]any{"displayName": "보고자"},
				"items": []any{map[string]any{"field": "status", "fromString": "Open", "toString": "To Do"}}},
		}},
	}
}

func (f *fakeJira) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if u, p, ok := r.BasicAuth(); !ok || u != "dev@example.com" || p != token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.URL.Path == "/rest/api/3/myself":
		writeJSON(w, map[string]any{"accountId": "u1", "displayName": "나", "timeZone": "Asia/Seoul"})
	case r.URL.Path == "/rest/api/3/project/search":
		writeJSON(w, map[string]any{"total": 7, "values": []any{map[string]any{"key": "ABC"}}})
	case r.URL.Path == "/rest/api/3/search/jql":
		f.search(w, r)
	case strings.HasSuffix(r.URL.Path, "/comment"):
		writeJSON(w, map[string]any{"comments": f.extraCmts})
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeJira) search(w http.ResponseWriter, r *http.Request) {
	if f.throttle {
		f.throttle = false
		w.Header().Set("Retry-After", "1")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
		return
	}
	q := r.URL.Query()
	jql := q.Get("jql")
	f.jqls = append(f.jqls, jql)
	f.tokens = append(f.tokens, q.Get("nextPageToken"))
	matched := f.issues
	if i := strings.Index(jql, `updated >= "`); i >= 0 {
		bound := jql[i+len(`updated >= "`):]
		bound = bound[:strings.Index(bound, `"`)]
		since, err := time.ParseInLocation("2006-01-02 15:04", bound, time.FixedZone("KST", 9*3600))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		matched = nil
		for _, is := range f.issues {
			up, _ := time.Parse("2006-01-02T15:04:05.000-0700", is["fields"].(map[string]any)["updated"].(string))
			if !up.Before(since) {
				matched = append(matched, is)
			}
		}
	}
	// two issues per page, continuation by token "p<N>"
	start := 0
	if t := q.Get("nextPageToken"); t != "" {
		fmt.Sscanf(t, "p%d", &start)
	}
	end := min(start+2, len(matched))
	res := map[string]any{"issues": matched[start:end]}
	if end < len(matched) {
		res["nextPageToken"] = fmt.Sprintf("p%d", end)
	}
	writeJSON(w, res)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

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

func resolve(context.Context, *sql.DB, string) (string, error) { return token, nil }

func addSource(t *testing.T, db *sql.DB, site string) connector.Source {
	t.Helper()
	cfg := map[string]any{"site": site, "email": "dev@example.com", "projects": []string{"ABC"}}
	if _, err := db.Exec(`INSERT OR IGNORE INTO credentials (id, kind, label, storage, ref, created_at) VALUES ('cred', 'atlassian', 't', 'env', 'X', 'now')`); err != nil {
		t.Fatal(err)
	}
	src, err := connector.AddSource(context.Background(), db, "ws", "jira", "jira", cfg, "cred")
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func count(t *testing.T, db *sql.DB, where string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM raw_items WHERE ` + where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func runSource(t *testing.T, db *sql.DB, id string) connector.UpsertResult {
	t.Helper()
	res, err := connector.Run(context.Background(), db, id, resolve)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestIncrementalRetryAndMapping(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	f := &fakeJira{throttle: true}
	f.issues = []map[string]any{
		f.issue("ABC-2", "2025-03-03T10:00:00.000+0900", "In Progress", adf("결제 상한은 50000원")),
		f.issue("ABC-3", "2025-03-04T11:30:20.000+0900", "In Progress", adf("두 번째")),
		f.issue("ABC-4", "2025-03-05T08:00:00.000+0900", "Done", nil),
	}
	srv := httptest.NewServer(f)
	defer srv.Close()
	db := openWS(t)
	src := addSource(t, db, srv.URL)

	// 1st run: 429 once (Retry-After 1s), then two pages (2 + 1 issues), each with 1 comment.
	start := time.Now()
	res := runSource(t, db, src.ID)
	if time.Since(start) < time.Second {
		t.Errorf("run took %v, Retry-After was not honoured", time.Since(start))
	}
	if res.Inserted != 6 {
		t.Fatalf("1st run = %+v, want 6 inserted (3 issues + 3 comments)", res)
	}
	if got := f.jqls[0]; got != `project in ("ABC") ORDER BY updated ASC` {
		t.Errorf("first JQL = %q", got)
	}
	if f.tokens[1] != "p2" {
		t.Errorf("2nd page token = %q", f.tokens[1])
	}

	var title, body, meta, author, url string
	if err := db.QueryRow(`SELECT title, body, meta_json, author, url FROM raw_items WHERE kind='issue' AND external_id='ABC-2'`).
		Scan(&title, &body, &meta, &author, &url); err != nil {
		t.Fatal(err)
	}
	if title != "요약 ABC-2" || !strings.Contains(body, "상태: In Progress") || !strings.Contains(body, "결제 상한은 50000원") {
		t.Errorf("issue = %q / %q", title, body)
	}
	if author != "보고자" || url != srv.URL+"/browse/ABC-2" {
		t.Errorf("author/url = %q %q", author, url)
	}
	var m struct {
		Status, Type, Assignee, Parent, Epic string
		Transitions                          []map[string]string
		Links                                []map[string]string
	}
	if err := json.Unmarshal([]byte(meta), &m); err != nil {
		t.Fatal(err)
	}
	if m.Status != "In Progress" || m.Parent != "ABC-1" || m.Epic != "ABC-1" || m.Assignee != "담당자" {
		t.Errorf("meta = %+v", m)
	}
	if len(m.Transitions) != 2 || m.Transitions[0]["to"] != "To Do" || m.Transitions[1]["to"] != "In Progress" {
		t.Errorf("transitions (status only, oldest first) = %v", m.Transitions)
	}
	if len(m.Links) != 1 || m.Links[0]["key"] != "ABC-9" {
		t.Errorf("links = %v", m.Links)
	}
	if n := count(t, db, `kind='issue_comment' AND parent_external_id IS NOT NULL`); n != 3 {
		t.Errorf("comments = %d", n)
	}

	// 2nd run: bound is floored to the minute in the user's zone; only the
	// boundary issue is re-sent and Upsert absorbs it.
	res = runSource(t, db, src.ID)
	if res.Inserted != 0 || res.Updated != 0 {
		t.Fatalf("2nd run = %+v, want nothing new", res)
	}
	if got := f.jqls[len(f.jqls)-1]; !strings.Contains(got, `updated >= "2025-03-05 08:00"`) {
		t.Errorf("incremental JQL = %q", got)
	}

	// 3rd run: one new issue and a status change on an old one.
	f.issues = append(f.issues, f.issue("ABC-5", "2025-03-06T09:00:00.000+0900", "To Do", adf("새 이슈")))
	f.issues[2] = f.issue("ABC-4", "2025-03-05T08:00:30.000+0900", "Reopened", nil)
	res = runSource(t, db, src.ID)
	if res.Inserted != 2 || res.Updated != 1 {
		t.Fatalf("3rd run = %+v, want 2 inserted (ABC-5 + its comment), 1 updated (ABC-4 status)", res)
	}
	if strings.Contains(logs.String(), token) {
		t.Error("token leaked into the log")
	}
}

func TestLongCommentThreadIsCompleted(t *testing.T) {
	f := &fakeJira{}
	is := f.issue("ABC-7", "2025-03-03T10:00:00.000+0900", "To Do", nil)
	is["fields"].(map[string]any)["comment"].(map[string]any)["total"] = 3
	f.issues = []map[string]any{is}
	f.extraCmts = []map[string]any{
		{"id": "x2", "body": adf("둘"), "created": "2025-03-03T10:01:00.000+0900", "updated": "2025-03-03T10:01:00.000+0900"},
		{"id": "x3", "body": adf("셋"), "created": "2025-03-03T10:02:00.000+0900", "updated": "2025-03-03T10:02:00.000+0900"},
	}
	srv := httptest.NewServer(f)
	defer srv.Close()
	db := openWS(t)
	src := addSource(t, db, srv.URL)
	runSource(t, db, src.ID)
	if n := count(t, db, `kind='issue_comment'`); n != 3 {
		t.Fatalf("comments = %d, want 3", n)
	}
}

func TestBadTokenErrorHidesToken(t *testing.T) {
	f := &fakeJira{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	db := openWS(t)
	src := addSource(t, db, srv.URL)
	_, err := connector.Run(context.Background(), db, src.ID,
		func(context.Context, *sql.DB, string) (string, error) { return "wrong-" + token, nil })
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v", err)
	}
	var lastErr string
	if err := db.QueryRow(`SELECT last_error FROM sources WHERE id=?`, src.ID).Scan(&lastErr); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{err.Error(), lastErr} {
		if strings.Contains(s, token) {
			t.Errorf("token leaked: %q", s)
		}
	}
}

func TestTestReportsAccountAndProjects(t *testing.T) {
	srv := httptest.NewServer(&fakeJira{})
	defer srv.Close()
	src := connector.Source{Kind: "jira", Config: json.RawMessage(fmt.Sprintf(
		`{"site":%q,"email":"dev@example.com","projects":["ABC","ZZZ"]}`, srv.URL))}
	c, err := connector.New(src, token)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := c.Test(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if scope.Account != "나" || scope.Items != 7 || len(scope.Warnings) != 1 || !strings.Contains(scope.Warnings[0], "ZZZ") {
		t.Fatalf("scope = %+v", scope)
	}
}

func TestConfigValidation(t *testing.T) {
	for _, cfg := range []string{
		`{"site":"acme.atlassian.net","email":"a@b.c","projects":[]}`,
		`{"site":"acme.atlassian.net","email":"a@b.c","projects":["A\") OR (1=1"]}`,
		`{"site":"acme.atlassian.net","email":"","projects":["A"]}`,
	} {
		if _, err := connector.New(connector.Source{Kind: "jira", Config: json.RawMessage(cfg)}, token); err == nil {
			t.Errorf("config %s should be rejected", cfg)
		}
	}
}
