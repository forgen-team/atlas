package bitbucket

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
	"slices"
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
	testToken = "ATATT3xFfGF0-test-token-value-1234567890"
	testUser  = "dev@example.com"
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

type fakePR struct {
	ID       int
	Updated  string
	State    string
	Comments int
	Merge    string
	Desc     string
}

// fakeServer is a Bitbucket Cloud look-alike for one workspace "ws".
type fakeServer struct {
	t   *testing.T
	srv *httptest.Server

	mu         sync.Mutex
	prs        map[string][]fakePR // repo → PRs
	throttle   int                 // next N requests answer 429
	retryAfter string
	scopes     string
	userStatus int
	authBad    bool
	queries    []string
	commentReq int
	pageCap    int
}

func newFake(t *testing.T) *fakeServer {
	f := &fakeServer{t: t, prs: map[string][]fakePR{}, userStatus: 200, scopes: "read:repository:bitbucket, read:pullrequest:bitbucket"}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func ts(minute int) string { return fmt.Sprintf("2026-09-01T10:%02d:00.000000+00:00", minute) }

func (f *fakeServer) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, p, ok := r.BasicAuth(); !ok || u != testUser || p != testToken {
		f.authBad = true
		http.Error(w, `{"error":{"message":"bad credentials"}}`, http.StatusUnauthorized)
		return
	}
	if f.throttle > 0 {
		f.throttle--
		w.Header().Set("Retry-After", f.retryAfter)
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return
	}
	w.Header().Set("X-OAuth-Scopes", f.scopes)
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.URL.Path == "/user":
		if f.userStatus != 200 {
			http.Error(w, `{"error":{"message":"no scope"}}`, f.userStatus)
			return
		}
		writeJSON(w, map[string]any{"display_name": "Dev One", "nickname": "dev1"})
	case len(parts) == 3 && parts[0] == "repositories":
		if _, ok := f.prs[parts[2]]; !ok {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, map[string]any{"full_name": parts[1] + "/" + parts[2]})
	case len(parts) == 4 && parts[3] == "pullrequests":
		f.listPRs(w, r, parts[2])
	case len(parts) == 6 && parts[5] == "comments":
		f.listComments(w, r, parts[2], parts[4])
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeServer) listPRs(w http.ResponseWriter, r *http.Request, repo string) {
	q := r.URL.Query()
	f.queries = append(f.queries, q.Get("q"))
	after := strings.TrimPrefix(q.Get("q"), "updated_on > ")
	pageLen, _ := strconv.Atoi(q.Get("pagelen"))
	if f.pageCap > 0 {
		pageLen = min(pageLen, f.pageCap)
	}
	var matching []fakePR
	for _, pr := range f.prs[repo] {
		if pr.Updated > after {
			matching = append(matching, pr)
		}
	}
	slices.SortFunc(matching, func(a, b fakePR) int { return strings.Compare(a.Updated, b.Updated) })
	out := map[string]any{}
	if len(matching) > pageLen {
		matching = matching[:pageLen]
		out["next"] = f.srv.URL + r.URL.Path + "?page=2"
	}
	values := make([]map[string]any, 0, len(matching))
	for _, pr := range matching {
		v := map[string]any{
			"id": pr.ID, "title": fmt.Sprintf("SHOP-%d fix %d", pr.ID, pr.ID), "description": pr.Desc, "state": pr.State,
			"comment_count": pr.Comments, "created_on": pr.Updated, "updated_on": pr.Updated,
			"author":       map[string]any{"display_name": "Dev One"},
			"source":       map[string]any{"branch": map[string]any{"name": fmt.Sprintf("feature/SHOP-%d", pr.ID)}},
			"destination":  map[string]any{"branch": map[string]any{"name": "develop"}},
			"participants": []map[string]any{{"approved": true, "user": map[string]any{"display_name": "Rev Two"}}},
			"links":        map[string]any{"html": map[string]any{"href": fmt.Sprintf("https://bitbucket.example/%s/pull-requests/%d", repo, pr.ID)}},
		}
		if pr.Merge != "" {
			v["merge_commit"] = map[string]any{"hash": pr.Merge}
		}
		values = append(values, v)
	}
	out["values"] = values
	writeJSON(w, out)
}

