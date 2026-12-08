package confluence_test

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

	"github.com/forgen-team/atlas/internal/connector"
	_ "github.com/forgen-team/atlas/internal/connector/confluence"
	"github.com/forgen-team/atlas/internal/store"
	wsmig "github.com/forgen-team/atlas/migrations/workspace"
)

const token = "ATATT-confluence-secret-9876543210"

type fakePage struct {
	ID, Title, ParentID, ParentType, Modified string
	Version                                   int
	Body                                      string
}

// fakeConfluence serves a single space "DOC" (id 100). Pages are listed newest
// first, two per page, with a `next` link carrying a cursor.
type fakeConfluence struct {
	mu        sync.Mutex
	pages     []fakePage // newest first
	listCalls int
	throttle  bool
}

func (f *fakeConfluence) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if u, p, ok := r.BasicAuth(); !ok || u != "dev@example.com" || p != token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.URL.Path == "/wiki/rest/api/user/current":
		writeJSON(w, map[string]any{"accountId": "u1", "displayName": "나"})
	case r.URL.Path == "/wiki/api/v2/spaces":
		f.spaces(w, r)
	case r.URL.Path == "/wiki/api/v2/spaces/100/pages":
		f.list(w, r)
	case strings.HasPrefix(r.URL.Path, "/wiki/api/v2/pages/"):
		f.one(w, strings.TrimPrefix(r.URL.Path, "/wiki/api/v2/pages/"))
	case r.URL.Path == "/wiki/api/v2/folders/f1":
		writeJSON(w, map[string]any{"id": "f1", "title": "정책 폴더"})
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeConfluence) spaces(w http.ResponseWriter, r *http.Request) {
	all := []any{map[string]any{"id": "100", "key": "DOC"}, map[string]any{"id": "101", "key": "OTHER"}}
	if keys := r.URL.Query().Get("keys"); keys != "" {
		all = nil
		if strings.Contains(keys, "DOC") {
			all = append(all, map[string]any{"id": "100", "key": "DOC"})
		}
	}
	writeJSON(w, map[string]any{"results": all})
}

func (f *fakeConfluence) list(w http.ResponseWriter, r *http.Request) {
	if f.throttle {
		f.throttle = false
		w.Header().Set("Retry-After", "1")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
		return
	}
	q := r.URL.Query()
	if q.Get("body-format") != "storage" || q.Get("sort") != "-modified-date" {
		http.Error(w, "bad query", http.StatusBadRequest)
		return
	}
	f.listCalls++
	start := 0
	fmt.Sscanf(q.Get("cursor"), "c%d", &start)
	end := min(start+2, len(f.pages))
	res := map[string]any{"results": []any{}}
	for _, p := range f.pages[start:end] {
		res["results"] = append(res["results"].([]any), f.json(p, true))
	}
	if end < len(f.pages) {
		res["_links"] = map[string]any{"next": fmt.Sprintf("/wiki/api/v2/spaces/100/pages?cursor=c%d&limit=100", end)}
	}
	writeJSON(w, res)
}

func (f *fakeConfluence) one(w http.ResponseWriter, id string) {
	for _, p := range f.pages {
		if p.ID == id {
			writeJSON(w, f.json(p, false))
			return
		}
	}
	http.NotFound(w, nil)
}

