package policy

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"path/filepath"
	"strings"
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

func addSource(t *testing.T, db *sql.DB, name string) string {
	t.Helper()
	sid := id.New()
	mustExec(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'git', ?, '{}')`, sid, ws, name)
	return sid
}

type sym struct {
	path, name string
	start, end int
}

// putSnapshot stores a done snapshot (files, blobs, code_fts, symbols) as S3/S4 would.
func putSnapshot(t *testing.T, db *sql.DB, sourceID, commit string, files map[string]string, syms []sym) string {
	t.Helper()
	time.Sleep(2 * time.Millisecond) // distinct taken_at
	snapID := id.New()
	mustExec(t, db, `INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, ?, ?, 't', 'done')`,
		snapID, sourceID, commit, id.Now())
	mustExec(t, db, `DELETE FROM code_fts WHERE rowid IN (SELECT f.id FROM files f JOIN snapshots s ON s.id = f.snapshot_id WHERE s.source_id = ?)`, sourceID)
	fileIDs := map[string]int64{}
	for p, content := range files {
		sum := sha256.Sum256([]byte(content))
		hash := hex.EncodeToString(sum[:])
		mustExec(t, db, `INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, content)
		res := mustExec(t, db, `INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, 'typescript', ?, ?)`,
			snapID, p, strings.Count(content, "\n"), hash)
		fileIDs[p], _ = res.LastInsertId()
		mustExec(t, db, `INSERT INTO code_fts (rowid, path, content) VALUES (?, ?, ?)`, fileIDs[p], p, content)
	}
	for _, s := range syms {
		mustExec(t, db, `INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (?, 'function', ?, ?, ?, ?, '')`,
			fileIDs[s.path], s.name, s.path+"#"+s.name, s.start, s.end)
	}
	return snapID
}

const discountV1 = `// 할인액 상한
export const MAX_DISCOUNT = 50000

// 야간할증 시각
export const NIGHT_HOUR = 22

export function calcDiscount(age: number, amount: number) {
  let rate = 1
  if (age < 6) rate = 0.7
  if (amount > MAX_DISCOUNT) throw new BadRequestException('할인 상한을 넘을 수 없습니다')
  // TODO: 2026년 기준 확인
  return amount * rate
}
`

const discountSpec = `describe('calcDiscount', () => {
  it('할인 상한 초과 시 오류', () => { expect(1).toBe(1) })
})
`

const billingDoc = `# 할인액
할인액 상한은 50000원이다
할인 상한을 넘을 수 없습니다
야간할증은 21시 이후 적용한다
`

var discountSyms = []sym{{"src/billing/discount.ts", "MAX_DISCOUNT", 2, 2}, {"src/billing/discount.ts", "NIGHT_HOUR", 5, 5}, {"src/billing/discount.ts", "calcDiscount", 7, 13}}

func seed(t *testing.T, db *sql.DB) (app string) {
	t.Helper()
	app = addSource(t, db, "app")
	putSnapshot(t, db, app, "c1", map[string]string{
		"src/billing/discount.ts":      discountV1,
		"src/billing/discount.spec.ts": discountSpec,
		"src/ui/Button.tsx":            "export const BUTTON_Z_INDEX = 100\n",
	}, discountSyms)
	specs := addSource(t, db, "specs")
	putSnapshot(t, db, specs, "d1", map[string]string{"docs/billing.md": billingDoc}, nil)
	return app
}

