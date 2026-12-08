package github

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	"github.com/forgen-team/atlas/internal/linkchain"
	"github.com/forgen-team/atlas/internal/store"
	wsmig "github.com/forgen-team/atlas/migrations/workspace"
)

// testToken has the shape of a classic PAT so the leak test can look for it
// (built at run time so no token-shaped literal sits in the source).
var testToken = "gh" + "p_" + strings.Repeat("T", 40)

// leaked is a token-shaped string written into a PR body by someone; it must
// be masked before it is stored.
var leaked = "gh" + "p_" + strings.Repeat("L", 40)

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

// entry is one issue or pull request of the fake repository.
type entry struct {
	N              int
	PR             bool
	Updated        int // minutes after 10:00
	State          string
	Merge          string // merge commit sha → merged
	Body           string
	Comments       int
	ReviewComments int
	Files          int
	Assignee       string
}

func ts(minute int) string { return fmt.Sprintf("2026-09-01T10:%02d:00Z", minute) }

// fakeGitHub is a GitHub Enterprise look-alike (REST v3 under /api/v3).
type fakeGitHub struct {
	t   *testing.T
	srv *httptest.Server

	mu         sync.Mutex
	repos      map[string][]entry // "owner/name" → entries
	pageCap    int
	throttle   int    // next N requests are rate limited
	limitKind  string // "primary" (403 + remaining 0 + reset) or "secondary" (429 + Retry-After)
	retryAfter string
	drained    bool // successful answers say X-RateLimit-Remaining: 0
	scopes     string
	resetAt    time.Time
	listQs     []string // since|page of every issues list request
	detailReq  int      // requests other than the issues list
	authBad    int
}

