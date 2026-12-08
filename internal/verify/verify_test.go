package verify

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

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

// fixture: a snapshot with discount.ts, PR #12 and its evidence.
type fixture struct {
	db                    *sql.DB
	code, wide, pr, ghost evidence.Evidence
}

func setup(t *testing.T) fixture {
	t.Helper()
	db := openDB(t)
	exec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('src', 'ws', 'git', 'pay', '{}')`)
	exec(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('snap', 'src', 'abcdef1234', ?, 't', 'done')`, id.Now())
	sum := sha256.Sum256([]byte(discountTS))
	hash := hex.EncodeToString(sum[:])
	exec(t, db, `INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, discountTS)
	exec(t, db, `INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES ('snap', 'src/discount.ts', 'typescript', 10, ?)`, hash)
	exec(t, db, `INSERT INTO raw_items (id, source_id, kind, external_id, title, body, body_hash) VALUES ('pr12', 'src', 'pr', '12', '할인 정률 변경', '정률을 30%로 바꾼다. 이유: 고시 개정', 'h')`)
	f := fixture{db: db}
	var err error
	if f.code, err = evidence.CodeSpan(ctx, db, "ws", "snap", "src/discount.ts", 4, 9, ""); err != nil {
		t.Fatal(err)
	}
	if f.pr, err = evidence.ItemQuote(ctx, db, "ws", "pr12", evidence.KindPR, "정률을 30%로 바꾼다. 이유: 고시 개정"); err != nil {
		t.Fatal(err)
	}
	f.pr.Locator.PRNumber = 12
	f.wide = f.code
	f.wide.Locator.StartLine, f.wide.Locator.EndLine = 4, 200 // lines past the end of the file
	f.ghost = evidence.Evidence{Kind: evidence.KindPR, Quote: "정률 변경", Locator: evidence.Locator{PRNumber: 999},
		Anchor: evidence.Anchor{ContentVersion: "x"}}
	for _, ev := range []*evidence.Evidence{&f.code, &f.wide, &f.pr, &f.ghost} {
		if err := evidence.Save(ctx, db, ev); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func TestFormatPack(t *testing.T) {
	f := setup(t)
	p := NewPack([]evidence.Evidence{f.code, f.pr})
	text := p.Format()
	if !strings.HasPrefix(text, "E1 [code pay/src/discount.ts:4-9 @abcdef1]\n```ts\nexport function calcDiscount") {
		t.Fatalf("code item:\n%s", text)
	}
	if !strings.Contains(text, `E2 [pr #12 `) || !strings.Contains(text, `"정률을 30%로 바꾼다. 이유: 고시 개정"`) {
		t.Fatalf("pr item:\n%s", text)
	}
	if got := p.EvidenceIDs(); len(got) != 2 || got[0] != f.code.ID {
		t.Fatalf("ids %v", got)
	}
}

