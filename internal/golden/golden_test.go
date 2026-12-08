package golden

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

var ctx = context.Background()

const ws = "WS1"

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

func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// fixture: 30 policy candidates, 3 impact runs (two with the same changed
// file — only the newest counts) and a finished eval run with 4 answers
// (one failed).
func fixture(t *testing.T) *sql.DB {
	t.Helper()
	db := newDB(t)
	for i := range 30 {
		sig, _ := json.Marshal([]map[string]any{{"kind": "condition", "source": "be", "path": fmt.Sprintf("src/p%d.ts", i), "startLine": 10 + i,
			"text": "if (x > LIMIT) throw", "message": "한도를 넘었습니다", "literals": []string{}}})
		exec(t, db, `INSERT INTO policy_candidates (id, workspace_id, snapshot_group, signals_json, score, input_hash, state, kind, cand_key, title, source, path, symbol_path)
			VALUES (?, ?, 'g', ?, ?, 'h', 'live', 'policy', ?, ?, 'be', ?, ?)`,
			fmt.Sprint("P", i), ws, string(sig), float64(100-i), fmt.Sprintf("be|src/p%d.ts#f", i), fmt.Sprint("규칙 ", i), fmt.Sprintf("src/p%d.ts", i), fmt.Sprintf("src/p%d.ts#f", i))
	}
	graph := func(seed string, files ...string) string {
		g := impact.Graph{Seeds: []impact.Node{{Source: "be", Path: seed}}}
		for i, f := range files {
			g.Ranked = append(g.Ranked, impact.Ranked{Source: "be", Path: f, Score: 1 - float64(i)/10, Reasons: []string{"node"}})
		}
		b, _ := json.Marshal(g)
		return string(b)
	}
	exec(t, db, `INSERT INTO impact_runs (id, workspace_id, input_json, graph_json, created_at, state) VALUES
		('R1', ?, '{"kind":"symbols","targets":["be:src/a.ts"]}', ?, '2026-11-20T00:00:00.000Z', 'done'),
		('R2', ?, '{"kind":"symbols","targets":["be:src/a.ts"]}', ?, '2026-11-21T00:00:00.000Z', 'done'),
		('R3', ?, '{"kind":"symbols","targets":["be:src/b.ts"]}', ?, '2026-11-19T00:00:00.000Z', 'done'),
		('R4', ?, '{"kind":"symbols","targets":["be:src/c.ts"]}', '{}', '2026-11-22T00:00:00.000Z', 'failed')`,
		ws, graph("src/a.ts", "src/old.ts"), ws, graph("src/a.ts", "src/a1.ts", "src/a2.ts", "src/a3.ts"), ws, graph("src/b.ts", "src/b1.ts", "src/b2.ts"), ws)

	exec(t, db, `INSERT INTO eval_runs (id, workspace_id, config_json, started_at, state) VALUES ('E1', ?, '{}', '2026-11-20T00:00:00.000Z', 'done')`, ws)
	exec(t, db, `INSERT INTO ask_threads (id, workspace_id, title, created_at) VALUES ('T', ?, 't', '2026-11-20T00:00:00.000Z')`, ws)
	for i := range 4 {
		item, _ := json.Marshal(map[string]any{"id": fmt.Sprint("I", i), "type": "policy", "question": fmt.Sprint("질문 ", i), "expected": "정답", "refs": []string{}, "answerable": true})
		answer := `{"mode":"llm","claims":[{"text":"답 문장","grade":"G2","conflict":false,"evidence":[]}],"unknowns":[],"unseen":[],"removed":[]}`
		exec(t, db, `INSERT INTO ask_turns (id, thread_id, question, pack_json, answer_json, created_at) VALUES (?, 'T', 'q', '{}', ?, '2026-11-20T00:00:00.000Z')`, fmt.Sprint("U", i), answer)
		errText := sql.NullString{}
		if i == 3 {
			errText = sql.NullString{String: "실패", Valid: true}
		}
		exec(t, db, `INSERT INTO eval_results (run_id, item_id, turn_id, ord, item_json, error) VALUES ('E1', ?, ?, ?, ?, ?)`, fmt.Sprint("I", i), fmt.Sprint("U", i), i, string(item), errText)
	}
	return db
}

func keys(q Queue, kind string) []string {
	var out []string
	for _, it := range q.Items {
		if it.Kind == kind {
			out = append(out, it.Key)
		}
	}
	return out
}

