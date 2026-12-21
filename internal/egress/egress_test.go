package egress

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/redact"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

var ctx = context.Background()

// fakeRRN is a made-up resident number (valid date, so the filter catches it).
const fakeRRN = "800101-1234567"

func newDB(t *testing.T) *sql.DB {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	return st.DB()
}

type failTransport struct{ calls atomic.Int32 }

func (f *failTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.calls.Add(1)
	return nil, errors.New("network must not be touched")
}

// fakeAnthropic answers like the Messages API and keeps the last body.
type fakeAnthropic struct {
	srv   *httptest.Server
	hits  atomic.Int32
	last  atomic.Value // []byte
	reply string
}

func newFakeAnthropic(t *testing.T) *fakeAnthropic {
	f := &fakeAnthropic{reply: `{"model":"claude-haiku-5-5","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1000,"output_tokens":100}}`}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		f.last.Store(b)
		_, _ = w.Write([]byte(f.reply))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// sent returns the system and user text of the last request.
func (f *fakeAnthropic) sent(t *testing.T) (system, user string) {
	t.Helper()
	var body struct {
		System   []struct{ Text string }    `json:"system"`
		Messages []struct{ Content string } `json:"messages"`
	}
	b, _ := f.last.Load().([]byte)
	if err := json.Unmarshal(b, &body); err != nil {
		t.Fatalf("request body: %v", err)
	}
	if len(body.System) > 0 {
		system = body.System[0].Text
	}
	return system, body.Messages[0].Content
}

func anthropicClient(db *sql.DB, f *fakeAnthropic) *Client {
	return &Client{DB: db, Base: llm.Config{AnthropicAPIKey: "sk-test-0000", AnthropicBaseURL: f.srv.URL, RetryDelay: time.Millisecond}}
}

func useAnthropic(t *testing.T, db *sql.DB, edit func(*Settings)) {
	t.Helper()
	s := Defaults()
	s.Provider = llm.ProviderAnthropic
	if edit != nil {
		edit(&s)
	}
	if err := Save(ctx, db, s); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// none (the default) and a switched-off point never touch the network.
func TestNoneProviderNetworkZero(t *testing.T) {
	db := newDB(t)
	tr := &failTransport{}
	c := &Client{DB: db, Base: llm.Config{HTTPClient: &http.Client{Transport: tr}, AnthropicAPIKey: "k", GatewayURL: "http://127.0.0.1:1"}}
	for _, p := range llm.Points {
		if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: p, User: "x"}}); !errors.Is(err, llm.ErrDisabled) {
			t.Fatalf("%s: err=%v", p, err)
		}
	}
	useAnthropic(t, db, func(s *Settings) { s.Points[llm.L6] = PointSetting{Enabled: false} })
	if _, err := Give(ctx, db, "tester", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L6, User: "x"}}); !errors.Is(err, llm.ErrDisabled) {
		t.Fatalf("disabled point: err=%v", err)
	}
	if tr.calls.Load() != 0 || count(t, db, "llm_calls") != 0 || count(t, db, "egress_log") != 0 {
		t.Fatalf("network %d calls, rows %d", tr.calls.Load(), count(t, db, "llm_calls"))
	}
}

func TestConsentRequiredAndTiedToProvider(t *testing.T) {
	db := newDB(t)
	f := newFakeAnthropic(t)
	c := anthropicClient(db, f)
	useAnthropic(t, db, nil)
	req := Request{Request: llm.Request{Point: llm.L8, User: "say ok"}}
	if _, err := c.Complete(ctx, req); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("without consent: %v", err)
	}
	if f.hits.Load() != 0 {
		t.Fatal("sent before consent")
	}
	consent, err := Give(ctx, db, "tester", time.Now())
	if err != nil || consent.Provider != llm.ProviderAnthropic || consent.By != "tester" {
		t.Fatalf("consent=%+v err=%v", consent, err)
	}
	if res, err := c.Complete(ctx, req); err != nil || res.Text != "ok" {
		t.Fatalf("after consent: %v %q", err, res.Text)
	}
	// A different provider needs a new consent.
	useAnthropic(t, db, func(s *Settings) { s.Provider = llm.ProviderClaudeCLI })
	if _, err := c.Complete(ctx, req); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("provider changed: %v", err)
	}
	if err := Revoke(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadConsent(ctx, db); err != nil || got != nil {
		t.Fatalf("after revoke: %+v %v", got, err)
	}
}