// Every kind of fabrication in a fake model output is removed (S15 check).
func TestCheckRemovesFabrications(t *testing.T) {
	f := setup(t)
	p := NewPack([]evidence.Evidence{f.code, f.pr, f.wide, f.ghost}) // E1 code, E2 pr, E3 out of range, E4 missing PR
	in := []Sentence{
		{Text: "총액이 15000 미만이면 1500 원을 낸다.", EvidenceIDs: []string{"E1"}},                    // 0 kept (code)
		{Text: "총액이 15000 미만이면 1500 원을 낸다.", EvidenceIDs: []string{"E9"}},                    // 1 wrong id → unknown
		{Text: "총액이 20000 미만이면 1500 원을 낸다.", EvidenceIDs: []string{"E1"}},                    // 2 number not in code
		{Text: "`calcRebate` 함수가 할인 금액을 계산한다.", EvidenceIDs: []string{"E1"}},               // 3 identifier not in code
		{Text: "`calcDiscount` 함수가 할인 금액을 계산한다.", EvidenceIDs: []string{"E3"}},                  // 4 lines out of range → unknown
		{Text: "PR #999 에서 정률을 바꿨다.", EvidenceIDs: []string{"E2"}},                           // 5 PR number not in evidence
		{Text: "정률 변경 PR 이 있다.", EvidenceIDs: []string{"E4"}},                                // 6 PR not stored → unknown
		{Text: "PR #12 에서 정률을 30% 로 바꿨다 (E2).", EvidenceIDs: []string{"E2"}},                 // 7 kept (doc), mark removed
		{Text: "정률을 바꿨다.", EvidenceIDs: []string{"E2"}, Quote: "정률을 50%로 바꾼다"},               // 8 quote not in evidence
		{Text: "`calcDiscount` 는 `DISCOUNT_RATE` 를 곱한다.", EvidenceIDs: []string{"E1", "E9", "E3"}}, // 9 kept, E9/E3 removed
		{Text: "  ", EvidenceIDs: []string{"E1"}},                                            // 10 empty
	}
	res, err := Check(ctx, f.db, p, in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ status, reason string }{
		{StatusKept, ""}, {StatusUnknown, ReasonNoEvidence}, {StatusDropped, ReasonLiteralMissing}, {StatusDropped, ReasonLiteralMissing},
		{StatusUnknown, ReasonNoEvidence}, {StatusDropped, ReasonLiteralMissing}, {StatusUnknown, ReasonNoEvidence},
		{StatusKept, ""}, {StatusDropped, ReasonQuoteMismatch}, {StatusKept, ""}, {StatusDropped, ReasonEmpty},
	}
	for i, w := range want {
		if e := res.Log[i]; e.Status != w.status || e.Reason != w.reason {
			t.Errorf("sentence %d %q: got %s/%s want %s/%s (removed %v missing %v)", i, in[i].Text, e.Status, e.Reason, w.status, w.reason, e.Removed, e.Missing)
		}
	}
	if len(res.Kept) != 3 || len(res.Unknowns) != 3 || res.Dropped() != 8 {
		t.Fatalf("kept %d unknowns %d dropped %d", len(res.Kept), len(res.Unknowns), res.Dropped())
	}
	if g := res.Kept[0].Grade; g != evidence.GradeCode {
		t.Errorf("code sentence grade %s", g)
	}
	if k := res.Kept[1]; k.Grade != evidence.GradeDoc || k.Text != "PR #12 에서 정률을 30% 로 바꿨다." {
		t.Errorf("pr sentence %+v", k)
	}
	if r := res.Log[9].Removed; len(r) != 2 || r[0].Reason != "unknown_id" || r[1].Reason != ReasonLineRange {
		t.Errorf("removals %+v", r)
	}
	if r := res.Log[6].Removed; len(r) != 1 || r[0].Reason != ReasonPRMissing {
		t.Errorf("ghost PR removal %+v", r)
	}
}

func TestCheckAllowedAndOrphaned(t *testing.T) {
	f := setup(t)
	orphan := f.code
	orphan.ID, orphan.State = "", evidence.StateOrphaned
	if err := evidence.Save(ctx, f.db, &orphan); err != nil {
		t.Fatal(err)
	}
	p := NewPack([]evidence.Evidence{f.code, f.pr, orphan})
	res, err := Check(ctx, f.db, p, []Sentence{
		{Text: "`calcDiscount` 가 있다.", EvidenceIDs: []string{"E1"}},
		{Text: "`calcDiscount` 가 있다.", EvidenceIDs: []string{"e3"}},
	}, Options{Allowed: []string{"E2", "E3"}})
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Log[0].Removed; res.Log[0].Status != StatusUnknown || r[0].Reason != "not_allowed" {
		t.Fatalf("not allowed: %+v", res.Log[0])
	}
	if r := res.Log[1].Removed; res.Log[1].Status != StatusUnknown || r[0].Reason != ReasonOrphaned {
		t.Fatalf("orphaned: %+v", res.Log[1])
	}
}

func TestRecordStoresLog(t *testing.T) {
	f := setup(t)
	exec(t, f.db, `INSERT INTO llm_calls (id, point, provider, model, ok, at) VALUES ('c1', 'L2', 'anthropic', 'm', 1, '2026')`)
	exec(t, f.db, `INSERT INTO llm_outputs (llm_call_id, raw, verify_log_json) VALUES ('c1', '{}', '[]')`)
	res, err := Check(ctx, f.db, NewPack([]evidence.Evidence{f.code}), []Sentence{{Text: "x 1", EvidenceIDs: []string{"E1"}}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := Record(ctx, f.db, "c1", []TargetLog{{Target: "card1", Field: "claims", Log: res.Log}}); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := f.db.QueryRow(`SELECT verify_log_json FROM llm_outputs WHERE llm_call_id = 'c1'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, `"target":"card1"`) || !strings.Contains(raw, `"reason":"literal_missing"`) {
		t.Fatalf("log %s", raw)
	}
}

func TestCleanText(t *testing.T) {
	for in, want := range map[string]string{"A 이다 (E3).": "A 이다.", "B [E1, E2]": "B", " C E4": "C", "E-1 키": "E-1 키"} {
		if got := CleanText(in); got != want {
			t.Errorf("%q → %q want %q", in, got, want)
		}
	}
}
