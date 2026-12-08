package narrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

const ws = "ws1"

var ctx = context.Background()

const discountTS = `export const DISCOUNT_RATE = 0.3;
export const MAX_VISITS = 30;

export function calcDiscount(total: number): number {
  if (total < 15000) {
    return 1500;
  }
  return Math.round(total * DISCOUNT_RATE);
}
`

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	return st.DB()
}

func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func count(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// fakeLLM answers like the Anthropic Messages API: reply picks the text for
// each request (by its system prompt and user message).
type fakeLLM struct {
	srv     *httptest.Server
	mu      sync.Mutex
	hits    int
	users   []string
	systems []string
	reply   func(n int, system, user string) string
}

func newFake(t *testing.T, reply func(n int, system, user string) string) *fakeLLM {
	f := &fakeLLM{reply: reply}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		var body struct {
			Model    string                     `json:"model"`
			System   []struct{ Text string }    `json:"system"`
			Messages []struct{ Content string } `json:"messages"`
		}
		if err := json.Unmarshal(b, &body); err != nil {
			t.Errorf("request body: %v", err)
		}
		f.mu.Lock()
		f.hits++
		n := f.hits
		f.users = append(f.users, body.Messages[0].Content)
		f.systems = append(f.systems, body.System[0].Text)
		f.mu.Unlock()
		text := f.reply(n, body.System[0].Text, body.Messages[0].Content)
		out, _ := json.Marshal(map[string]any{"model": body.Model, "content": []map[string]string{{"type": "text", "text": text}},
			"usage": map[string]int{"input_tokens": 1200, "output_tokens": 300}})
		_, _ = w.Write(out)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// lastSystem is the system prompt of the latest request.
func (f *fakeLLM) lastSystem() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.systems) == 0 {
		return ""
	}
	return f.systems[len(f.systems)-1]
}

func (f *fakeLLM) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

// client is an egress client on the fake, with the anthropic provider chosen
// and consent recorded (as the settings screen would).
func client(t *testing.T, db *sql.DB, f *fakeLLM, edit func(*egress.Settings)) *egress.Client {
	t.Helper()
	s := egress.Defaults()
	s.Provider = llm.ProviderAnthropic
	if edit != nil {
		edit(&s)
	}
	if err := egress.Save(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	if _, err := egress.Give(ctx, db, "tester", time.Now()); err != nil {
		t.Fatal(err)
	}
	return &egress.Client{DB: db, Base: llm.Config{AnthropicAPIKey: "sk-test-0000", AnthropicBaseURL: f.srv.URL, RetryDelay: time.Millisecond}}
}

// seed stores a snapshot with discount.ts and a policy card with two extracted
// claims: E1 calcDiscount (lines 4-9), E2 the constants (lines 1-2, whose
// stored range is then corrupted to lie past the end of the file).
func seed(t *testing.T, db *sql.DB) (cardID string, code, broken evidence.Evidence) {
	t.Helper()
	exec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('src', ?, 'git', 'pay', '{}')`, ws)
	exec(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('snap', 'src', 'abcdef1234', ?, 't', 'done')`, id.Now())
	sum := sha256.Sum256([]byte(discountTS))
	hash := hex.EncodeToString(sum[:])
	exec(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, discountTS)
	exec(t, db, `INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES ('snap', 'src/discount.ts', 'typescript', 10, ?)`, hash)
	code = saveCode(t, db, 4, 9)
	time.Sleep(2 * time.Millisecond)
	broken = saveCode(t, db, 1, 2)
	created, err := cards.Create(ctx, db, cards.NewCard{WorkspaceID: ws, Kind: "policy", Title: "calcDiscount: total < 15000", Origin: "extracted",
		Body: json.RawMessage(`{"rule":{"condition":"total < 15000","effect":"return 1500","constants":[{"name":"DISCOUNT_RATE","value":"0.3"}],"enforcedAt":["src/discount.ts#calcDiscount"]},"score":0.9}`),
		Claims: []cards.NewClaim{{Text: "`calcDiscount` 는 `total` 이 15000 미만이면 1500 을 돌려준다.", EvidenceIDs: []string{code.ID}},
			{Text: "`DISCOUNT_RATE` 는 0.3 이다.", EvidenceIDs: []string{broken.ID}}}})
	if err != nil {
		t.Fatal(err)
	}
	exec(t, db, `UPDATE evidence SET locator_json = json_set(locator_json, '$.endLine', 200) WHERE id = ?`, broken.ID)
	return created.Card.ID, code, broken
}

func saveCode(t *testing.T, db *sql.DB, start, end int) evidence.Evidence {
	t.Helper()
	ev, err := evidence.CodeSpan(ctx, db, ws, "snap", "src/discount.ts", start, end, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := evidence.Save(ctx, db, &ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

// items wraps answers as the model would.
func items(list ...string) string {
	return `{"items":[` + strings.Join(list, ",") + `]}`
}

func runPoints(t *testing.T, db *sql.DB, c *egress.Client, points ...llm.Point) Result {
	t.Helper()
	res, err := Run(ctx, db, c, ws, Options{Points: points})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return res
}
