// Package asktest seeds a small workspace (code, a DB table, a document)
// and a fake LLM endpoint for the ask tests of internal/ask and internal/http.
package asktest

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
)

// Files of the seeded snapshot (repo "auth").
var Files = map[string]string{
	"src/auth/token.ts": "export function createAuthToken(userId: string) {\n  const ttl = 30;\n  return sign({ userId }, SECRET, { expiresIn: ttl * MINUTE });\n}\n",
	"src/lib/schema.ts": "export const customers = pgTable(\"customers\", {\n  id: serial(\"id\"),\n  name: text(\"name\"),\n});\n",
	"src/ui/button.ts":  "export const Button = () => null;\n",
}

// DocBody is the seeded document (raw item kind doc).
const DocBody = "인증 토큰은 30분 동안 유효하다. 만료되면 다시 로그인한다."

// Seed stores a git source with one done snapshot (files, symbols, a DB
// table, the code index) and one document, as the collectors would.
func Seed(t testing.TB, db *sql.DB, workspaceID string) (snapshotID string) {
	t.Helper()
	exec := func(q string, args ...any) sql.Result {
		res, err := db.Exec(q, args...)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return res
	}
	src, docs := id.New(), id.New()
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'git', 'auth', '{}')`, src, workspaceID)
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'confluence', 'wiki', '{}')`, docs, workspaceID)
	snapshotID = id.New()
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, 'a1b2c3d4e5f6', ?, 't', 'done')`,
		snapshotID, src, id.Now())
	fileIDs := map[string]int64{}
	for _, path := range []string{"src/auth/token.ts", "src/lib/schema.ts", "src/ui/button.ts"} {
		content := Files[path]
		sum := sha256.Sum256([]byte(content))
		hash := hex.EncodeToString(sum[:])
		exec(`INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, content)
		res := exec(`INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, 'typescript', ?, ?)`, snapshotID, path, strings.Count(content, "\n"), hash)
		fid, _ := res.LastInsertId()
		fileIDs[path] = fid
		exec(`INSERT INTO code_fts (rowid, path, content) VALUES (?, ?, ?)`, fid, path, content)
	}
	exec(`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, 'function', 'createAuthToken', 'src/auth/token.ts#createAuthToken', 1, 4, 1, '')`,
		fileIDs["src/auth/token.ts"])
	exec(`INSERT INTO db_tables (file_id, name, columns_json, line) VALUES (?, 'customers', '[]', 1)`, fileIDs["src/lib/schema.ts"])
	res := exec(`INSERT INTO raw_items (id, source_id, kind, external_id, title, body, body_hash, version) VALUES (?, ?, 'doc', 'AUTH-1', '인증 정책', ?, 'h', 'v1')`,
		id.New(), docs, DocBody)
	rowid, _ := res.LastInsertId()
	exec(`INSERT INTO raw_items_fts (rowid, title, body) VALUES (?, '인증 정책', ?)`, rowid, DocBody)
	return snapshotID
}

// Fake is a fake LLM endpoint speaking both the Anthropic Messages API and
// the Witems claude-gateway (POST /v1/complete). Reply builds the answer
// text from the user message, so it can cite the refs the pack gave.
type Fake struct {
	Server *httptest.Server
	Hits   atomic.Int32
	// Delay holds each response (to exercise pings).
	Delay time.Duration
	Reply func(user string) string
	// Busy answers this many requests with 429 queue_full first (the
	// gateway's full queue), counting down.
	Busy atomic.Int32
	// Limit answers every request with the account's usage cap, "You've hit
	// your weekly limit · resets 12pm (UTC)": 502 claude_error from the
	// gateway, 429 rate_limit_error from the Messages API.
	Limit atomic.Bool

	mu     sync.Mutex
	system string // the latest request's system prompt
}

// LastSystem is the system prompt of the latest request.
func (f *Fake) LastSystem() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.system
}

// NewFake starts the fake endpoint.
func NewFake(t testing.TB, reply func(user string) string) *Fake {
	t.Helper()
	f := &Fake{Reply: reply}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Server.Close)
	return f
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.Hits.Add(1)
	if f.Limit.Load() {
		if r.URL.Path == "/v1/complete" {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":{"code":"claude_error","message":"claude_error: You've hit your weekly limit · resets 12pm (UTC)"}}`))
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"rate_limit_error","message":"You've hit your weekly limit · resets 12pm (UTC)"}}`))
		return
	}
	if f.Busy.Add(-1) >= 0 {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":"queue_full","message":"gateway interactive queue is full"}}`))
		return
	}
	f.Busy.Store(0)
	var body struct {
		Prompt   string                     `json:"prompt"`
		Messages []struct{ Content string } `json:"messages"`
		System   json.RawMessage            `json:"system"` // a string (gateway) or text blocks (Messages API)
	}
	raw, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(raw, &body)
	}
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.system = systemText(body.System)
	f.mu.Unlock()
	time.Sleep(f.Delay)
	var out any
	if r.URL.Path == "/v1/complete" {
		out = map[string]any{"text": f.Reply(body.Prompt), "model": "opus", "usage": map[string]int{"inputTokens": 1000, "outputTokens": 200}}
	} else {
		user := ""
		if len(body.Messages) > 0 {
			user = body.Messages[0].Content
		}
		out = map[string]any{"model": "claude-opus-5-5", "content": []map[string]string{{"type": "text", "text": f.Reply(user)}},
			"usage": map[string]int{"input_tokens": 1000, "output_tokens": 200}}
	}
	b, err := json.Marshal(out)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(b)
}

func systemText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct{ Text string }
	if json.Unmarshal(raw, &blocks) == nil && len(blocks) > 0 {
		return blocks[0].Text
	}
	return ""
}

// Use switches the workspace to the anthropic provider (with consent when
// consent is true) and returns the base config that reaches the fake. A
// busy answer (429) is tried 3 times in all (waits 1 and 2 ms).
func (f *Fake) Use(t testing.TB, db *sql.DB, consent bool) llm.Config {
	t.Helper()
	f.save(t, db, egress.Settings{Provider: llm.ProviderAnthropic}, consent)
	return llm.Config{AnthropicAPIKey: "sk-test-0000", AnthropicBaseURL: f.Server.URL, RetryDelay: time.Millisecond, RetryMaxWait: 3 * time.Millisecond}
}

func (f *Fake) save(t testing.TB, db *sql.DB, with egress.Settings, consent bool) {
	ctx := context.Background()
	s := egress.Defaults()
	s.Provider, s.GatewayURL = with.Provider, with.GatewayURL
	if err := egress.Save(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	if consent {
		if _, err := egress.Give(ctx, db, "tester", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
}

var reRef = regexp.MustCompile(`^(E\d+) \[`)

// Ref returns the pack ref whose header line mentions needle (e.g. "token.ts"), or "".
func Ref(user, needle string) string {
	for _, line := range strings.Split(user, "\n") {
		if m := reRef.FindStringSubmatch(line); m != nil && strings.Contains(line, needle) {
			return m[1]
		}
	}
	return ""
}