func newFake(t *testing.T) *fakeGitHub {
	f := &fakeGitHub{t: t, repos: map[string][]entry{}, pageCap: 100, limitKind: "primary", retryAfter: "7"}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+testToken {
		f.authBad++
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
		return
	}
	if f.throttle > 0 {
		f.throttle--
		if f.limitKind == "secondary" {
			w.Header().Set("Retry-After", f.retryAfter)
			w.WriteHeader(http.StatusTooManyRequests)
		} else {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(f.resetAt.Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
		}
		_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		return
	}
	if f.scopes != "" {
		w.Header().Set("X-OAuth-Scopes", f.scopes)
	}
	if f.drained {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(f.resetAt.Unix(), 10))
	} else {
		w.Header().Set("X-RateLimit-Remaining", "4999")
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/api/v3")
	if !ok {
		http.NotFound(w, r)
		return
	}
	p := strings.Split(strings.Trim(path, "/"), "/")
	if path == "/user" {
		writeJSON(w, map[string]any{"login": "dev1", "name": "Dev One"})
		return
	}
	if len(p) < 3 || p[0] != "repos" {
		http.NotFound(w, r)
		return
	}
	repo := p[1] + "/" + p[2]
	list, known := f.repos[repo]
	if !known {
		http.NotFound(w, r)
		return
	}
	rest := p[3:]
	switch {
	case len(rest) == 0:
		writeJSON(w, map[string]any{"full_name": repo})
	case len(rest) == 1 && rest[0] == "issues":
		f.listIssues(w, r, repo, list)
	case len(rest) == 3 && rest[0] == "issues" && rest[2] == "comments":
		f.detailReq++
		e := find(list, rest[1])
		f.page(w, r, e.Comments, func(i int) any {
			return map[string]any{"id": e.N*1000 + i, "body": fmt.Sprintf("talk %d on %d", i, e.N), "user": map[string]any{"login": "dev2"},
				"created_at": ts(1), "updated_at": ts(1), "html_url": "https://ghe.example/x"}
		})
	case len(rest) == 2 && rest[0] == "pulls":
		f.detailReq++
		writeJSON(w, pullJSON(find(list, rest[1])))
	case len(rest) == 3 && rest[0] == "pulls" && rest[2] == "reviews":
		f.detailReq++
		writeJSON(w, []map[string]any{
			{"id": 1, "user": map[string]any{"login": "rev1"}, "state": "APPROVED", "body": "LGTM", "submitted_at": ts(2)},
			{"id": 2, "user": map[string]any{"login": "rev2"}, "state": "CHANGES_REQUESTED", "body": "", "submitted_at": ts(2)},
			{"id": 3, "user": map[string]any{"login": "rev1"}, "state": "COMMENTED", "body": "", "submitted_at": ts(3)},
		})
	case len(rest) == 3 && rest[0] == "pulls" && rest[2] == "files":
		f.detailReq++
		e := find(list, rest[1])
		f.page(w, r, e.Files, func(i int) any { return map[string]any{"filename": fmt.Sprintf("src/f%d.ts", i), "status": "modified"} })
	case len(rest) == 3 && rest[0] == "pulls" && rest[2] == "comments":
		f.detailReq++
		e := find(list, rest[1])
		f.page(w, r, e.ReviewComments, func(i int) any {
			return map[string]any{"id": e.N*100 + i, "body": fmt.Sprintf("nit %d", i), "user": map[string]any{"login": "rev1"},
				"path": "src/pay.ts", "line": 12, "created_at": ts(2), "updated_at": ts(2)}
		})
	default:
		http.NotFound(w, r)
	}
}

func find(list []entry, num string) entry {
	n, _ := strconv.Atoi(num)
	for _, e := range list {
		if e.N == n {
			return e
		}
	}
	return entry{N: n}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// page serves items [0,total) by page/per_page with a Link header.
func (f *fakeGitHub) page(w http.ResponseWriter, r *http.Request, total int, item func(int) any) {
	q := r.URL.Query()
	per, _ := strconv.Atoi(q.Get("per_page"))
	per = min(max(per, 1), f.pageCap)
	pg := max(atoi(q.Get("page")), 1)
	lo, hi := min((pg-1)*per, total), min(pg*per, total)
	out := make([]any, 0, hi-lo)
	for i := lo; i < hi; i++ {
		out = append(out, item(i))
	}
	if hi < total {
		w.Header().Set("Link", fmt.Sprintf(`<%s%s?page=%d>; rel="next", <%s%s?page=99>; rel="last"`, f.srv.URL, r.URL.Path, pg+1, f.srv.URL, r.URL.Path))
	}
	writeJSON(w, out)
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

func (f *fakeGitHub) listIssues(w http.ResponseWriter, r *http.Request, repo string, list []entry) {
	q := r.URL.Query()
	if q.Get("state") != "all" || q.Get("sort") != "updated" || q.Get("direction") != "asc" {
		f.t.Errorf("issues query = %s", r.URL.RawQuery)
	}
	f.listQs = append(f.listQs, q.Get("since")+"|"+q.Get("page"))
	since, err := time.Parse(time.RFC3339, q.Get("since"))
	if err != nil {
		f.t.Errorf("since %q: %v", q.Get("since"), err)
	}
	var match []entry
	for _, e := range list {
		if u, _ := time.Parse(time.RFC3339, ts(e.Updated)); !u.Before(since) {
			match = append(match, e)
		}
	}
	slices.SortStableFunc(match, func(a, b entry) int { return a.Updated - b.Updated })
	f.page(w, r, len(match), func(i int) any { return issueJSON(repo, match[i]) })
}

func issueJSON(repo string, e entry) map[string]any {
	v := map[string]any{
		"number": e.N, "title": fmt.Sprintf("title %d", e.N), "body": e.Body, "state": orDefault(e.State, "open"),
		"html_url": fmt.Sprintf("https://ghe.example/%s/issues/%d", repo, e.N), "user": map[string]any{"login": "dev1"},
		"labels": []map[string]any{{"name": "policy"}}, "comments": e.Comments,
		"created_at": ts(0), "updated_at": ts(e.Updated),
	}
	if e.Assignee != "" {
		v["assignee"] = map[string]any{"login": e.Assignee}
		v["assignees"] = []map[string]any{{"login": e.Assignee}}
	}
	if e.PR {
		v["pull_request"] = map[string]any{"url": "x"}
	}
	return v
}

func pullJSON(e entry) map[string]any {
	v := map[string]any{
		"number": e.N, "title": fmt.Sprintf("title %d", e.N), "body": e.Body, "state": orDefault(e.State, "open"),
		"draft": false, "merged": e.Merge != "", "merge_commit_sha": orDefault(e.Merge, "test-merge-sha-not-real"),
		"html_url": fmt.Sprintf("https://ghe.example/pull/%d", e.N), "user": map[string]any{"login": "dev1"},
		"created_at": ts(0), "updated_at": ts(e.Updated),
		"head": map[string]any{"ref": fmt.Sprintf("feature/PAY-%d", e.N)}, "base": map[string]any{"ref": "main"},
		"requested_reviewers": []map[string]any{{"login": "rev3"}},
		"comments":            e.Comments, "review_comments": e.ReviewComments, "changed_files": e.Files, "additions": 3, "deletions": 1,
	}
	if e.Merge != "" {
		v["merged_at"] = ts(e.Updated)
		v["state"] = "closed"
	}
	return v
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (f *fakeGitHub) config(repos ...string) map[string]any {
	// a GitHub Enterprise base URL without a path: the API is <base>/api/v3
	return map[string]any{"repos": repos, "base_url": f.srv.URL, "since": "2026-01-01"}
}

func resolver() connector.SecretResolver {
	return func(context.Context, *sql.DB, string) (string, error) { return testToken, nil }
}

func addSource(t *testing.T, db *sql.DB, name string, cfg map[string]any) connector.Source {
	t.Helper()
	if _, err := db.Exec(`INSERT OR IGNORE INTO credentials (id, kind, label, storage, ref, created_at) VALUES ('cred1','github','t','env','GITHUB_TOKEN','2026-01-01T00:00:00.000Z')`); err != nil {
		t.Fatal(err)
	}
	src, err := connector.AddSource(context.Background(), db, "ws1", Kind, name, cfg, "cred1")
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func runPull(t *testing.T, db *sql.DB, srcID string) connector.UpsertResult {
	t.Helper()
	res, err := connector.Run(context.Background(), db, srcID, resolver())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return res
}

func count(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func meta(t *testing.T, db *sql.DB, kind, ext string) map[string]any {
	t.Helper()
	var raw string
	if err := db.QueryRow(`SELECT meta_json FROM raw_items WHERE kind=? AND external_id=?`, kind, ext).Scan(&raw); err != nil {
		t.Fatalf("%s %s: %v", kind, ext, err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func fixture(f *fakeGitHub) {
	f.repos["acme/app"] = []entry{
		{N: 1, PR: true, Updated: 1, Merge: "abcdef1234567890abcdef1234567890abcdef12", Body: "Closes #2 and fixes acme/lib#9\nPAY-7\n" + leaked,
			Comments: 3, ReviewComments: 2, Files: 5},
		{N: 2, Updated: 2, State: "closed", Body: "환불은 7일 이내 MAX_REFUND_DAYS", Comments: 1, Assignee: "dana"},
		{N: 3, PR: true, Updated: 3, Body: "draft work", Files: 1},
		{N: 4, Updated: 4, Body: "open question"},
		{N: 5, PR: true, Updated: 5, State: "closed", Body: "declined", Files: 7},
	}
	f.repos["acme/lib"] = []entry{{N: 9, Updated: 6, Body: "lib issue", Assignee: "eve"}}
}

func TestPullPRsIssuesPaginationAndIncremental(t *testing.T) {
	f := newFake(t)
	fixture(f)
	f.pageCap = 2 // production asks for 50 issues / 100 files per page; the fake serves 2
	db := openWS(t)
	src := addSource(t, db, "gh", f.config("acme/app", "acme/lib"))

	res := runPull(t, db, src.ID)
	byKind := func(kind string) int { return count(t, db, `SELECT count(*) FROM raw_items WHERE kind=?`, kind) }
	// PR 1: 3 conversation + 2 review comments + 1 review body; PR 3, 5: reviews only ("LGTM").
	if byKind("pr") != 3 || byKind("issue") != 3 || byKind("issue_comment") != 1 || byKind("pr_comment") != 3+2+3 {
		t.Fatalf("rows pr=%d issue=%d issue_comment=%d pr_comment=%d (%+v)", byKind("pr"), byKind("issue"), byKind("issue_comment"), byKind("pr_comment"), res)
	}

	pr := meta(t, db, "pr", "app#1")
	if pr["state"] != "MERGED" || pr["merge_commit"] != "abcdef1234567890abcdef1234567890abcdef12" || pr["repo"] != "app" ||
		pr["source_branch"] != "feature/PAY-1" || pr["author"] != "dev1" || fmt.Sprint(pr["approvers"]) != "[rev1]" ||
		fmt.Sprint(pr["reviewers"]) != "[rev1 rev2 rev3]" || fmt.Sprint(pr["linked_issues"]) != "[app#2 lib#9]" ||
		fmt.Sprint(pr["files"]) != "[src/f0.ts src/f1.ts src/f2.ts src/f3.ts src/f4.ts]" || pr["files_truncated"] != false {
		t.Fatalf("PR 1 meta = %v", pr)
	}
	if m := meta(t, db, "pr", "app#3"); m["state"] != "OPEN" || m["merge_commit"] != "" {
		t.Fatalf("open PR keeps no (test) merge commit: %v", m)
	}
	if m := meta(t, db, "pr", "app#5"); m["state"] != "CLOSED" || m["files_truncated"] != true || len(m["files"].([]any)) != 6 {
		t.Fatalf("closed PR / truncated files: %v", m)
	}
	is := meta(t, db, "issue", "app#2")
	if is["state"] != "closed" || is["status_category"] != "done" || is["assignee"] != "dana" || fmt.Sprint(is["labels"]) != "[policy]" {
		t.Fatalf("issue meta = %v", is)
	}
	var parent string
	if err := db.QueryRow(`SELECT parent_external_id FROM raw_items WHERE kind='issue_comment'`).Scan(&parent); err != nil || parent != "app#2" {
		t.Fatalf("issue comment parent = %q %v", parent, err)
	}
	if m := meta(t, db, "pr_comment", "app#1/rc100"); fmt.Sprint(m["inline"]) != "map[path:src/pay.ts to:12]" {
		t.Fatalf("inline review comment = %v", m)
	}

	// masking at collection time
	if n := count(t, db, `SELECT count(*) FROM raw_items WHERE body LIKE '%ghp_%' OR title LIKE '%ghp_%' OR meta_json LIKE '%ghp_%'`); n != 0 {
		t.Fatal("a token-shaped string was stored unmasked")
	}
	if res.Redactions == 0 {
		t.Fatalf("no redaction counted: %+v", res)
	}

	var cur string
	if err := db.QueryRow(`SELECT cursor FROM sources WHERE id=?`, src.ID).Scan(&cur); err != nil ||
		!strings.Contains(cur, `"acme/app":"`+ts(5)+`"`) || !strings.Contains(cur, `"acme/lib":"`+ts(6)+`"`) {
		t.Fatalf("cursor = %q %v", cur, err)
	}

	// Second run: the list asks from one second before the stored newest
	// update; only the boundary items come back, and they are unchanged.
	f.listQs, f.detailReq = nil, 0
	res = runPull(t, db, src.ID)
	if res.Inserted != 0 || res.Updated != 0 {
		t.Fatalf("second run %+v", res)
	}
	if f.listQs[0] != "2026-09-01T10:04:59Z|1" {
		t.Fatalf("second run asked %v", f.listQs)
	}
	if f.detailReq > 5 { // PR 5 again: pull + reviews + 3 pages of files
		t.Fatalf("second run made %d detail requests", f.detailReq)
	}

	// Third run: issue 4 closed and reassigned, a new PR merged.
	f.mu.Lock()
	f.repos["acme/app"][3] = entry{N: 4, Updated: 8, State: "closed", Body: "open question", Assignee: "dana"}
	f.repos["acme/app"] = append(f.repos["acme/app"], entry{N: 6, PR: true, Updated: 9, Merge: "0123456789abcdef0123456789abcdef01234567", Body: "Resolves #4"})
	f.mu.Unlock()
	res = runPull(t, db, src.ID)
	if res.Inserted != 2 || res.Updated != 1 { // PR 6 + its review body; issue 4
		t.Fatalf("third run %+v", res)
	}
	if m := meta(t, db, "issue", "app#4"); m["status_category"] != "done" || m["assignee"] != "dana" {
		t.Fatalf("issue 4 after close = %v", m)
	}
}

func TestSameSecondPageIsWalkedByPageNumber(t *testing.T) {
	f := newFake(t)
	for n := 1; n <= 5; n++ {
		f.repos["acme/app"] = append(f.repos["acme/app"], entry{N: n, Updated: 3})
	}
	f.pageCap = 2
	db := openWS(t)
	src := addSource(t, db, "gh", f.config("acme/app"))
	res := runPull(t, db, src.ID)
	if res.Inserted != 5 {
		t.Fatalf("inserted %d of 5 issues sharing one updated_at (%v)", res.Inserted, f.listQs)
	}
	// page 1 moves the cursor to 10:03; then the same second is walked by page
	want := []string{"2025-12-31T23:59:59Z|1", "2026-09-01T10:02:59Z|1", "2026-09-01T10:02:59Z|2", "2026-09-01T10:02:59Z|3"}
	if !slices.Equal(f.listQs, want) {
		t.Fatalf("list requests %v, want %v", f.listQs, want)
	}
}

func fakeConnector(t *testing.T, f *fakeGitHub, repos ...string) *Connector {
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

func TestPrimaryRateLimitWaitsForReset(t *testing.T) {
	f := newFake(t)
	f.repos["acme/app"] = []entry{{N: 1, Updated: 1}}
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	f.throttle, f.resetAt = 2, now.Add(90*time.Second)
	c := fakeConnector(t, f, "acme/app")
	var slept []time.Duration
	c.api.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	c.api.now = func() time.Time { return now }
	batch, _, err := c.Pull(context.Background(), "")
	if err != nil || len(batch.Items) != 1 || !batch.Done {
		t.Fatalf("batch %+v, %v", batch, err)
	}
	if c.api.throttled.Load() != 2 || len(slept) != 2 || slept[0] != 91*time.Second {
		t.Fatalf("throttled %d, slept %v (want the reset + 1s)", c.api.throttled.Load(), slept)
	}
}

func TestSecondaryRateLimitHonoursRetryAfter(t *testing.T) {
	f := newFake(t)
	f.repos["acme/app"] = []entry{{N: 1, Updated: 1}}
	f.throttle, f.limitKind = 1, "secondary"
	c := fakeConnector(t, f, "acme/app")
	var slept []time.Duration
	c.api.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	now := time.Now()
	c.api.now = func() time.Time { return now }
	if _, _, err := c.Pull(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if len(slept) != 1 || slept[0] != 7*time.Second {
		t.Fatalf("slept %v, want Retry-After 7s", slept)
	}
}

func TestDrainedWindowPausesBeforeNextRequest(t *testing.T) {
	f := newFake(t)
	f.repos["acme/app"] = []entry{{N: 1, Updated: 1, Comments: 1}}
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	f.drained, f.resetAt = true, now.Add(30*time.Second)
	c := fakeConnector(t, f, "acme/app")
	var slept []time.Duration
	c.api.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	c.api.now = func() time.Time { return now }
	if _, _, err := c.Pull(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if c.api.throttled.Load() != 0 || len(slept) == 0 || slept[0] != 31*time.Second {
		t.Fatalf("throttled %d, slept %v: want a pause before the comments request, no 403", c.api.throttled.Load(), slept)
	}
}

func TestLongResetFailsAndKeepsCursor(t *testing.T) {
	f := newFake(t)
	f.repos["acme/app"] = []entry{{N: 1, Updated: 1}}
	f.throttle, f.resetAt = 1, time.Now().Add(50*time.Minute)
	db := openWS(t)
	src := addSource(t, db, "gh", f.config("acme/app"))
	_, err := connector.Run(context.Background(), db, src.ID, resolver())
	if err == nil || !strings.Contains(err.Error(), "rate limit resets in") {
		t.Fatalf("err = %v", err)
	}
	var lastErr sql.NullString
	var cur sql.NullString
	if err := db.QueryRow(`SELECT last_error, cursor FROM sources WHERE id=?`, src.ID).Scan(&lastErr, &cur); err != nil || !lastErr.Valid || cur.Valid {
		t.Fatalf("last_error %v cursor %v (%v)", lastErr, cur, err)
	}
	runPull(t, db, src.ID) // the window passed (throttle used up): the same pull succeeds
}

func TestGivesUpAfterRepeatedThrottling(t *testing.T) {
	f := newFake(t)
	f.repos["acme/app"] = []entry{{N: 1, Updated: 1}}
	f.throttle, f.limitKind = 1000, "secondary"
	c := fakeConnector(t, f, "acme/app")
	c.api.sleep = func(context.Context, time.Duration) error { return nil }
	if _, _, err := c.Pull(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("err = %v", err)
	}
	if got := c.api.throttled.Load(); got != maxThrottleRetries+1 {
		t.Fatalf("throttled = %d", got)
	}
}

func TestServerErrorsAreRetried(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		writeJSON(w, map[string]any{"login": "dev1"})
	}))
	t.Cleanup(srv.Close)
	c, err := newConnector(connector.Source{Config: json.RawMessage(`{"repos":["a/b"],"base_url":"` + srv.URL + `/api/v3"}`)}, testToken)
	if err != nil {
		t.Fatal(err)
	}
	c.api.sleep = func(context.Context, time.Duration) error { return nil }
	var me struct{ Login string }
	if _, err := c.api.getJSON(context.Background(), "/user", nil, &me); err != nil || me.Login != "dev1" || calls != 3 {
		t.Fatalf("login %q calls %d err %v", me.Login, calls, err)
	}
}

func TestTokenNeverLeaks(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	f := newFake(t)
	fixture(f)
	f.throttle, f.limitKind, f.retryAfter = 1, "secondary", "0"
	db := openWS(t)
	src := addSource(t, db, "gh", f.config("acme/app"))
	runPull(t, db, src.ID)

	bad := addSource(t, db, "gh2", f.config("acme/app"))
	_, err := connector.Run(context.Background(), db, bad.ID, func(context.Context, *sql.DB, string) (string, error) { return testToken + "x", nil })
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("want a 401, got %v", err)
	}
	var lastErr, dump string
	if err := db.QueryRow(`SELECT last_error FROM sources WHERE id=?`, bad.ID).Scan(&lastErr); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT group_concat(config_json) || group_concat(COALESCE(cursor,'')) FROM sources`).Scan(&dump); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"log": logs.String(), "error": err.Error(), "last_error": lastErr, "sources": dump} {
		if strings.Contains(text, "ghp_") {
			t.Errorf("%s contains a token: %q", name, text)
		}
	}
}

func TestTestReportsAccountScopesAndRepos(t *testing.T) {
	f := newFake(t)
	f.repos["acme/app"] = nil
	f.scopes = "repo, read:org"
	sc, err := fakeConnector(t, f, "acme/app").Test(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sc.Account != "dev1" || sc.Items != 1 || len(sc.Granted) != 2 || len(sc.Warnings) != 1 || !strings.Contains(sc.Warnings[0], "repo") {
		t.Fatalf("scope = %+v", sc)
	}
	f.scopes = "" // fine-grained token: no header, no warning
	if sc, err = fakeConnector(t, f, "acme/app").Test(context.Background()); err != nil || len(sc.Warnings) != 0 || len(sc.Granted) != 0 {
		t.Fatalf("fine-grained: %+v %v", sc, err)
	}
	if _, err := fakeConnector(t, f, "acme/missing").Test(context.Background()); err == nil || !strings.Contains(err.Error(), "acme/missing") {
		t.Fatalf("missing repo: %v", err)
	}
}

func TestAPIBase(t *testing.T) {
	for in, want := range map[string]string{
		"":                                 "https://api.github.com",
		"https://github.com":               "https://api.github.com",
		"https://github.com/":              "https://api.github.com",
		"https://api.github.com":           "https://api.github.com",
		"https://ghe.example.com":          "https://ghe.example.com/api/v3",
		"https://ghe.example.com/api/v3/":  "https://ghe.example.com/api/v3",
		"http://127.0.0.1:8080":            "http://127.0.0.1:8080/api/v3",
		"https://user:pw@ghe.example.com/": "https://ghe.example.com/api/v3",
	} {
		u, err := APIBase(in)
		if err != nil || u.String() != want {
			t.Errorf("APIBase(%q) = %v, %v; want %s", in, u, err, want)
		}
	}
	for _, bad := range []string{"http://ghe.example.com", "not a url", "ftp://x"} {
		if _, err := APIBase(bad); err == nil {
			t.Errorf("APIBase(%q): want an error", bad)
		}
	}
}

func TestConfigValidation(t *testing.T) {
	for name, cfg := range map[string]string{
		"no repos":    `{}`,
		"bare name":   `{"repos":["app"]}`,
		"three parts": `{"repos":["a/b/c"]}`,
		"bad since":   `{"repos":["a/b"],"since":"yesterday"}`,
		"plain http":  `{"repos":["a/b"],"base_url":"http://ghe.example.com"}`,
	} {
		if _, err := newConnector(connector.Source{Config: json.RawMessage(cfg)}, "tok"); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := newConnector(connector.Source{Config: json.RawMessage(`{"repos":["a/b"]}`)}, " "); err == nil {
		t.Error("empty token: want an error")
	}
}

func TestDefaultSinceIs24Months(t *testing.T) {
	c, err := newConnector(connector.Source{Config: json.RawMessage(`{"repos":["a/b"]}`)}, "tok")
	if err != nil {
		t.Fatal(err)
	}
	c.baseTime = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	if got := c.defaultSince().Format(time.RFC3339); got != "2024-11-25T12:00:00Z" {
		t.Fatalf("default since = %s", got)
	}
}

func TestGHKindUsesGHLogin(t *testing.T) {
	f := newFake(t)
	f.repos["acme/app"] = []entry{{N: 1, Updated: 1}}
	var hosts []string
	orig := ghToken
	t.Cleanup(func() { ghToken = orig })
	ghToken = func(_ context.Context, host string) (string, error) {
		hosts = append(hosts, host)
		return testToken, nil
	}

	db := openWS(t)
	src, err := connector.AddSource(context.Background(), db, "ws1", KindGH, "gh", f.config("acme/app"), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := connector.Run(context.Background(), db, src.ID, nil); err != nil {
		t.Fatal(err)
	}
	if count(t, db, `SELECT count(*) FROM raw_items WHERE kind='issue'`) != 1 || len(hosts) != 1 || hosts[0] != strings.TrimPrefix(f.srv.URL, "http://") {
		t.Fatalf("hosts %v", hosts)
	}

	ghToken = func(context.Context, string) (string, error) { return "", errors.New("not logged in") }
	if _, err := connector.Run(context.Background(), db, src.ID, nil); err == nil || !strings.Contains(err.Error(), "gh auth login") {
		t.Fatalf("logged out: %v", err)
	}
}

func TestLinkedIssues(t *testing.T) {
	text := "Fixes #12, closes acme/lib#3. resolved: https://github.com/acme/web/issues/44\nfixes #12 again; see #99 (not closing); prefix#5"
	if got := LinkedIssues("acme/app", text); !slices.Equal(got, []string{"app#12", "lib#3", "web#44"}) {
		t.Fatalf("linked = %v", got)
	}
}

func TestPrepareConfigFindsReposFromGitOrigins(t *testing.T) {
	db := openWS(t)
	ctx := context.Background()
	for i, origin := range []string{
		"git@github.com:acme/app.git",
		"https://github.com/acme/web",
		"ssh://git@ghe.example.com/team/internal.git",
		"git@bitbucket.org:acme/other.git",
		"",
	} {
		cfg, _ := json.Marshal(map[string]string{"path": "/x", "origin": origin})
		if _, err := db.Exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, 'ws1', 'git', ?, ?)`,
			fmt.Sprint("g", i), fmt.Sprint("g", i), string(cfg)); err != nil {
			t.Fatal(err)
		}
	}
	out, err := PrepareConfig(ctx, db, json.RawMessage(`{}`))
	if err != nil || !strings.Contains(string(out), `"repos":["acme/app","acme/web"]`) {
		t.Fatalf("github.com: %s %v", out, err)
	}
	out, err = PrepareConfig(ctx, db, json.RawMessage(`{"base_url":"https://ghe.example.com"}`))
	if err != nil || !strings.Contains(string(out), `"repos":["team/internal"]`) {
		t.Fatalf("enterprise: %s %v", out, err)
	}
	if _, err := PrepareConfig(ctx, db, json.RawMessage(`{"base_url":"https://nowhere.example"}`)); err == nil {
		t.Fatal("want an error when no repository can be found")
	}
	if _, err := PrepareConfig(ctx, db, json.RawMessage(`{"repos":["bad"]}`)); err == nil {
		t.Fatal("want an error for a repo without owner")
	}
}

// TestLinkChainUsesGitHubPRs: a GitHub PR is linked to its merge commit in
// the git source of the same repository (so audit's impact, co-change and
// owner checks see it like a Bitbucket PR), to the issues it closes and to
// Jira keys; a squash commit "(#3)" references the PR.
func TestLinkChainUsesGitHubPRs(t *testing.T) {
	f := newFake(t)
	fixture(f)
	db := openWS(t)
	src := addSource(t, db, "gh", f.config("acme/app"))
	runPull(t, db, src.ID)
	gitCfg, _ := json.Marshal(map[string]string{"path": t.TempDir(), "origin": "git@github.com:acme/app.git"})
	if _, err := db.Exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('G1', 'ws1', 'git', 'app', ?)`, string(gitCfg)); err != nil {
		t.Fatal(err)
	}
	for sha, msg := range map[string]string{
		"abcdef1234567890abcdef1234567890abcdef12": "Merge pull request #1 from acme/feature/PAY-1",
		"1111111111111111111111111111111111111111": "draft work (#3)",
	} {
		if _, err := db.Exec(`INSERT INTO commits (sha, source_id, authored_at, message, is_merge, files_changed) VALUES (?, 'G1', '2026-09-01T00:00:00Z', ?, 1, 0)`, sha, msg); err != nil {
			t.Fatal(err)
		}
	}
	res, err := linkchain.Run(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if res.MergeLinked != 1 || res.CommitLinks < 2 {
		t.Fatalf("linkchain %+v", res)
	}
	var prID string
	if err := db.QueryRow(`SELECT id FROM raw_items WHERE kind='pr' AND external_id='app#1'`).Scan(&prID); err != nil {
		t.Fatal(err)
	}
	keys := []string{}
	rows, err := db.Query(`SELECT to_id FROM links WHERE from_kind='pr' AND from_id=? AND to_kind='issue_key' ORDER BY to_id`, prID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k string
		_ = rows.Scan(&k)
		keys = append(keys, k)
	}
	rows.Close()
	if !slices.Equal(keys, []string{"PAY-1", "PAY-7", "app#2", "lib#9"}) {
		t.Fatalf("issue keys of PR 1 = %v", keys)
	}
	if n := count(t, db, `SELECT count(*) FROM links WHERE from_kind='pr' AND from_id=? AND to_kind='commit' AND to_id='G1:abcdef1234567890abcdef1234567890abcdef12'`, prID); n != 1 {
		t.Fatal("PR 1 not linked to its merge commit")
	}
	// the closed issue is found under the linked key (narrate chain, audit assignees)
	if n := count(t, db, `SELECT count(*) FROM raw_items WHERE kind='issue' AND external_id='app#2' AND json_extract(meta_json,'$.assignee')='dana'`); n != 1 {
		t.Fatal("linked issue not found by its key")
	}
}