func run(t *testing.T, db *sql.DB) Result {
	t.Helper()
	res, err := Run(ctx, db, ws, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// candidateBy returns the live policy candidate whose key ends with suffix.
func candidateBy(t *testing.T, db *sql.DB, suffix string) Candidate {
	t.Helper()
	list, err := List(ctx, db, ws, Filter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if strings.HasSuffix(c.Symbol, suffix) || strings.HasSuffix(c.Key, suffix) {
			return c
		}
	}
	t.Fatalf("no candidate *%s in %d", suffix, len(list))
	return Candidate{}
}

func card(t *testing.T, db *sql.DB, cardID string) cards.Card {
	t.Helper()
	c, err := cards.Get(ctx, db, cardID)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRunMakesGradedCards(t *testing.T) {
	db := openDB(t)
	seed(t, db)
	res := run(t, db)
	if res.Noise["ui_name"] == 0 || res.Signals[SigTest] != 1 {
		t.Errorf("noise %v signals %v", res.Noise, res.Signals)
	}
	calc := candidateBy(t, db, "#calcDiscount")
	kinds := map[string]bool{}
	for _, s := range calc.Signals {
		kinds[s.Kind] = true
	}
	if !kinds[SigConstant] || !kinds[SigCondition] || !kinds[SigTest] || calc.Breakdown["test"] == 0 || calc.Breakdown["domain"] == 0 {
		t.Fatalf("calcDiscount should hold the constant it reads and its test: %+v", calc)
	}
	c := card(t, db, calc.CardID)
	if c.Kind != "policy" || c.Origin != "extracted" || c.Grade != evidence.GradeCode || c.Conflict {
		t.Fatalf("policy card: kind %s origin %s grade %s conflict %v", c.Kind, c.Origin, c.Grade, c.Conflict)
	}
	want := map[string]bool{"`age < 6` 이면 `rate` 를 0.7 로 정한다": false, "`MAX_DISCOUNT` 는 50000 이다": false, "테스트: '할인 상한 초과 시 오류'": false}
	docEv := 0
	for _, cl := range c.Claims {
		if _, ok := want[cl.Text]; ok {
			want[cl.Text] = true
		}
		for _, e := range cl.Evidence {
			if e.Evidence.Kind == evidence.KindDocSection {
				docEv++
			}
		}
	}
	for text, seen := range want {
		if !seen {
			t.Errorf("missing claim %q in %+v", text, c.Claims)
		}
	}
	if docEv == 0 || len(calc.Docs.Matches) == 0 {
		t.Errorf("document match should add doc evidence: docs %+v", calc.Docs)
	}
}

func TestDocumentConflictAndQuestion(t *testing.T) {
	db := openDB(t)
	seed(t, db)
	run(t, db)
	night := candidateBy(t, db, "#NIGHT_HOUR")
	if len(night.Docs.Conflicts) != 1 || night.Docs.Conflicts[0].Value != "22" {
		t.Fatalf("doc 21시 vs code 22 should conflict: %+v", night.Docs)
	}
	if c := card(t, db, night.CardID); !c.Conflict {
		t.Errorf("card should be flagged conflict: %+v", c.Claims)
	}
	qs, err := List(ctx, db, ws, Filter{Kind: KindQuestion})
	if err != nil {
		t.Fatal(err)
	}
	if len(qs) != 1 || qs[0].CardID == "" {
		t.Fatalf("TODO comment should be one question candidate with a card: %+v", qs)
	}
	q := card(t, db, qs[0].CardID)
	if q.Kind != "question" || q.Grade != evidence.GradeCode || !strings.Contains(q.Claims[0].Text, "TODO: 2026년 기준 확인") {
		t.Errorf("question card: %+v", q)
	}
}

func TestRunIsIdempotentAndRecordsChanges(t *testing.T) {
	db := openDB(t)
	app := seed(t, db)
	first := run(t, db)
	second := run(t, db)
	if second.Changes.New != 0 || second.Changes.Changed != 0 || second.Changes.Same != first.Changes.New || second.Cards.ByKind["policy"] != first.Cards.ByKind["policy"] {
		t.Fatalf("second run should change nothing: first %+v second %+v", first, second)
	}
	calc := candidateBy(t, db, "#calcDiscount")
	v2 := strings.Replace(strings.Replace(discountV1, "50000", "60000", 1), "// 야간할증 시각\nexport const NIGHT_HOUR = 22\n", "\n\n", 1)
	putSnapshot(t, db, app, "c2", map[string]string{"src/billing/discount.ts": v2, "src/billing/discount.spec.ts": discountSpec}, discountSyms)
	third := run(t, db)
	if third.Changes.Changed == 0 || third.Changes.Gone == 0 || third.Changes.Events < 2 {
		t.Fatalf("value change and removal should be recorded: %+v", third.Changes)
	}
	d, err := Get(ctx, db, ws, calc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Events) != 1 || d.Events[0].Kind != EventChanged || d.Card == nil || len(d.Links) == 0 {
		t.Fatalf("calcDiscount detail: events %+v card %v links %v", d.Events, d.Card != nil, d.Links)
	}
	all, err := List(ctx, db, ws, Filter{All: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	gone := false
	for _, c := range all {
		if strings.HasSuffix(c.Key, "#NIGHT_HOUR") && c.State == StateGone {
			gone = true
		}
	}
	if !gone {
		t.Error("NIGHT_HOUR candidate should be gone")
	}
}

func addComponent(t *testing.T, db *sql.DB, compID, sourceID, prefix string) {
	t.Helper()
	mustExec(t, db, `INSERT INTO components (id, workspace_id, name, rule, paths_json, source_id) VALUES (?, ?, ?, 'dir', '[]', ?)`, compID, ws, compID, sourceID)
	mustExec(t, db, `INSERT INTO component_files (component_id, source_id, path_prefix) VALUES (?, ?, ?)`, compID, sourceID, prefix)
}

func componentLinks(t *testing.T, db *sql.DB, cardID string) []cards.Link {
	t.Helper()
	all, err := cards.Links(ctx, db, "card", cardID)
	if err != nil {
		t.Fatal(err)
	}
	var out []cards.Link
	for _, l := range all {
		if l.ToKind == "component" {
			out = append(out, l)
		}
	}
	return out
}

// Cards are tied to the component of their main file (longest path_prefix)
// once graph has run, on a later policy run too, and only once.
func TestCardsJoinTheirComponent(t *testing.T) {
	db := openDB(t)
	app := seed(t, db)
	run(t, db) // no components yet: nothing to tie
	calc := candidateBy(t, db, "#calcDiscount")
	if l := componentLinks(t, db, calc.CardID); len(l) != 0 {
		t.Fatalf("no components, yet links %+v", l)
	}
	addComponent(t, db, "c_root", app, "")
	addComponent(t, db, "c_billing", app, "src/billing")
	if res := run(t, db); res.Cards.Components == 0 {
		t.Fatal("the run after graph should tie cards to components")
	}
	l := componentLinks(t, db, calc.CardID)
	if len(l) != 1 || l[0].ToID != "c_billing" || l[0].Rel != "implements" || l[0].Method != "static" {
		t.Fatalf("policy card links: %+v", l)
	}
	if got := bodyComponent(string(card(t, db, calc.CardID).Body)); got != "c_billing" {
		t.Errorf("body component %q", got)
	}
	qs, err := List(ctx, db, ws, Filter{Kind: KindQuestion})
	if err != nil {
		t.Fatal(err)
	}
	if l := componentLinks(t, db, qs[0].CardID); len(l) != 1 || l[0].ToID != "c_billing" || l[0].Rel != "asks_about" {
		t.Errorf("question card links: %+v", l)
	}
	if res := run(t, db); res.Cards.Components != 0 {
		t.Errorf("third run should change nothing, moved %d", res.Cards.Components)
	}
}