// listComments serves two comments per PR page so that "next" is followed.
func (f *fakeServer) listComments(w http.ResponseWriter, r *http.Request, repo, id string) {
	f.commentReq++
	n, _ := strconv.Atoi(id)
	var total int
	for _, pr := range f.prs[repo] {
		if pr.ID == n {
			total = pr.Comments
		}
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = max(page, 1)
	lo, hi := (page-1)*2, min(page*2, total)
	values := []map[string]any{}
	for i := lo; i < hi; i++ {
		c := map[string]any{"id": n*100 + i, "deleted": false, "created_on": ts(1), "updated_on": ts(2),
			"content": map[string]any{"raw": fmt.Sprintf("comment %d on %d", i, n)}, "user": map[string]any{"display_name": "Rev Two"}}
		if i == 0 {
			c["inline"] = map[string]any{"path": "src/a.go", "from": nil, "to": 12}
		}
		if i == 1 {
			c["parent"] = map[string]any{"id": n * 100}
		}
		values = append(values, c)
	}
	out := map[string]any{"values": values}
	if hi < total {
		out["next"] = fmt.Sprintf("%s%s?page=%d", f.srv.URL, r.URL.Path, page+1)
	}
	writeJSON(w, out)
}

func (f *fakeServer) config(repos ...string) map[string]any {
	return map[string]any{"workspace": "ws", "repos": repos, "username": testUser, "api_url": f.srv.URL, "since": "2026-01-01"}
}

func resolver() connector.SecretResolver {
	return func(context.Context, *sql.DB, string) (string, error) { return testToken, nil }
}

// runPull registers the kind (done by init) and pulls a source to the end.
func runPull(t *testing.T, db *sql.DB, srcID string) connector.UpsertResult {
	t.Helper()
	res, err := connector.Run(context.Background(), db, srcID, resolver())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func addSource(t *testing.T, db *sql.DB, cfg map[string]any) connector.Source {
	t.Helper()
	// connector.Run needs a credential id to call the resolver.
	if _, err := db.Exec(`INSERT INTO credentials (id, kind, label, storage, ref, created_at) VALUES ('cred1','bitbucket','t','env','X','2026-01-01T00:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	src, err := connector.AddSource(context.Background(), db, "ws1", Kind, "bb", cfg, "cred1")
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func count(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPaginationAndIncremental(t *testing.T) {
	f := newFake(t)
	f.prs["r1"] = []fakePR{
		{ID: 1, Updated: ts(1), State: "MERGED", Comments: 3, Merge: "abcdef123456", Desc: "one"},
		{ID: 2, Updated: ts(2), State: "OPEN", Comments: 0, Desc: "two"},
		{ID: 3, Updated: ts(3), State: "DECLINED", Comments: 1, Desc: "three"},
		{ID: 4, Updated: ts(4), State: "OPEN", Comments: 0, Desc: "four"},
		{ID: 5, Updated: ts(5), State: "MERGED", Comments: 0, Desc: "five"},
	}
	f.prs["r2"] = []fakePR{{ID: 1, Updated: ts(6), State: "OPEN", Desc: "other repo"}}
	db := openWS(t)
	cfg := f.config("r1", "r2")
	src := addSource(t, db, cfg)

	f.pageCap = 2 // production asks for 50 per page; the fake serves 2
	res := runPull(t, db, src.ID)
	if res.Inserted != 6+4 { // 6 PRs + 4 comments (3 on PR 1, 1 on PR 3)
		t.Fatalf("first run inserted %d, want 10: %+v", res.Inserted, res)
	}
	if n := count(t, db, `SELECT count(*) FROM raw_items WHERE kind='pr'`); n != 6 {
		t.Fatalf("pr rows = %d", n)
	}
	if n := count(t, db, `SELECT count(*) FROM raw_items WHERE kind='pr_comment' AND parent_external_id='r1#1'`); n != 3 {
		t.Fatalf("comments of r1#1 = %d (next link not followed?)", n)
	}
	var meta, body string
	if err := db.QueryRow(`SELECT meta_json, body FROM raw_items WHERE kind='pr' AND external_id='r1#1'`).Scan(&meta, &body); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(meta), &m); err != nil {
		t.Fatal(err)
	}
	if m["merge_commit"] != "abcdef123456" || m["state"] != "MERGED" || m["source_branch"] != "feature/SHOP-1" ||
		m["destination_branch"] != "develop" || m["author"] != "Dev One" || fmt.Sprint(m["approvers"]) != "[Rev Two]" {
		t.Fatalf("pr meta = %v", m)
	}
	if !strings.Contains(body, "merge_commit: abcdef123456") || !strings.HasSuffix(body, "one") {
		t.Fatalf("pr body = %q", body)
	}
	var inline string
	if err := db.QueryRow(`SELECT meta_json FROM raw_items WHERE external_id='r1#1/c100'`).Scan(&inline); err != nil || !strings.Contains(inline, `"path":"src/a.go"`) {
		t.Fatalf("inline meta = %q, %v", inline, err)
	}
	if err := db.QueryRow(`SELECT cursor FROM sources WHERE id=?`, src.ID).Scan(&inline); err != nil || !strings.Contains(inline, ts(5)) {
		t.Fatalf("cursor = %q, %v", inline, err)
	}

	// Second run: nothing new → nothing stored, no comment requests.
	f.commentReq = 0
	f.queries = nil
	res = runPull(t, db, src.ID)
	if res.Inserted != 0 || res.Updated != 0 || f.commentReq != 0 {
		t.Fatalf("second run %+v, comment requests %d", res, f.commentReq)
	}
	if f.queries[0] != "updated_on > "+ts(5) {
		t.Fatalf("second run asked %q", f.queries[0])
	}

	// Third run: one new PR and PR 2 merged (state change, same text).
	f.mu.Lock()
	f.prs["r1"][1] = fakePR{ID: 2, Updated: ts(8), State: "MERGED", Merge: "0123456789ab", Desc: "two"}
	f.prs["r1"] = append(f.prs["r1"], fakePR{ID: 6, Updated: ts(9), State: "OPEN", Comments: 2, Desc: "six"})
	f.mu.Unlock()
	res = runPull(t, db, src.ID)
	if res.Inserted != 1+2 || res.Updated != 1 {
		t.Fatalf("third run %+v, want 3 inserted (PR 6 + 2 comments) and 1 updated (PR 2)", res)
	}
}

func TestThrottleHonoursRetryAfter(t *testing.T) {
	f := newFake(t)
	f.prs["r1"] = []fakePR{{ID: 1, Updated: ts(1), State: "OPEN"}}
	f.throttle, f.retryAfter = 2, "7"
	c := fakeConnector(t, f, "r1")
	var slept []time.Duration
	c.api.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	// a fixed clock makes pauses deterministic
	now := time.Now()
	c.api.now = func() time.Time { return now }

	batch, _, err := c.Pull(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Items) != 1 || !batch.Done {
		t.Fatalf("batch = %+v", batch)
	}
	if got := c.api.throttled.Load(); got != 2 {
		t.Fatalf("throttled = %d", got)
	}
	if len(slept) != 2 || slept[0] != 7*time.Second || slept[1] != 7*time.Second {
		t.Fatalf("slept %v, want two waits of the Retry-After 7s", slept)
	}
}

func TestBackoffWithoutRetryAfter(t *testing.T) {
	now := time.Now()
	if d := retryAfter("", now, 1); d != time.Second {
		t.Errorf("attempt 1: %v", d)
	}
	if d := retryAfter("", now, 4); d != 8*time.Second {
		t.Errorf("attempt 4: %v", d)
	}
	if d := retryAfter("", now, 30); d != time.Minute {
		t.Errorf("cap: %v", d)
	}
	date := now.Add(30 * time.Second).UTC().Format(http.TimeFormat)
	if d := retryAfter(date, now, 1); d < 28*time.Second || d > 31*time.Second {
		t.Errorf("http-date: %v", d)
	}
}

func TestGivesUpAfterRepeatedThrottling(t *testing.T) {
	f := newFake(t)
	f.prs["r1"] = []fakePR{{ID: 1, Updated: ts(1)}}
	f.throttle, f.retryAfter = 1000, "1"
	c := fakeConnector(t, f, "r1")
	c.api.sleep = func(context.Context, time.Duration) error { return nil }
	if _, _, err := c.Pull(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("err = %v", err)
	}
	if got := c.api.throttled.Load(); got != maxThrottleRetries+1 {
		t.Fatalf("throttled = %d", got)
	}
}

func TestTokenNeverLeaks(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	f := newFake(t)
	f.prs["r1"] = []fakePR{{ID: 1, Updated: ts(1), State: "OPEN", Comments: 1, Desc: "d"}}
	f.throttle, f.retryAfter = 1, "0"
	db := openWS(t)
	src := addSource(t, db, f.config("r1"))
	runPull(t, db, src.ID)

	// wrong token: the error and the stored last_error must not carry it either
	cfg := f.config("r1")
	bad := addSource2(t, db, cfg)
	_, err := connector.Run(context.Background(), db, bad.ID, func(context.Context, *sql.DB, string) (string, error) { return testToken + "x", nil })
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("want a 401 error, got %v", err)
	}
	var lastErr string
	if err := db.QueryRow(`SELECT last_error FROM sources WHERE id=?`, bad.ID).Scan(&lastErr); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"log": logs.String(), "error": err.Error(), "last_error": lastErr} {
		if strings.Contains(text, testToken) || strings.Contains(text, "ATATT") {
			t.Errorf("%s contains the token: %q", name, text)
		}
	}
	if !strings.Contains(logs.String(), "429") {
		t.Errorf("expected the 429 to be logged: %q", logs.String())
	}
	var dump string
	if err := db.QueryRow(`SELECT group_concat(config_json) FROM sources`).Scan(&dump); err != nil || strings.Contains(dump, "ATATT") {
		t.Errorf("config_json holds the token: %v", err)
	}
	if n := count(t, db, `SELECT count(*) FROM raw_items WHERE body LIKE '%ATATT%' OR meta_json LIKE '%ATATT%'`); n != 0 {
		t.Errorf("raw_items hold the token")
	}
}

func addSource2(t *testing.T, db *sql.DB, cfg map[string]any) connector.Source {
	t.Helper()
	src, err := connector.AddSource(context.Background(), db, "ws1", Kind, "bb2", cfg, "cred1")
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func fakeConnector(t *testing.T, f *fakeServer, repos ...string) *Connector {
	t.Helper()
	raw, err := json.Marshal(f.config(repos...))
	if err != nil {
		t.Fatal(err)
	}
	c, err := newConnector(connector.Source{Config: raw}, testToken)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTestReportsScopesAndAccount(t *testing.T) {
	f := newFake(t)
	f.prs["r1"] = nil
	f.scopes = "read:repository:bitbucket, write:pullrequest:bitbucket, admin:repository:bitbucket"
	sc, err := fakeConnector(t, f, "r1").Test(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sc.Account != "Dev One" || sc.Items != 1 || len(sc.Granted) != 3 {
		t.Fatalf("scope = %+v", sc)
	}
	if len(sc.Warnings) != 1 || !strings.Contains(sc.Warnings[0], "write:pullrequest:bitbucket") || !strings.Contains(sc.Warnings[0], "admin:repository:bitbucket") {
		t.Fatalf("warnings = %v", sc.Warnings)
	}

	// /user without the scope is a warning, not a failure
	f.userStatus, f.scopes = 403, "read:repository:bitbucket, read:pullrequest:bitbucket"
	sc, err = fakeConnector(t, f, "r1").Test(context.Background())
	if err != nil || sc.Items != 1 || len(sc.Warnings) != 1 || strings.Contains(sc.Warnings[0], "쓰기") {
		t.Fatalf("403 on /user: %+v, %v", sc, err)
	}

	// an unknown repository fails and names it
	if _, err := fakeConnector(t, f, "missing").Test(context.Background()); err == nil || !strings.Contains(err.Error(), "ws/missing") {
		t.Fatalf("missing repo: %v", err)
	}
}

func TestDefaultSinceIs24Months(t *testing.T) {
	f := newFake(t)
	cfg := f.config("r1")
	delete(cfg, "since")
	raw, _ := json.Marshal(cfg)
	c, err := newConnector(connector.Source{Config: raw}, testToken)
	if err != nil {
		t.Fatal(err)
	}
	c.baseTime = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	if got := c.defaultSince(); got != "2024-11-25T12:00:00.000000+00:00" {
		t.Fatalf("default since = %s", got)
	}
}

func TestConfigAndCredentialValidation(t *testing.T) {
	cases := map[string]struct {
		cfg    string
		secret string
	}{
		"no workspace":      {`{"repos":["a"]}`, "u:t"},
		"plain http remote": {`{"workspace":"w","api_url":"http://example.com/2.0"}`, "u:t"},
		"bad since":         {`{"workspace":"w","since":"yesterday"}`, "u:t"},
		"no user":           {`{"workspace":"w"}`, "just-a-token"},
		"no secret":         {`{"workspace":"w","username":"u"}`, ""},
	}
	for name, tc := range cases {
		if _, err := newConnector(connector.Source{Config: json.RawMessage(tc.cfg)}, tc.secret); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	t.Setenv("BB_TEST_USER", "me@example.com")
	c, err := newConnector(connector.Source{Config: json.RawMessage(`{"workspace":"w","username_env":"BB_TEST_USER"}`)}, "tok")
	if err != nil || c.api.user != "me@example.com" || c.api.token != "tok" {
		t.Fatalf("username_env: %v", err)
	}
	c, err = newConnector(connector.Source{Config: json.RawMessage(`{"workspace":"w"}`)}, "a@b.c:tok")
	if err != nil || c.api.user != "a@b.c" || c.api.token != "tok" {
		t.Fatalf("email:token secret: %v", err)
	}
}

func TestRefusesLinksToOtherHosts(t *testing.T) {
	f := newFake(t)
	c := fakeConnector(t, f, "r1")
	var out map[string]any
	if err := c.api.getURL(context.Background(), "http://evil.example/steal", &out); err == nil {
		t.Fatal("followed a link to another host")
	}
}

func TestPrepareConfigFindsReposFromGitOrigins(t *testing.T) {
	db := openWS(t)
	ctx := context.Background()
	for i, origin := range []string{
		"git@bitbucket.org:acme-team/acme-auth-backend.git",
		"https://user@bitbucket.org/acme-team/acme-shop-backend.git",
		"git@bitbucket.org:other-team/not-ours.git",
		"git@github.com:acme-team/elsewhere.git",
		"",
	} {
		cfg, _ := json.Marshal(map[string]string{"path": "/x", "origin": origin})
		if _, err := db.Exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, 'ws1', 'git', ?, ?)`,
			fmt.Sprint("g", i), fmt.Sprint("g", i), string(cfg)); err != nil {
			t.Fatal(err)
		}
	}
	out, err := PrepareConfig(ctx, db, json.RawMessage(`{"workspace":"acme-team","username_env":"BITBUCKET_USERNAME"}`))
	if err != nil {
		t.Fatal(err)
	}
	var cfg Config
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Repos, []string{"acme-auth-backend", "acme-shop-backend"}) {
		t.Fatalf("repos = %v", cfg.Repos)
	}
	if _, err := PrepareConfig(ctx, db, json.RawMessage(`{"workspace":"nobody"}`)); err == nil {
		t.Fatal("want an error when no repository can be found")
	}
	kept, err := PrepareConfig(ctx, db, json.RawMessage(`{"workspace":"x","repos":["one"]}`))
	if err != nil || !strings.Contains(string(kept), `"one"`) {
		t.Fatalf("explicit repos: %s %v", kept, err)
	}
}