func TestDrawIsReproducible(t *testing.T) {
	db := fixture(t)
	p := Params{Seed: "s1", Policy: 10, Impact: 4, Answer: 5}
	a, err := Draw(ctx, db, ws, p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Draw(ctx, db, ws, p)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a.Items, b.Items) {
		t.Fatal("same seed gave a different queue")
	}
	c, err := Draw(ctx, db, ws, Params{Seed: "s2", Policy: 10, Impact: 4, Answer: 5})
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(keys(a, KindPolicy), keys(c, KindPolicy)) {
		t.Fatal("another seed gave the same policy sample")
	}
	want := map[string]int{KindPolicy: 10, KindImpact: 4, KindAnswer: 3}
	for _, pr := range a.Progress {
		if pr.Sampled != want[pr.Kind] || pr.Judged != 0 || pr.Empty != "" {
			t.Errorf("progress %+v, want %d sampled", pr, want[pr.Kind])
		}
	}
	// Impact: R2 (newest for src/a.ts) and R3 in turn — R1's older result and the failed R4 are not drawn.
	imp := keys(a, KindImpact)
	for _, k := range imp {
		if strings.Contains(k, "old.ts") || strings.Contains(k, "src/c.ts") {
			t.Errorf("impact sample has %s", k)
		}
	}
	a1, b1 := 0, 0
	for _, k := range imp {
		if strings.HasPrefix(k, "be:src/a.ts → ") {
			a1++
		} else if strings.HasPrefix(k, "be:src/b.ts → ") {
			b1++
		}
	}
	if a1 != 2 || b1 != 2 {
		t.Errorf("impact not spread over changed files: %v", imp)
	}
	for _, it := range a.Items {
		switch it.Kind {
		case KindPolicy:
			if it.Ref.Line == 0 || it.Ref.Path == "" || it.Ref.CandID == "" || len(it.Lines) == 0 {
				t.Errorf("policy item %+v", it)
			}
		case KindImpact:
			if it.Ref.RunID == "" || it.Ref.Rank == 0 || it.Ref.Seed == "" {
				t.Errorf("impact item %+v", it)
			}
		case KindAnswer:
			if it.Ref.RunID != "E1" || it.Ref.ItemID == "I3" || it.Title == "" {
				t.Errorf("answer item %+v", it)
			}
		}
	}
}

func TestDrawEmptyWorkspace(t *testing.T) {
	q, err := Draw(ctx, newDB(t), ws, Params{})
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Items) != 0 || len(q.Progress) != 3 {
		t.Fatalf("queue %+v", q)
	}
	for _, p := range q.Progress {
		if p.Empty == "" {
			t.Errorf("%s: no reason for the empty sample", p.Kind)
		}
	}
}

func TestJudgeUndoAndSummary(t *testing.T) {
	db := fixture(t)
	q, err := Draw(ctx, db, ws, Params{Policy: 3, Impact: 1, Answer: 1})
	if err != nil {
		t.Fatal(err)
	}
	it := q.Items[0]
	j1, err := Judge(ctx, db, ws, Judgment{Kind: it.Kind, Key: it.Key, Ref: it.Ref, Verdict: Confirmed, Note: " 맞음 "})
	if err != nil || j1.Note != "맞음" || j1.Origin != OriginLocal {
		t.Fatal(j1, err)
	}
	if _, err := Judge(ctx, db, ws, Judgment{Kind: it.Kind, Key: it.Key, Ref: it.Ref, Verdict: Rejected}); err != nil {
		t.Fatal(err)
	}
	q2, _ := Draw(ctx, db, ws, Params{Policy: 3, Impact: 1, Answer: 1})
	if q2.Items[0].Judgment == nil || q2.Items[0].Judgment.Verdict != Rejected || q2.Progress[0].Judged != 1 {
		t.Fatalf("after judge: %+v %+v", q2.Items[0].Judgment, q2.Progress[0])
	}
	// Undo brings the first judgment back, a second undo makes it unjudged.
	back, err := Undo(ctx, db, ws, it.Kind, it.Key)
	if err != nil || back == nil || back.Verdict != Confirmed || back.Note != "맞음" {
		t.Fatal(back, err)
	}
	back, err = Undo(ctx, db, ws, it.Kind, it.Key)
	if err != nil || back != nil {
		t.Fatal(back, err)
	}
	if _, err := Undo(ctx, db, ws, it.Kind, it.Key); !errors.Is(err, ErrNotFound) {
		t.Fatal("undo of nothing:", err)
	}

	for _, j := range []Judgment{
		{Kind: KindPolicy, Key: "a", Verdict: Confirmed}, {Kind: KindPolicy, Key: "b", Verdict: Rejected},
		{Kind: KindImpact, Key: "c", Verdict: Unsure}, {Kind: KindAnswer, Key: "d", Verdict: Confirmed},
	} {
		if _, err := Judge(ctx, db, ws, j); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Summarize(ctx, db, ws)
	if err != nil {
		t.Fatal(err)
	}
	if s.All.Confirmed != 2 || s.All.Rejected != 1 || s.All.Unsure != 1 || *s.All.Value != 2.0/3 ||
		*s.Kinds[0].Value != 0.5 || s.Kinds[1].Value != nil || *s.Kinds[2].Value != 1 {
		t.Fatalf("summary %+v", s)
	}
}

func TestJudgeRejectsBadInput(t *testing.T) {
	db := newDB(t)
	for _, j := range []Judgment{
		{Kind: "card", Key: "a", Verdict: Confirmed},
		{Kind: KindPolicy, Key: " ", Verdict: Confirmed},
		{Kind: KindPolicy, Key: "a", Verdict: "approve"},
		{Kind: KindPolicy, Key: "a", Verdict: Confirmed, Note: strings.Repeat("가", MaxNoteRunes+1)},
	} {
		if _, err := Judge(ctx, db, ws, j); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", j, err)
		}
	}
}

