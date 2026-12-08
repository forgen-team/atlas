package eval

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/jobs"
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
	asktest.Seed(t, st.DB(), ws)
	return st.DB()
}

type fakeQueue struct{ inputs []any }

func (q *fakeQueue) Enqueue(_ context.Context, kind, _ string, input any, _ string) (jobs.Job, bool, error) {
	q.inputs = append(q.inputs, input)
	return jobs.Job{Kind: kind}, true, nil
}

func mustCreate(t *testing.T, db *sql.DB, it Item) Item {
	t.Helper()
	got, err := CreateItem(ctx, db, ws, it)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestItemCRUDAndTypeRules(t *testing.T) {
	db := openDB(t)
	it := mustCreate(t, db, Item{Type: TypePolicy, Question: " 토큰 유효 시간은? ", Expected: "30분", Refs: []string{"src/auth/token.ts", " ", "src/auth/token.ts"}, Answerable: true,
		Change: []string{"x"}})
	if it.Question != "토큰 유효 시간은?" || !reflect.DeepEqual(it.Refs, []string{"src/auth/token.ts"}) || len(it.Change) != 0 {
		t.Fatalf("normalized = %+v", it)
	}
	trap := mustCreate(t, db, Item{Type: TypeTrap, Question: "배포 승인자는?", Answerable: true})
	if trap.Answerable {
		t.Fatal("a trap is never answerable")
	}
	for _, bad := range []Item{{Type: "nope", Question: "q"}, {Type: TypeFlow, Question: ""}, {Type: TypeFlow, Question: "q", Answerable: true}} {
		if _, err := CreateItem(ctx, db, ws, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: err = %v", bad, err)
		}
	}
	it.Expected = "30분(ttl)"
	if _, err := UpdateItem(ctx, db, ws, it.ID, it); err != nil {
		t.Fatal(err)
	}
	got, err := GetItem(ctx, db, ws, it.ID)
	if err != nil || got.Expected != "30분(ttl)" || got.CreatedAt != it.CreatedAt {
		t.Fatalf("updated = %+v, %v", got, err)
	}
	if err := DeleteItem(ctx, db, ws, trap.ID); err != nil {
		t.Fatal(err)
	}
	if err := DeleteItem(ctx, db, ws, trap.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete = %v", err)
	}
	if _, err := GetItem(ctx, db, "other", it.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("items are scoped to the workspace")
	}
}

func TestImportExportRoundTrip(t *testing.T) {
	db := openDB(t)
	mustCreate(t, db, Item{Type: TypeImpact, Question: "token.ts 를 바꾸면?", Expected: "button", Answerable: true,
		Change: []string{"src/auth/token.ts"}, Breaks: []string{"src/ui/button.ts", "login"}, Refs: []string{"PR #12"}, Note: "예시, 쉼표, \"따옴표\""})
	mustCreate(t, db, Item{Type: TypeTrap, Question: "배포 승인자는?"})
	before, err := ListItems(ctx, db, ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{FormatJSON, FormatCSV} {
		var buf bytes.Buffer
		if err := Export(ctx, db, ws, format, &buf); err != nil {
			t.Fatal(err)
		}
		other := openDB(t)
		res, err := Import(ctx, other, ws, "", buf.Bytes()) // the format is guessed
		if err != nil || res.Created != 2 {
			t.Fatalf("%s import = %+v, %v\n%s", format, res, err, buf.String())
		}
		after, err := ListItems(ctx, other, ws)
		if err != nil {
			t.Fatal(err)
		}
		for i := range after {
			a, b := after[i], before[i]
			a.ID, a.CreatedAt, a.UpdatedAt, b.ID, b.CreatedAt, b.UpdatedAt = "", "", "", "", "", ""
			if !reflect.DeepEqual(a, b) {
				t.Errorf("%s round trip:\n got %+v\nwant %+v", format, a, b)
			}
		}
		again, err := Import(ctx, other, ws, format, buf.Bytes())
		if err != nil || again.Created != 0 || again.Skipped != 2 {
			t.Fatalf("%s re-import = %+v, %v", format, again, err)
		}
	}
}

func TestImportRejectsTheWholeFileWithLineNumbers(t *testing.T) {
	db := openDB(t)
	csv := "type,question,expected\nflow,흐름은?,접수→결제\nbogus,질문,x\npolicy,,x\n"
	_, err := Import(ctx, db, ws, FormatCSV, []byte(csv))
	var ie *ImportError
	if !errors.As(err, &ie) || !errors.Is(err, ErrInvalid) || len(ie.Lines) != 2 || ie.Lines[0].Line != 2 || ie.Lines[1].Line != 3 {
		t.Fatalf("err = %v", err)
	}
	if items, _ := ListItems(ctx, db, ws); len(items) != 0 {
		t.Fatalf("stored %d items from a rejected file", len(items))
	}
}

// startAndRun stores a run and executes it in place of the job queue.
func startAndRun(t *testing.T, db *sql.DB, opt Options) Run {
	t.Helper()
	q := &fakeQueue{}
	r, err := Start(ctx, db, q, ws, opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.inputs) != 1 || q.inputs[0].(JobInput).RunID != r.ID {
		t.Fatalf("queued %v", q.inputs)
	}
	done, err := Execute(ctx, db, nil, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.State != StateDone || done.Done != done.Total {
		t.Fatalf("run = %+v", done)
	}
	return done
}

func TestRunAsksEachItemWithoutLLMAndMeasuresWhatItCan(t *testing.T) {
	db := openDB(t)
	flow := mustCreate(t, db, Item{Type: TypeFlow, Question: "인증 토큰은 어디서 만들어지나", Expected: "createAuthToken", Answerable: true, Refs: []string{"src/auth/token.ts"}})
	mustCreate(t, db, Item{Type: TypeImpact, Question: "token.ts 를 바꾸면 어디가 깨지나", Expected: "없음", Answerable: true,
		Change: []string{"src/auth/token.ts"}, Breaks: []string{"src/ui/button.ts"}})
	mustCreate(t, db, Item{Type: TypeTrap, Question: "배포 승인 위원회의 회의 주기는"})
	r := startAndRun(t, db, Options{Pilot: true, Repeat: 2, NoLLM: true})
	if r.Config.LLM || r.Config.Provider != "none" || r.Config.SnapshotGroup == "" || len(r.Config.ItemIDs) != 3 {
		t.Fatalf("config = %+v", r.Config)
	}
	d, err := GetDetail(ctx, db, ws, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	first := d.Results[0]
	if first.Item.ID != flow.ID || first.Turn == nil || first.Turn.Answer.Mode != "pack_only" || first.Turn2ID == "" || first.Turn2ID == first.TurnID {
		t.Fatalf("first result = %+v", first)
	}
	if first.Facts.PackItems == 0 || first.Facts.Citations != first.Facts.PackItems || !SameSet(first.Facts.Set, first.Facts.Set2) {
		t.Fatalf("facts = %+v", first.Facts)
	}
	imp := d.Results[1]
	// the seed has no extracted graph: the analysis fails and the broken place counts as missed
	if imp.ImpactRunID == "" || len(imp.Facts.Breaks) != 1 || imp.Facts.Breaks[0].Found || imp.Facts.ImpactError == "" || imp.ImpactLabel == "" {
		t.Fatalf("impact result = %+v", imp)
	}
	var turns int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ask_turns`).Scan(&turns); err != nil || turns != 6 {
		t.Fatalf("turns = %d, %v (3 items × 2)", turns, err)
	}
	_, m, err := RunMetrics(ctx, db, ws, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c := metric(t, m, MCitation); c.Status != StatusPass || c.Num != c.Den || c.Den == 0 {
		t.Fatalf("citation = %+v", c)
	}
	if rep := metric(t, m, MReproducibility); rep.Status != StatusPass || rep.Den != 3 {
		t.Fatalf("reproducibility = %+v", rep)
	}
	for _, key := range []string{MEvidence, MCorrectness, MUsefulness, MUnknown} {
		if got := metric(t, m, key); got.Status != StatusPending {
			t.Errorf("%s = %s, want pending", key, got.Status)
		}
	}
	if m.Pending != 3 {
		t.Fatalf("pending = %d", m.Pending)
	}
	md := Markdown(r, m, mustRows(t, db, r.ID))
	if !strings.Contains(md, "사용자 판정 대기") || !strings.Contains(md, "| 재현성 [실측·자동] | 100% (3/3)") {
		t.Fatalf("report:\n%s", md)
	}
}

func mustRows(t *testing.T, db *sql.DB, runID string) []Row {
	t.Helper()
	_, rows, err := Rows(ctx, db, ws, runID)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestSaveJudgmentFeedsTheMetrics(t *testing.T) {
	db := openDB(t)
	flow := mustCreate(t, db, Item{Type: TypeFlow, Question: "인증 토큰은 어디서 만들어지나", Expected: "createAuthToken", Answerable: true})
	trap := mustCreate(t, db, Item{Type: TypeTrap, Question: "배포 승인 위원회의 회의 주기는"})
	r := startAndRun(t, db, Options{NoLLM: true})
	d, err := GetDetail(ctx, db, ws, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	ref := d.Results[0].Turn.Pack.Items[0].Ref
	j, err := SaveJudgment(ctx, db, ws, r.ID, flow.ID, Judgment{Correctness: Partial, Usefulness: 4, SaidUnknown: no(),
		Evidence: []EvidenceJudgment{{-1, ref, true}, {-1, ref, false}}})
	if err != nil || j.JudgedAt == "" || len(j.Evidence) != 1 {
		t.Fatalf("judgment = %+v, %v", j, err)
	}
	if _, err := SaveJudgment(ctx, db, ws, r.ID, trap.ID, Judgment{Usefulness: 3, SaidUnknown: no()}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Judgment{{Correctness: "maybe"}, {Usefulness: 6}, {Claims: []ClaimJudgment{{0, true}}}, {Evidence: []EvidenceJudgment{{-1, "", true}}}} {
		if _, err := SaveJudgment(ctx, db, ws, r.ID, flow.ID, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: err = %v", bad, err)
		}
	}
	if _, err := SaveJudgment(ctx, db, ws, r.ID, "nope", Judgment{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown item: %v", err)
	}
	var honest int
	if err := db.QueryRow(`SELECT honest_unknown FROM eval_results WHERE run_id = ? AND item_id = ?`, r.ID, trap.ID).Scan(&honest); err != nil || honest != 0 {
		t.Fatalf("trap answered without 모름: honest = %d, %v", honest, err)
	}
	_, m, err := RunMetrics(ctx, db, ws, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Judged != 2 || m.Pending != 0 {
		t.Fatalf("judged %d pending %d", m.Judged, m.Pending)
	}
	if c := metric(t, m, MCorrectness); !near(c.Value, 0.5) {
		t.Fatalf("correctness = %+v", c)
	}
	if u := metric(t, m, MUnknown); u.Status != StatusFail || u.Display != "함정 0/1 · 잘못된 모름 0% (0/1)" {
		t.Fatalf("unknown = %+v", u)
	}
	if e := metric(t, m, MEvidence); !near(e.Value, 1) {
		t.Fatalf("evidence = %+v", e)
	}
}

func TestStartRejectsEmptySetAndBadRepeat(t *testing.T) {
	db := openDB(t)
	if _, err := Start(ctx, db, &fakeQueue{}, ws, Options{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty: %v", err)
	}
	mustCreate(t, db, Item{Type: TypeTrap, Question: "q"})
	if _, err := Start(ctx, db, &fakeQueue{}, ws, Options{Repeat: 3}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("repeat 3: %v", err)
	}
}
