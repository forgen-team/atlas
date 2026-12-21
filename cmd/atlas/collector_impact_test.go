//go:build witems

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/collector"
	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/workspace"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// TestCollectorImpactRequests: the whole 영향 분석 요청 path. The Mac sends
// its folders with their branches; the Witems branch picker of the copy reads
// them. The owner asks for a branch impact (the copy itself refuses a diff,
// it has no repository); the next 5-minute wake analyses it with the Mac's
// git — 받음 → 분석 → 올림 — and the run is on the server under the Mac's id.
// After the next full copy replaces the server workspace the run is still there.
func TestCollectorImpactRequests(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir()}
	app, err := openApp(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	m := workspace.NewManager(cfg.DataDir, app, jobHandlers(cfg.DataDir), 2)
	t.Cleanup(func() { _ = m.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	old := auditPoll
	auditPoll = 20 * time.Millisecond
	now := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	collectorNow = func() time.Time { return now }
	t.Cleanup(func() { auditPoll = old; collectorNow = time.Now })
	t.Setenv("WITEMS_INTERNAL_TOKEN", "")

	// a repository whose feature/x changes pay.ts (imported by order.ts) on top of the collected main line
	root := t.TempDir()
	api := gitRepo(t, filepath.Join(root, "market", "api"))
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(api, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pay.ts", "export function pay(n: number) { return n * 2 }\n")
	write("order.ts", "import { pay } from './pay'\nexport function order() { return pay(1) }\n")
	gitIn(t, api, "add", "-A")
	gitIn(t, api, "commit", "-q", "-m", "pay")
	base := gitIn(t, api, "rev-parse", "--abbrev-ref", "HEAD")
	gitIn(t, api, "checkout", "-q", "-b", "feature/x")
	write("pay.ts", "export function pay(n: number) { return n * 3 }\n")
	gitIn(t, api, "commit", "-q", "-am", "pay more")
	gitIn(t, api, "checkout", "-q", base)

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
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := collectorCLI(ctx, m, args, &out); err != nil {
			t.Fatalf("run at %s: %v\n%s", now.Format(time.Kitchen), err, out.String())
		}
		return out.String()
	}
	if out := run("--if-due"); !strings.Contains(out, "올렸습니다") {
		t.Fatalf("first run:\n%s", out)
	}
	rec.take()
	macWS, err := m.Open(ctx, "마켓")
	if err != nil {
		t.Fatal(err)
	}
	wsURL := srv.URL + "/v1/workspaces/" + macWS.ID

	// the copy's branch picker: the Mac's branches of that folder
	status, body = callBody(t, http.MethodGet, wsURL+"/sources", "owner", "")
	var sources struct{ Sources []struct{ ID, Kind string } }
	if status != http.StatusOK || json.Unmarshal([]byte(body), &sources) != nil || len(sources.Sources) != 1 {
		t.Fatalf("sources: %d %s", status, body)
	}
	source := sources.Sources[0].ID
	status, body = callBody(t, http.MethodGet, wsURL+"/impact/branches?source="+source, "owner", "")
	if status != http.StatusOK || !strings.Contains(body, `"feature/x"`) || !strings.Contains(body, `"`+base+`"`) || !strings.Contains(body, `"fromMac":true`) {
		t.Fatalf("copy branches: %d %s", status, body)
	}

	// the copy refuses to run a diff itself; the owner asks the Mac
	diff := `{"kind":"diff","source":"` + source + `","base":"` + base + `","head":"feature/x"}`
	if status, body := callBody(t, http.MethodPost, wsURL+"/impact", "owner", diff); status != http.StatusForbidden || !strings.Contains(body, "NO_REPOSITORY") {
		t.Fatalf("diff on the copy: %d %s", status, body)
	}
	status, body = callBody(t, http.MethodPost, srv.URL+"/v1/impact-requests", "owner", `{"workspaceId":"`+macWS.ID+`","input":`+diff+`}`)
	var asked struct{ Request struct{ ID, Stage string } }
	if status != http.StatusAccepted || json.Unmarshal([]byte(body), &asked) != nil || asked.Request.Stage != "requested" {
		t.Fatalf("request: %d %s", status, body)
	}
	// 변경 영향 묻기 with the same branch attached joins that request and waits for the Mac
	status, body = callBody(t, http.MethodPost, wsURL+"/impact/ask", "owner", `{"question":"이 브랜치에서 내가 한 게 어디에 영향이 가?","attach":`+diff+`}`)
	var turn struct{ Turn struct{ ThreadID, RequestID, State string } }
	if status != http.StatusAccepted || json.Unmarshal([]byte(body), &turn) != nil || turn.Turn.State != "mac" || turn.Turn.RequestID != asked.Request.ID {
		t.Fatalf("ask with a branch: %d %s", status, body)
	}

	// 09:05: the 5-minute wake answers it at once (the hour is not over: nothing else runs)
	now = now.Add(5 * time.Minute)
	if out := run("--if-due"); !strings.Contains(out, "Witems 에서 요청한 영향 분석") || !strings.Contains(out, "영향 분석 결과") {
		t.Fatalf("impact wake:\n%s", out)
	}
	calls, _ := rec.take()
	reqPath := "/v1/collect/impact/" + asked.Request.ID
	if count(calls, "POST "+reqPath+"/stage") != 3 || count(calls, "PUT "+reqPath+"/run") != 1 || count(calls, "POST /v1/collect/inventory") != 0 {
		t.Fatalf("impact wake calls %v", calls)
	}
	status, body = callBody(t, http.MethodGet, srv.URL+"/v1/impact-requests?workspace="+macWS.ID, "owner", "")
	var list struct {
		Requests []struct{ ID, Stage, RunID string }
		Check    struct{ Recent bool }
	}
	if status != http.StatusOK || json.Unmarshal([]byte(body), &list) != nil || len(list.Requests) != 1 || list.Requests[0].Stage != "done" || list.Requests[0].RunID == "" || !list.Check.Recent {
		t.Fatalf("after the wake: %d %s", status, body)
	}
	runID := list.Requests[0].RunID
	checkRun := func(when string) {
		t.Helper()
		status, body := callBody(t, http.MethodGet, wsURL+"/impact/runs/"+runID, "owner", "")
		var got struct {
			State string
			Graph struct {
				Seeds []struct{ Path string }
				Diff  struct{ Head string }
			}
		}
		if status != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil || got.State != "done" || got.Graph.Diff.Head != "feature/x" ||
			len(got.Graph.Seeds) == 0 || !strings.Contains(body, "pay.ts") {
			t.Fatalf("%s: run %d %s", when, status, body)
		}
	}
	checkRun("after the wake")
	// the copy answers on the Mac's run (no AI provider on this copy: the analysis and the reason)
	waitTurn := func(threadID string) string {
		t.Helper()
		for range 200 {
			status, body := callBody(t, http.MethodGet, wsURL+"/impact/threads/"+threadID, "owner", "")
			var th struct {
				Turns []struct {
					State, RunID string
					Answer       *struct{ Status string }
				}
			}
			if status != http.StatusOK || json.Unmarshal([]byte(body), &th) != nil || len(th.Turns) == 0 {
				t.Fatalf("thread: %d %s", status, body)
			}
			last := th.Turns[len(th.Turns)-1]
			if last.State == "done" || last.State == "failed" {
				if last.Answer == nil {
					t.Fatalf("turn without an answer: %s", body)
				}
				return last.State + " " + last.RunID + " " + last.Answer.Status
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("the turn did not finish")
		return ""
	}
	if got := waitTurn(turn.Turn.ThreadID); got != "done "+runID+" disabled" {
		t.Fatalf("answer on the Mac's run: %s", got)
	}
	// a question with nothing attached runs on the copy itself
	status, body = callBody(t, http.MethodPost, wsURL+"/impact/ask", "owner", `{"question":"pay 함수를 바꾸면 어디가 깨질까?"}`)
	var plain struct{ Turn struct{ ThreadID, State string } }
	if status != http.StatusAccepted || json.Unmarshal([]byte(body), &plain) != nil || plain.Turn.State != "finding" {
		t.Fatalf("ask on the copy: %d %s", status, body)
	}
	if got := waitTurn(plain.Turn.ThreadID); !strings.HasPrefix(got, "done ") || !strings.HasSuffix(got, " disabled") {
		t.Fatalf("answer on the copy: %s", got)
	}

	// the next full copy replaces the server workspace — the Mac's database has the run too
	if out := run(); !strings.Contains(out, "올렸습니다") {
		t.Fatalf("full copy again:\n%s", out)
	}
	checkRun("after the next full copy")
	// the conversations live in the app database: a full copy keeps them
	if status, body := callBody(t, http.MethodGet, wsURL+"/impact/threads", "owner", ""); status != http.StatusOK || strings.Count(body, `"turnCount":1`) != 2 {
		t.Fatalf("threads after the next full copy: %d %s", status, body)
	}
}