func consented(t *testing.T, db *sql.DB, edit func(*Settings)) {
	t.Helper()
	useAnthropic(t, db, edit)
	if _, err := Give(ctx, db, "tester", time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestDenyListRefusesBeforeSending(t *testing.T) {
	db := newDB(t)
	f := newFakeAnthropic(t)
	consented(t, db, func(s *Settings) {
		s.Deny = Deny{Paths: []string{"hr/"}, Channels: []string{"#people-private"}, ProjectKeys: []string{"PAY"}}
	})
	c := anthropicClient(db, f)
	for _, text := range []string{"E1 [code_span hr/salary.ts:1-3] x", "E1 [slack_thread #people-private] y", "see PAY-12"} {
		_, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L6, User: text}})
		if !errors.Is(err, redact.ErrDenied) {
			t.Fatalf("%q: err=%v", text, err)
		}
	}
	consented(t, db, func(s *Settings) { s.Deny.MaxBytes = 64 })
	if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L6, System: "s", User: strings.Repeat("a", 80)}}); !errors.Is(err, redact.ErrTooLarge) {
		t.Fatalf("size: %v", err)
	}
	if f.hits.Load() != 0 || count(t, db, "llm_calls") != 0 {
		t.Fatalf("hits=%d rows=%d", f.hits.Load(), count(t, db, "llm_calls"))
	}
}

// The payload is masked on the wire; egress_log keeps its hash, not the text.
func TestRecordsCallWithoutPayload(t *testing.T) {
	db := newDB(t)
	f := newFakeAnthropic(t)
	consented(t, db, nil)
	c := anthropicClient(db, f)
	user := `E1 [issue_comment SHOP-1] "고객 주민번호 ` + fakeRRN + ` 확인 요청"`
	res, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L8, System: "너는 근거 안에서만 말한다.", User: user}, EvidenceIDs: []string{"ev1"}})
	if err != nil {
		t.Fatal(err)
	}
	system, sentUser := f.sent(t)
	if strings.Contains(sentUser, fakeRRN) || !strings.Contains(sentUser, "«PII:rrn»") {
		t.Fatalf("wire text not masked: %q", sentUser)
	}
	var dest, ids, red, sum string
	var size int
	if err := db.QueryRow(`SELECT destination, evidence_ids_json, bytes, redactions_json, payload_sha256 FROM egress_log WHERE llm_call_id = ?`,
		res.Call.ID).Scan(&dest, &ids, &size, &red, &sum); err != nil {
		t.Fatal(err)
	}
	payload := Payload(system, sentUser)
	if sum != SHA256(payload) || size != len(payload) || ids != `["ev1"]` || !strings.Contains(dest, "api.anthropic.com") {
		t.Fatalf("egress_log: dest=%s ids=%s bytes=%d sum=%s", dest, ids, size, sum)
	}
	var r Redactions
	if err := json.Unmarshal([]byte(red), &r); err != nil || r.Counts["rrn"] != 1 || r.Total != 1 {
		t.Fatalf("redactions %s %v", red, err)
	}
	assertNoPayloadStored(t, db, sentUser)
	var ok, in, out int
	var cost float64
	if err := db.QueryRow(`SELECT ok, input_tokens, output_tokens, cost_usd FROM llm_calls WHERE id = ?`, res.Call.ID).Scan(&ok, &in, &out, &cost); err != nil {
		t.Fatal(err)
	}
	if ok != 1 || in != 1000 || out != 100 || cost <= 0 {
		t.Fatalf("llm_calls ok=%d in=%d out=%d cost=%f", ok, in, out, cost)
	}
	var raw string
	if err := db.QueryRow(`SELECT raw FROM llm_outputs WHERE llm_call_id = ?`, res.Call.ID).Scan(&raw); err != nil || !strings.Contains(raw, `"text":"ok"`) {
		t.Fatalf("llm_outputs raw=%q err=%v", raw, err)
	}
}

