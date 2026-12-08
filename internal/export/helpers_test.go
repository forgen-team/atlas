//go:build punisher

package export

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
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

const ws = "ws1"

var ctx = context.Background()

const discountPath = "payment/discount.ts"

const discountV1 = `export function calcDiscount(amount: number): number {
  const rate = 0.3
  return Math.min(amount * rate, 50000)
}
`

const discountV2 = `export function calcDiscount(amount: number): number {
  const rate = 0.2
  return Math.min(amount * rate, 70000)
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

func mustExec(t *testing.T, db *sql.DB, q string, args ...any) sql.Result {
	t.Helper()
	res, err := db.Exec(q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return res
}

// fixture is a workspace with one git source, snapshot v1 of discountPath and
// a confirmed policy card on calcDiscount.
type fixture struct {
	db      *sql.DB
	source  string
	card    cards.Card
	claimID string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	return newFixtureOn(t, openDB(t), ws)
}

// newFixtureOn builds the fixture in db for workspace wsID.
func newFixtureOn(t *testing.T, db *sql.DB, wsID string) fixture {
	t.Helper()
	f := fixture{db: db, source: id.New()}
	mustExec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'git', 'app', '{}')`, f.source, wsID)
	mustExec(t, db, `INSERT INTO areas (id, workspace_id, name) VALUES ('area1', ?, '결제')`, wsID)
	snap := f.snapshot(t, "c1", discountV1)
	ev, err := evidence.CodeSpan(ctx, db, wsID, snap, discountPath, 1, 4, discountPath+"#calcDiscount")
	if err != nil {
		t.Fatal(err)
	}
	if err := evidence.Save(ctx, db, &ev); err != nil {
		t.Fatal(err)
	}
	c, err := cards.Create(ctx, db, cards.NewCard{WorkspaceID: wsID, Kind: "policy", Title: "할인 상한을 넘으면", AreaID: "area1", Origin: "extracted",
		Claims: []cards.NewClaim{{Text: "`calcDiscount` 는 할인 상한을 50000 원으로 둔다.", EvidenceIDs: []string{ev.ID}}}})
	if err != nil {
		t.Fatal(err)
	}
	f.claimID = c.Card.Claims[0].ID
	f.review(t, cards.VerdictConfirmed)
	if f.card, err = cards.Get(ctx, db, c.Card.ID); err != nil || f.card.Status != cards.Confirmed {
		t.Fatalf("fixture card = %+v (%v)", f.card, err)
	}
	return f
}

func (f fixture) review(t *testing.T, verdict string) {
	t.Helper()
	if _, err := cards.Review(ctx, f.db, f.claimID, verdict, ""); err != nil {
		t.Fatal(err)
	}
}

// snapshot stores a done snapshot of discountPath with the calcDiscount symbol, as S3/S4 would.
func (f fixture) snapshot(t *testing.T, commit, content string) string {
	t.Helper()
	time.Sleep(2 * time.Millisecond) // distinct taken_at
	snapID := id.New()
	mustExec(t, f.db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, ?, ?, 't', 'done')`,
		snapID, f.source, commit, id.Now())
	sum := sha256.Sum256([]byte(content))
	hash := hex.EncodeToString(sum[:])
	mustExec(t, f.db, `INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, content)
	res := mustExec(t, f.db, `INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, 'typescript', ?, ?)`,
		snapID, discountPath, strings.Count(content, "\n"), hash)
	fileID, _ := res.LastInsertId()
	mustExec(t, f.db, `INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (?, 'function', 'calcDiscount', ?, 1, 4, '')`,
		fileID, discountPath+"#calcDiscount")
	return snapID
}

// changeCode takes a snapshot where calcDiscount changed and re-anchors: the card goes needs_recheck.
func (f fixture) changeCode(t *testing.T) {
	t.Helper()
	if _, err := cards.ReanchorCode(ctx, f.db, f.snapshot(t, "c2", discountV2)); err != nil {
		t.Fatal(err)
	}
	if c, _ := cards.Get(ctx, f.db, f.card.ID); c.Status != cards.NeedsRecheck {
		t.Fatalf("card after code change = %s, want needs_recheck", c.Status)
	}
}

// fakePunisher keeps external cards by externalId and records every request.
type fakePunisher struct {
	srv      *httptest.Server
	mu       sync.Mutex
	cards    map[string]map[string]any // externalId → last body (+ "id", "stale")
	requests []recorded
	// failPatches makes the next n PATCH calls answer 500.
	failPatches int
}

type recorded struct {
	Method, Path string
	Header       http.Header
	Body         map[string]any
}

func newFakePunisher(t *testing.T) *fakePunisher {
	t.Helper()
	p := &fakePunisher{cards: map[string]map[string]any{}}
	p.srv = httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *fakePunisher) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = append(p.requests, recorded{Method: r.Method, Path: r.URL.EscapedPath(), Header: r.Header.Clone(), Body: body})
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/cards":
		ext, _ := body["externalId"].(string)
		card, ok := p.cards[ext]
		if !ok {
			card = map[string]any{"id": "pcard-" + ext}
		}
		for k, v := range body {
			card[k] = v
		}
		p.cards[ext] = card
		writeBody(w, http.StatusOK, card)
	case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/v1/cards/external/"):
		if p.failPatches > 0 {
			p.failPatches--
			writeBody(w, http.StatusInternalServerError, map[string]any{"error": "boom"})
			return
		}
		card, ok := p.cards[strings.TrimPrefix(r.URL.Path, "/v1/cards/external/")]
		if !ok {
			writeBody(w, http.StatusNotFound, map[string]any{"error": "not found"})
			return
		}
		card["stale"] = body["stale"]
		writeBody(w, http.StatusOK, card)
	default:
		writeBody(w, http.StatusNotFound, map[string]any{"error": "no route"})
	}
}

func writeBody(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (p *fakePunisher) snapshot() (map[string]map[string]any, []recorded) {
	p.mu.Lock()
	defer p.mu.Unlock()
	cs := make(map[string]map[string]any, len(p.cards))
	for k, v := range p.cards {
		c := make(map[string]any, len(v))
		for kk, vv := range v {
			c[kk] = vv
		}
		cs[k] = c
	}
	return cs, append([]recorded(nil), p.requests...)
}

func (p *fakePunisher) target() Target { return Target{URL: p.srv.URL} }
