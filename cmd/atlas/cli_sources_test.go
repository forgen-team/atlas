package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/config"
	"github.com/forgen-team/atlas/internal/connector"
	"github.com/forgen-team/atlas/internal/i18n"
)

func TestCLIBitbucketAddTestPull(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("remote", "add", "origin", "git@bitbucket.org:acme/myrepo.git")
	git("commit", "-q", "--allow-empty", "-m", "init")
	merge := git("rev-parse", "HEAD")[:12]

	const token = "ATATT3xFfGF0-cli-test-token-0000"
	t.Setenv("BB_CLI_USER", "dev@example.com")
	t.Setenv("BB_CLI_TOKEN", token)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "dev@example.com" || p != token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("X-OAuth-Scopes", "read:repository:bitbucket, write:pullrequest:bitbucket")
		var body any
		switch r.URL.Path {
		case "/user":
			body = map[string]any{"display_name": "Dev"}
		case "/repositories/acme/myrepo":
			body = map[string]any{"full_name": "acme/myrepo"}
		case "/repositories/acme/myrepo/pullrequests":
			body = map[string]any{"values": []map[string]any{{
				"id": 7, "title": "SHOP-5 fix", "description": "d", "state": "MERGED", "updated_on": "2026-09-01T10:00:00.000000+00:00",
				"created_on": "2026-09-01T09:00:00.000000+00:00", "merge_commit": map[string]any{"hash": merge},
				"source": map[string]any{"branch": map[string]any{"name": "feature/SHOP-5"}}, "destination": map[string]any{"branch": map[string]any{"name": "develop"}},
			}}}
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	defer srv.Close()

	cfg := config.Config{DataDir: t.TempDir()}
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := runCLI(cfg, args, &out); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out.String())
		}
		return out.String()
	}
	run("ws", "create", "acme")
	run("source", "add-git", "acme", repo)
	conf := fmt.Sprintf(`{"workspace":"acme","username_env":"BB_CLI_USER","api_url":%q,"since":"2026-01-01"}`, srv.URL)
	if out := run("source", "add", "acme", "bitbucket", "--name", "bb", "--config", conf, "--token-env", "BB_CLI_TOKEN"); !strings.Contains(out, `"myrepo"`) {
		t.Fatalf("repos must be found from the git origin: %s", out)
	}
	out := run("source", "test", "acme", "bb")
	if !strings.Contains(out, "연결 성공") || !strings.Contains(out, "경고: 토큰에 쓰기·관리 범위") {
		t.Fatalf("test output: %s", out)
	}
	out = run("pull", "acme")
	for _, want := range []string{"pr=1", "새 항목", "mergeLinked=1", "mergeFromGit=1", "issueLinks=1"} {
		if !strings.Contains(out, want) {
			t.Errorf("pull output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, token) {
		t.Error("pull output contains the token")
	}
	if out = run("pull", "acme", "bb"); !strings.Contains(out, "pr=1") {
		t.Fatalf("second pull: %s", out)
	}
	var bad bytes.Buffer
	if err := runCLI(cfg, []string{"source", "add", "acme", "bitbucket", "--config", conf}, &bad); err == nil {
		t.Fatal("a missing --token-env must be refused")
	}
}

// A via-Claude kind is added without --token-env; a token kind still needs it.
func TestCLIViaClaudeSourceNeedsNoToken(t *testing.T) {
	connector.Register("notion-claude", func(src connector.Source, secret string) (connector.Connector, error) {
		return fakeClaude{secret: secret}, nil
	})
	cfg := config.Config{DataDir: t.TempDir()}
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := runCLI(cfg, args, &out)
		return out.String(), err
	}
	if _, err := run("ws", "create", "acme"); err != nil {
		t.Fatal(err)
	}
	if out, err := run("source", "add", "acme", "notion-claude", "--name", "fc", "--config", `{"queries":["x"]}`); err != nil || !strings.Contains(out, "등록: fc") {
		t.Fatalf("add without token: %v %s", err, out)
	}
	if out, err := run("source", "test", "acme", "fc"); err != nil || !strings.Contains(out, "연결 성공") {
		t.Fatalf("test: %v %s", err, out)
	}
	if out, err := run("pull", "acme", "fc"); err != nil || !strings.Contains(out, "issue=1") {
		t.Fatalf("pull: %v %s", err, out)
	}
	if _, err := run("source", "add", "acme", "bitbucket", "--config", `{}`); err == nil {
		t.Fatal("a token kind without --token-env must be refused")
	}
}

type fakeClaude struct{ secret string }

func (f fakeClaude) Test(context.Context) (connector.Scope, error) {
	if f.secret != "" {
		return connector.Scope{}, errors.New("unexpected secret")
	}
	return connector.Scope{Account: "claude", Items: 1}, nil
}

func (f fakeClaude) Pull(context.Context, string) (connector.Batch, string, error) {
	return connector.Batch{Done: true, Items: []connector.Item{{Kind: "issue", ExternalID: "X-1", Title: "t", Body: "b",
		CreatedAt: "2026-09-01T10:00:00.000Z", UpdatedAt: "2026-09-01T10:00:00.000Z"}}}, "c1", nil
}

// slowPages hands out four pages, each after a pause, so a pull runs long
// enough for progress lines.
type slowPages struct{}

func (slowPages) Test(context.Context) (connector.Scope, error) {
	return connector.Scope{Account: "slow", Items: 4}, nil
}

func (slowPages) Pull(_ context.Context, cursor string) (connector.Batch, string, error) {
	n, _ := strconv.Atoi(cursor)
	time.Sleep(80 * time.Millisecond)
	return connector.Batch{Done: n >= 3, Items: []connector.Item{{Kind: "issue", ExternalID: fmt.Sprintf("S-%d", n), Title: "t", Body: "b",
		CreatedAt: "2026-09-01T10:00:00.000Z", UpdatedAt: "2026-09-01T10:00:00.000Z"}}}, strconv.Itoa(n + 1), nil
}

// A long pull prints a progress line (items stored · time) every
// pullProgressEvery to stderr, terminal or not; the result stays on stdout.
func TestPullPrintsProgress(t *testing.T) {
	connector.Register("notion-claude", func(connector.Source, string) (connector.Connector, error) { return slowPages{}, nil })
	every, errW := pullProgressEvery, noticeOut
	var progress syncBuffer
	pullProgressEvery, noticeOut = 50*time.Millisecond, &progress
	t.Cleanup(func() { pullProgressEvery, noticeOut = every, errW })

	cfg := config.Config{DataDir: t.TempDir()}
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := runCLI(cfg, args, &out); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out.String())
		}
		return out.String()
	}
	run("ws", "create", "acme")
	run("source", "add", "acme", "notion-claude", "--name", "slow", "--config", `{"queries":["x"]}`)
	withLang(t, i18n.English)
	out := run("pull", "acme")
	if strings.Contains(out, "pulling") {
		t.Errorf("progress lines must not go to stdout:\n%s", out)
	}
	got := progress.String()
	if !regexp.MustCompile(`(?m)^pulling… \d+ new items stored · \d+s elapsed$`).MatchString(got) {
		t.Fatalf("no progress line on stderr:\n%q", got)
	}
}

// syncBuffer is a bytes.Buffer safe for the progress goroutine.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