func assertNoPayloadStored(t *testing.T, db *sql.DB, sentUser string) {
	t.Helper()
	var dump bytes.Buffer
	rows, err := db.Query(`SELECT destination || evidence_ids_json || redactions_json || payload_sha256 FROM egress_log`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		dump.WriteString(s)
	}
	for _, needle := range []string{fakeRRN, "주민번호", sentUser} {
		if strings.Contains(dump.String(), needle) {
			t.Fatalf("egress_log holds payload text %q", needle)
		}
	}
}

func TestDailyCaps(t *testing.T) {
	db := newDB(t)
	f := newFakeAnthropic(t)
	consented(t, db, func(s *Settings) { s.MaxCallsPerDay, s.MaxUSDPerDay = 1, 0 })
	c := anthropicClient(db, f)
	req := Request{Request: llm.Request{Point: llm.L8, User: "say ok"}}
	if _, err := c.Complete(ctx, req); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Complete(ctx, req); !errors.Is(err, llm.ErrBudget) {
		t.Fatalf("call cap: %v", err)
	}
	// Cost cap: the first (expensive) call reaches $0.0001, the next is refused.
	consented(t, db, func(s *Settings) { s.MaxCallsPerDay, s.MaxUSDPerDay = 0, 0.0001 })
	if _, err := c.Complete(ctx, req); !errors.Is(err, llm.ErrBudget) {
		t.Fatalf("cost cap: %v", err)
	}
	if f.hits.Load() != 1 {
		t.Fatalf("hits=%d", f.hits.Load())
	}
	// Yesterday's calls do not count.
	c.Now = func() time.Time { return time.Now().AddDate(0, 0, 1) }
	if _, err := c.Complete(ctx, req); err != nil {
		t.Fatalf("next day: %v", err)
	}
}

func saveEvidence(t *testing.T, db *sql.DB, kind, quote string, loc evidence.Locator) string {
	t.Helper()
	ev := evidence.Evidence{WorkspaceID: "ws1", Kind: kind, Quote: quote, Locator: loc, Anchor: evidence.Anchor{ContentVersion: "1"}}
	if err := evidence.Save(ctx, db, &ev); err != nil {
		t.Fatal(err)
	}
	return ev.ID
}

func TestPreviewMasksAndSummarises(t *testing.T) {
	db := newDB(t)
	useAnthropic(t, db, func(s *Settings) { s.Deny.Paths = []string{"hr/"} })
	a := saveEvidence(t, db, evidence.KindCodeSpan, "const rate = 0.3", evidence.Locator{Repo: "shop", Path: "pay/discount.ts", StartLine: 3, EndLine: 3, Commit: "abcdef123"})
	b := saveEvidence(t, db, evidence.KindIssueComment, "고객 주민번호 "+fakeRRN+" 문의", evidence.Locator{IssueKey: "SHOP-1"})
	d := saveEvidence(t, db, evidence.KindCodeSpan, "salary", evidence.Locator{Path: "hr/salary.ts", StartLine: 1, EndLine: 1})
	p, err := Preview(ctx, db, PreviewRequest{Point: llm.L6, EvidenceIDs: []string{a, b, d}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Evidence != 2 || len(p.Refused) != 1 || p.Refused[0].EvidenceID != d || p.ConsentValid || p.Model != llm.ModelDeep {
		t.Fatalf("%+v", p)
	}
	if len(p.Samples) != 2 || p.Samples[0].EvidenceID != b || strings.Contains(p.Samples[0].Text, fakeRRN) || !strings.Contains(p.Samples[0].Text, "«PII:rrn»") {
		t.Fatalf("samples %+v", p.Samples)
	}
	if p.Redactions["rrn"] != 1 || len(p.Sources) != 2 || p.Sources[0].Ratio != 0.5 || p.EstInputTokens <= contractTokens || p.EstCostUSD <= 0 {
		t.Fatalf("summary %+v", p)
	}
	all, err := Preview(ctx, db, PreviewRequest{Point: llm.L8})
	if err != nil || all.Evidence+len(all.Refused) != 3 {
		t.Fatalf("sample mode: %+v %v", all, err)
	}
}

func TestListAndCSV(t *testing.T) {
	db := newDB(t)
	f := newFakeAnthropic(t)
	consented(t, db, nil)
	c := anthropicClient(db, f)
	if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L8, User: "say ok"}, EvidenceIDs: []string{"e1", "e2"}}); err != nil {
		t.Fatal(err)
	}
	today := time.Now()
	rows, err := List(ctx, db, today, today, 0)
	if err != nil || len(rows) != 1 || len(rows[0].EvidenceIDs) != 2 || !rows[0].OK || rows[0].Point != "L8" {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	if old, err := List(ctx, db, today.AddDate(0, 0, -3), today.AddDate(0, 0, -1), 0); err != nil || len(old) != 0 {
		t.Fatalf("past range: %+v %v", old, err)
	}
	var buf bytes.Buffer
	if err := WriteCSV(&buf, rows); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "\uFEFFat,point") || !strings.Contains(lines[1], "e1 e2") {
		t.Fatalf("csv:\n%s", buf.String())
	}
}