func (f *fakeConfluence) json(p fakePage, body bool) map[string]any {
	m := map[string]any{
		"id": p.ID, "title": p.Title, "status": "current", "spaceId": "100",
		"authorId": "acct-1", "createdAt": "2025-01-01T00:00:00.000Z",
		"version": map[string]any{"number": p.Version, "createdAt": p.Modified, "authorId": "acct-2"},
		"_links":  map[string]any{"webui": "/spaces/DOC/pages/" + p.ID},
	}
	if p.ParentID != "" {
		m["parentId"], m["parentType"] = p.ParentID, p.ParentType
	}
	if body {
		m["body"] = map[string]any{"storage": map[string]any{"representation": "storage", "value": p.Body}}
	}
	return m
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeConfluence) fixture() {
	f.pages = []fakePage{
		{"p5", "환불", "p2", "page", "2025-03-05T09:00:00.000Z", 3, `<h2>환불</h2><p>7일 이내</p>`},
		{"p4", "결제", "p2", "page", "2025-03-04T09:00:00.000Z", 1, `<p>결제 규칙</p>`},
		{"p3", "한도", "p2", "page", "2025-03-03T09:00:00.000Z", 2, `<ac:structured-macro ac:name="code"><ac:plain-text-body><![CDATA[MAX=50000]]></ac:plain-text-body></ac:structured-macro>`},
		{"p2", "정산", "f1", "folder", "2025-03-02T09:00:00.000Z", 1, `<p>루트 정산</p>`},
		{"p1", "예전 글", "", "", "2025-03-01T09:00:00.000Z", 1, `<p>오래됨</p>`},
	}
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
	cfg := map[string]any{"site": site, "email": "dev@example.com", "spaces": []string{"DOC"}}
	if _, err := db.Exec(`INSERT OR IGNORE INTO credentials (id, kind, label, storage, ref, created_at) VALUES ('cred', 'atlassian', 't', 'env', 'X', 'now')`); err != nil {
		t.Fatal(err)
	}
	src, err := connector.AddSource(context.Background(), db, "ws", "confluence", "wiki", cfg, "cred")
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func runSource(t *testing.T, db *sql.DB, id string) connector.UpsertResult {
	t.Helper()
	res, err := connector.Run(context.Background(), db, id, resolve)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestIncrementalByModifiedAndVersion(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	f := &fakeConfluence{throttle: true}
	f.fixture()
	srv := httptest.NewServer(f)
	defer srv.Close()
	db := openWS(t)
	src := addSource(t, db, srv.URL)

	res := runSource(t, db, src.ID)
	if res.Inserted != 5 {
		t.Fatalf("1st run = %+v, want 5 inserted", res)
	}
	var title, body, meta, version, url string
	if err := db.QueryRow(`SELECT title, body, meta_json, version, url FROM raw_items WHERE external_id='p3'`).
		Scan(&title, &body, &meta, &version, &url); err != nil {
		t.Fatal(err)
	}
	if body != "```\nMAX=50000\n```" || version != "2" || url != srv.URL+"/wiki/spaces/DOC/pages/p3" {
		t.Errorf("p3 = %q v%s %s", body, version, url)
	}
	var m struct {
		Path      string
		Space     string
		Ancestors []map[string]string
	}
	if err := json.Unmarshal([]byte(meta), &m); err != nil {
		t.Fatal(err)
	}
	if m.Path != "정책 폴더 / 정산 / 한도" || m.Space != "DOC" || len(m.Ancestors) != 2 {
		t.Errorf("meta = %+v (path = parent chain incl. folder)", m)
	}

	// 2nd run: stops at the first list page (newest page is on the boundary
	// and unchanged); nothing new, no second list request.
	calls := f.listCalls
	res = runSource(t, db, src.ID)
	if res.Inserted+res.Updated != 0 || res.Unchanged != 0 {
		t.Fatalf("2nd run = %+v, want nothing collected", res)
	}
	if got := f.listCalls - calls; got != 1 {
		t.Errorf("2nd run list requests = %d, want 1 (stop at the watermark)", got)
	}

	// 3rd run: p4 edited (v2, later), p6 added.
	f.pages = append([]fakePage{
		{"p6", "신규", "p2", "page", "2025-03-07T09:00:00.000Z", 1, `<p>새 문서</p>`},
		{"p4", "결제", "p2", "page", "2025-03-06T09:00:00.000Z", 2, `<p>결제 규칙 개정</p>`},
	}, append([]fakePage{f.pages[0]}, f.pages[2:]...)...)
	res = runSource(t, db, src.ID)
	if res.Inserted != 1 || res.Updated != 1 {
		t.Fatalf("3rd run = %+v, want 1 inserted, 1 updated", res)
	}
	if err := db.QueryRow(`SELECT body, version FROM raw_items WHERE external_id='p4'`).Scan(&body, &version); err != nil || version != "2" || body != "결제 규칙 개정" {
		t.Errorf("p4 = %q v%s, %v", body, version, err)
	}

	// 4th run: version equal on the boundary -> skipped again.
	res = runSource(t, db, src.ID)
	if res.Inserted+res.Updated != 0 {
		t.Fatalf("4th run = %+v", res)
	}
	if strings.Contains(logs.String(), token) {
		t.Error("token leaked into the log")
	}
}

func TestSinceLimitsFirstPull(t *testing.T) {
	f := &fakeConfluence{}
	f.fixture()
	srv := httptest.NewServer(f)
	defer srv.Close()
	db := openWS(t)
	cfg := map[string]any{"site": srv.URL, "email": "dev@example.com", "spaces": []string{"DOC"}, "since": "2025-03-04"}
	if _, err := db.Exec(`INSERT INTO credentials (id, kind, label, storage, ref, created_at) VALUES ('cred', 'atlassian', 't', 'env', 'X', 'now')`); err != nil {
		t.Fatal(err)
	}
	src, err := connector.AddSource(context.Background(), db, "ws", "confluence", "wiki", cfg, "cred")
	if err != nil {
		t.Fatal(err)
	}
	if res := runSource(t, db, src.ID); res.Inserted != 2 {
		t.Fatalf("run = %+v, want p5 and p4 only", res)
	}
}

func TestUnknownSpaceFailsWithoutToken(t *testing.T) {
	f := &fakeConfluence{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	db := openWS(t)
	cfg := map[string]any{"site": srv.URL, "email": "dev@example.com", "spaces": []string{"NOPE"}}
	if _, err := db.Exec(`INSERT INTO credentials (id, kind, label, storage, ref, created_at) VALUES ('cred', 'atlassian', 't', 'env', 'X', 'now')`); err != nil {
		t.Fatal(err)
	}
	src, err := connector.AddSource(context.Background(), db, "ws", "confluence", "wiki", cfg, "cred")
	if err != nil {
		t.Fatal(err)
	}
	_, err = connector.Run(context.Background(), db, src.ID, resolve)
	if err == nil || !strings.Contains(err.Error(), "NOPE") || strings.Contains(err.Error(), token) {
		t.Fatalf("err = %v", err)
	}
}

func TestTestReportsAccountAndSpaces(t *testing.T) {
	srv := httptest.NewServer(&fakeConfluence{})
	defer srv.Close()
	src := connector.Source{Kind: "confluence", Config: json.RawMessage(fmt.Sprintf(
		`{"site":%q,"email":"dev@example.com","spaces":["DOC","GONE"]}`, srv.URL))}
	c, err := connector.New(src, token)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := c.Test(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if scope.Account != "나" || scope.Items != 2 || len(scope.Warnings) != 1 || !strings.Contains(scope.Warnings[0], "GONE") {
		t.Fatalf("scope = %+v", scope)
	}
}