func TestExportImport(t *testing.T) {
	db := newDB(t)
	ref := Ref{Source: "be", Path: "src/p.ts", Line: 3, Symbol: "src/p.ts#f", CandID: "P1"}
	if _, err := Judge(ctx, db, ws, Judgment{Kind: KindPolicy, Key: "k1", Ref: ref, Verdict: Confirmed, Note: "메모는 내보내지 않음"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Judge(ctx, db, ws, Judgment{Kind: KindImpact, Key: "k2", Verdict: Rejected}); err != nil {
		t.Fatal(err)
	}
	data, err := Export(ctx, db, ws, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "메모") || strings.Contains(string(data), "note") {
		t.Fatalf("export carries the note: %s", data)
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil || f.Set != SetOwn || f.Workspace.ID != ws || len(f.Judgments) != 2 || f.Judgments[0].Ref != ref {
		t.Fatalf("file %+v %v", f, err)
	}

	// Into another database of the same workspace: one judged here already (kept), one bad row, one twice.
	other := newDB(t)
	if _, err := Judge(ctx, other, ws, Judgment{Kind: KindImpact, Key: "k2", Verdict: Confirmed}); err != nil {
		t.Fatal(err)
	}
	f.Judgments = append(f.Judgments, FileJudgment{Kind: KindPolicy, Key: "k3", Verdict: "maybe"}, FileJudgment{Kind: KindPolicy, Key: "k1", Verdict: Rejected})
	data, _ = json.Marshal(f)
	res, err := Import(ctx, other, ws, data, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 1 || res.Skipped != 1 || len(res.Failed) != 2 || res.Failed[0].Index != 2 || res.Failed[1].Index != 3 {
		t.Fatalf("import %+v", res)
	}
	list, _ := List(ctx, other, ws)
	if len(list) != 2 || list[0].Origin != OriginImport || list[0].Verdict != Confirmed || list[0].Ref != ref || list[1].Verdict != Confirmed || list[1].Origin != OriginLocal {
		t.Fatalf("after import %+v", list)
	}

	// Another workspace's file, a demo set and a wrong format are refused whole.
	if _, err := Import(ctx, other, "WS2", data, ImportOptions{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("other workspace: %v", err)
	}
	if res, err := Import(ctx, newDB(t), "WS2", data, ImportOptions{AnyWorkspace: true}); err != nil || res.Added != 2 {
		t.Errorf("any workspace: %+v %v", res, err)
	}
	demo := f
	demo.Set = "demo"
	data, _ = json.Marshal(demo)
	if _, err := Import(ctx, other, ws, data, ImportOptions{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("demo set: %v", err)
	}
	if _, err := Import(ctx, other, ws, []byte(`{"format":"x"}`), ImportOptions{}); !errors.Is(err, ErrInvalid) {
		t.Errorf("format: %v", err)
	}
}