// TestSmokeRealClaudeCLI sends one harmless sentence through the real claude
// CLI and checks the records. Gate: ATLAS_LLM_SMOKE=1.
func TestSmokeRealClaudeCLI(t *testing.T) {
	if os.Getenv("ATLAS_LLM_SMOKE") != "1" {
		t.Skip("set ATLAS_LLM_SMOKE=1 to call the real claude CLI")
	}
	db := newDB(t)
	s := Defaults()
	s.Provider = llm.ProviderClaudeCLI
	if err := Save(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	if _, err := Give(ctx, db, "smoke", time.Now()); err != nil {
		t.Fatal(err)
	}
	c := &Client{DB: db, Base: llm.Config{TempBase: t.TempDir()}}
	res, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L8, System: "You are terse.", User: "say ok", Timeout: 120 * time.Second}})
	t.Logf("err=%v text=%q model=%s in=%d out=%d cost=%.6f", err, res.Text, res.Call.Model, res.Call.InputTokens, res.Call.OutputTokens, res.Call.CostUSD)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := List(ctx, db, time.Time{}, time.Time{}, 0)
	if err != nil || len(rows) != 1 || !rows[0].OK || rows[0].SHA256 != SHA256(Payload("You are terse.", "say ok")) {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	t.Logf("egress_log: %+v", rows[0])
}

// The gateway runs a Claude subscription: its estimated cost does not use up
// the dollar cap (the call cap still counts it); a per-call billed provider's
// cost does. The production stop (2026-12-14): $20.78 of gateway estimates
// refused every question under a $20 cap.
func TestDailyDollarCapSkipsGatewayEstimates(t *testing.T) {
	db := newDB(t)
	f := newFakeAnthropic(t)
	consented(t, db, func(s *Settings) { s.MaxCallsPerDay, s.MaxUSDPerDay = 300, 20 })
	c := anthropicClient(db, f)
	add := func(callID, provider string, cost float64) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO llm_calls (id, point, provider, model, input_tokens, output_tokens, cache_read_tokens, cost_usd, ok, error, at)
			VALUES (?, 'L6', ?, 'claude-opus-5-5', 1, 1, 0, ?, 1, '', ?)`, callID, provider, cost, id.Time(time.Now())); err != nil {
			t.Fatal(err)
		}
	}
	add("g1", llm.ProviderGateway, 25)
	req := Request{Request: llm.Request{Point: llm.L8, User: "say ok"}}
	if _, err := c.Complete(ctx, req); err != nil {
		t.Fatalf("gateway estimates used up the dollar cap: %v", err)
	}
	if calls, cost, err := Today(ctx, db, time.Now()); err != nil || calls != 2 || cost >= 20 {
		t.Fatalf("today calls=%d cost=%v err=%v", calls, cost, err)
	}
	add("a1", llm.ProviderAnthropic, 25)
	if _, err := c.Complete(ctx, req); !errors.Is(err, llm.ErrBudget) {
		t.Fatalf("billed cost over the cap: %v", err)
	}
}
