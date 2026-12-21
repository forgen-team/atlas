//go:build witems

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/collector"
	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/workspace"
)

// recorder sits between the Mac and the Witems app and keeps what the Mac called.
type recorder struct {
	mu     sync.Mutex
	calls  []string
	stages []string
}

func (r *recorder) take() ([]string, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, s := r.calls, r.stages
	r.calls, r.stages = nil, nil
	return c, s
}

func recordingProxy(t *testing.T, target string) (*httptest.Server, *recorder) {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	rec := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var rep collector.Report
		rec.mu.Lock()
		rec.calls = append(rec.calls, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/v1/collect/report" && json.Unmarshal(body, &rep) == nil && rep.Stage != nil {
			rec.stages = append(rec.stages, rep.Stage.Stage)
		}
		rec.mu.Unlock()
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func count(list []string, want string) int {
	n := 0
	for _, s := range list {
		if s == want {
			n++
		}
	}
	return n
}

// TestCollectorRequests: the 5-minute job only asks for requests; once an
// hour it does the rest (folder list, plan, the daily rule). A request runs
// its workspace at once, past the daily rule, telling 받음 → 수집 → 분석 →
// 올림, and the last stage removes the request.
func TestCollectorRequests(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir()}
	app, err := openApp(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	m := workspace.NewManager(cfg.DataDir, app, jobHandlers(cfg.DataDir), 2)
	t.Cleanup(func() { _ = m.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	old := auditPoll
	auditPoll = 20 * time.Millisecond
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	collectorNow = func() time.Time { return now }
	t.Cleanup(func() { auditPoll = old; collectorNow = time.Now })
	t.Setenv("WITEMS_INTERNAL_TOKEN", "")

	root := t.TempDir()
	api := gitRepo(t, filepath.Join(root, "market", "api"))
	srv := witemsServer(t)
	token := linkMac(t, srv, m)
	proxy, rec := recordingProxy(t, srv.URL)
	if err := collector.Save(collector.Path(cfg.DataDir), collector.Config{Target: proxy.URL, Token: token, Roots: []string{root}}); err != nil {
		t.Fatal(err)
	}
	status, body := callBody(t, http.MethodPost, srv.URL+"/v1/collection/workspaces", "owner", `{"name":"마켓"}`)
	var plan struct{ ID string }
	if status != http.StatusCreated || json.Unmarshal([]byte(body), &plan) != nil {
		t.Fatalf("create: %d %s", status, body)
	}
	in, _ := json.Marshal(map[string]any{"name": "마켓", "repos": []string{api}, "sources": []any{}})
	if status, body := callBody(t, http.MethodPut, srv.URL+"/v1/collection/workspaces/"+plan.ID, "owner", string(in)); status != http.StatusOK {
		t.Fatalf("pick: %d %s", status, body)
	}
	run := func() string {
		t.Helper()
		var out bytes.Buffer
		if err := collectorCLI(ctx, m, []string{"--if-due"}, &out); err != nil {
			t.Fatalf("run at %s: %v\n%s", now.Format(time.Kitchen), err, out.String())
		}
		return out.String()
	}

	// 09:00 first wake: the whole run, the workspace is collected (never ran)
	if out := run(); !strings.Contains(out, "올렸습니다") {
		t.Fatalf("first run:\n%s", out)
	}
	calls, stages := rec.take()
	if count(calls, "GET /v1/collect/requests") != 1 || count(calls, "POST /v1/collect/inventory") != 1 || len(stages) != 0 {
		t.Fatalf("first run calls %v stages %v", calls, stages)
	}

	// 09:05: nothing requested, the hour is not over — one GET and nothing else
	now = now.Add(5 * time.Minute)
	if out := run(); out != "" {
		t.Fatalf("5-minute wake printed:\n%s", out)
	}
	if calls, _ := rec.take(); strings.Join(calls, ",") != "GET /v1/collect/requests" {
		t.Fatalf("5-minute wake calls %v", calls)
	}

	// the owner presses 지금 모으기; 09:10: collected now although the daily run was at 09:00
	if status, body := callBody(t, http.MethodPost, srv.URL+"/v1/collection/workspaces/"+plan.ID+"/collect-now", "owner", ""); status != http.StatusAccepted {
		t.Fatalf("collect-now: %d %s", status, body)
	}
	now = now.Add(5 * time.Minute)
	if out := run(); !strings.Contains(out, "마켓: 수집 → 자동 점검 → 전체 사본 올리기") {
		t.Fatalf("requested run:\n%s", out)
	}
	if _, stages := rec.take(); strings.Join(stages, ",") != "received,collect,analyze,upload,done" {
		t.Fatalf("stages %v", stages)
	}
	status, body = callBody(t, http.MethodGet, srv.URL+"/v1/collection", "owner", "")
	var got struct {
		Workspaces []struct {
			Request *struct{ ID string } `json:"request"`
			Run     *collector.Run       `json:"run"`
		} `json:"workspaces"`
		Check struct{ Recent bool } `json:"requestCheck"`
	}
	if status != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil || len(got.Workspaces) != 1 {
		t.Fatalf("collection: %d %s", status, body)
	}
	if w := got.Workspaces[0]; w.Request != nil || w.Run == nil || w.Run.At != "2026-11-30T09:10:00.000Z" || !got.Check.Recent {
		t.Fatalf("after the requested run: %s", body)
	}

	// 10:05: still within the hour of the requested run (it sent the folder list too)
	now = now.Add(55 * time.Minute)
	if out := run(); out != "" {
		t.Fatalf("wake within the hour printed:\n%s", out)
	}
	// 10:10: the hourly part again — folder list and plan, but not due for the day
	now = now.Add(5 * time.Minute)
	if out := run(); !strings.Contains(out, "저장소 1개 목록") || strings.Contains(out, "올렸습니다") {
		t.Fatalf("hourly run:\n%s", out)
	}
}

// TestPendingRequestsOlderServer: a Witems app without the requests path
// (404) or one that fails counts as no request; the daily rule goes on.
func TestPendingRequestsOlderServer(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		got, impactReqs := pendingRequests(context.Background(), &collector.Client{Config: collector.Config{Target: srv.URL, Token: "atc_x"}})
		srv.Close()
		if got != nil || impactReqs != nil {
			t.Fatalf("%d: %v %v", status, got, impactReqs)
		}
	}
}
