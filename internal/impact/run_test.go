package impact

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

// gitRepo makes a BE clone: main has service.ts, branch feature edits a line
// inside calcDiscount and adds a file the snapshot does not know. It returns the
// folder and the feature commit.
func gitRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	g := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(p, content string) {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g("init", "-q", "-b", "main")
	write("src/pay/service.ts", serviceTS)
	g("add", ".")
	g("commit", "-q", "-m", "init")
	g("checkout", "-q", "-b", "feature")
	write("src/pay/service.ts", strings.Replace(serviceTS, "0.3", "0.2", 1))
	write("src/new.ts", "export const x = 1\n")
	g("add", ".")
	g("commit", "-q", "-m", "change rate")
	return dir, g("rev-parse", "HEAD")
}

func TestDiffInputSeedsTouchedSymbols(t *testing.T) {
	dir, _ := gitRepo(t)
	db := fixture(t, dir)
	g, err := Analyze(ctx, db, Input{Kind: KindDiff, Source: "shop-backend", Base: "main", Head: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Seeds) != 1 || g.Seeds[0].ID != sid(symCalc) {
		t.Fatalf("seeds = %+v", g.Seeds)
	}
	if g.Diff == nil || len(g.Diff.Files) != 2 {
		t.Fatalf("diff = %+v", g.Diff)
	}
	for _, f := range g.Diff.Files {
		switch f.Path {
		case "src/pay/service.ts":
			if !f.InIndex || len(f.Ranges) != 1 || f.Ranges[0] != [2]int{4, 4} {
				t.Errorf("service.ts = %+v", f)
			}
		case "src/new.ts":
			if f.InIndex || f.Status != "A" {
				t.Errorf("new.ts = %+v", f)
			}
		}
	}
	if _, ok := byID(g)[sid(symFetch)]; !ok {
		t.Error("diff walk should reach the frontend http caller")
	}
	if _, err := Analyze(ctx, db, Input{Kind: KindDiff, Source: "shop-backend", Base: "main", Head: "nope"}); err == nil {
		t.Error("unknown revision accepted")
	}
}

func addPR(t *testing.T, db interface {
	Exec(string, ...any) (sql.Result, error)
}, merge string) {
	t.Helper()
	meta, _ := json.Marshal(map[string]any{"repo": "shop-backend", "id": 7, "state": "MERGED", "source_branch": "feature", "destination_branch": "main", "merge_commit": merge})
	if _, err := db.Exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('BB', ?, 'bitbucket', 'bb', '{}') ON CONFLICT DO NOTHING`, wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM raw_items WHERE source_id = 'BB'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO raw_items (id, source_id, kind, external_id, title, body, meta_json, body_hash, updated_at)
		VALUES ('PR7', 'BB', 'pr', 'shop-backend#7', '요율 변경', 'b', ?, 'h', '2026-01-01')`, string(meta)); err != nil {
		t.Fatal(err)
	}
}

func TestPRInputUsesMergeCommitOrBranches(t *testing.T) {
	dir, head := gitRepo(t)
	db := fixture(t, dir)
	for _, merge := range []string{head, "deadbeefdeadbeef"} {
		addPR(t, db, merge)
		g, err := Analyze(ctx, db, Input{Kind: KindPR, PR: 7})
		if err != nil {
			t.Fatalf("merge %s: %v", merge, err)
		}
		if g.Diff == nil || g.Diff.PR == nil || g.Diff.PR.Title != "요율 변경" || len(g.Seeds) != 1 || g.Seeds[0].ID != sid(symCalc) {
			t.Fatalf("merge %s: diff %+v seeds %+v", merge, g.Diff, g.Seeds)
		}
	}
	if _, err := Analyze(ctx, db, Input{Kind: KindPR, PR: 8}); err == nil || !strings.Contains(err.Error(), "#8") {
		t.Errorf("unknown PR: %v", err)
	}
}

func TestExecuteStoresRunPredictionAndMarkdown(t *testing.T) {
	db := fixture(t, "")
	r, err := Create(ctx, db, wsID, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}, Depth: 3, Prediction: "PayPage, 결제 화면"})
	if err != nil {
		t.Fatal(err)
	}
	done, err := Execute(ctx, db, nil, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.State != StateDone || done.Graph == nil || done.Summary != nil || done.Graph.Prediction == nil || len(done.Graph.Prediction.Hits) != 1 {
		t.Fatalf("run = %+v", done)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM learning_events WHERE kind = 'prediction_diff' AND ref_id = ?`, r.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("learning_events = %d, %v", n, err)
	}
	list, err := List(ctx, db, 10)
	if err != nil || len(list) != 1 || list[0].Stats == nil || list[0].Stats.Nodes != done.Graph.Stats.Nodes {
		t.Errorf("list = %+v, %v", list, err)
	}
	md := Markdown(done)
	for _, s := range []string{"# 변경 영향", "## 깊이 1", "HTTP 호출", "정적으로는 안 보임", "## 보지 못한 것", "dynamic_import"} {
		if !strings.Contains(md, s) {
			t.Errorf("markdown lacks %q:\n%s", s, md)
		}
	}
	again, err := Rerun(ctx, db, r.ID)
	if err != nil || again.ID == r.ID || again.State != StateQueued || again.Input.Prediction != "PayPage, 결제 화면" || again.Input.Depth != 3 {
		t.Errorf("rerun = %+v, %v", again, err)
	}
	bad, err := Create(ctx, db, wsID, Input{Kind: KindSymbols, Targets: []string{"src/nope.ts"}})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := Execute(ctx, db, nil, bad.ID); err != nil || res.State != StateFailed || res.Error == "" {
		t.Errorf("bad input run = %+v, %v", res, err)
	}
}

// fakeL7 answers like the Messages API with the given summary JSON.
func fakeL7(t *testing.T, summary string) *httptest.Server {
	body, _ := json.Marshal(map[string]any{"model": "claude-opus-5-5", "content": []map[string]string{{"type": "text", "text": summary}},
		"usage": map[string]int{"input_tokens": 100, "output_tokens": 50}})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(body) }))
	t.Cleanup(srv.Close)
	return srv
}

func TestL7SummaryKeepsOnlyVerifiedSentences(t *testing.T) {
	db := fixture(t, "")
	g, err := Analyze(ctx, db, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}})
	if err != nil {
		t.Fatal(err)
	}
	client := &egress.Client{DB: db}
	if s := Summarize(ctx, db, client, g); s.Status != SummaryDisabled || len(s.Items) != 0 {
		t.Fatalf("provider none: %+v", s)
	}
	settings := egress.Defaults()
	settings.Provider = llm.ProviderAnthropic
	if err := egress.Save(ctx, db, settings); err != nil {
		t.Fatal(err)
	}
	p := pack(g, outlang.KO)                              // the test workspace has no language setting: Korean
	for _, it := range pack(g, outlang.EN).pack.Items() { // an English workspace's evidence lines
		if regexp.MustCompile(`\p{Hangul}`).MatchString(strings.ReplaceAll(it.Evidence.Quote, "결제", "")) { // the fixture component is named 결제
			t.Errorf("Korean in an English evidence line: %q", it.Evidence.Quote)
		}
	}
	ref := map[string]string{}
	for r, node := range p.nodeOf {
		ref[node] = r
	}
	srv := fakeL7(t, `{"summary":[
		{"text":"`+"`calcDiscount`"+` 를 바꾸면 `+"`payRoute`"+` 가 영향을 받는다.","evidenceIds":["`+ref["s101"]+`","`+ref["s102"]+`"]},
		{"text":"프런트 호출이 깨질 수 있다.","evidenceIds":["E999"]},
		{"text":"`+"`deleteAllPayments`"+` 도 깨진다.","evidenceIds":["`+ref["s101"]+`"]}]}`)
	client.Base = llm.Config{AnthropicAPIKey: "sk-test-0000", AnthropicBaseURL: srv.URL, RetryDelay: time.Millisecond}
	if s := Summarize(ctx, db, client, g); s.Status != SummaryNoConsent {
		t.Fatalf("no consent: %+v", s)
	}
	if _, err := egress.Give(ctx, db, "tester", time.Now()); err != nil {
		t.Fatal(err)
	}
	s := Summarize(ctx, db, client, g)
	if s.Status != SummaryOK || len(s.Items) != 1 || s.Items[0].Grade != "code" || strings.Join(s.Items[0].Nodes, ",") != "s101,s102" {
		t.Fatalf("summary = %+v", s)
	}
	if len(s.Removed) < 2 || !strings.Contains(s.Removed[len(s.Removed)-1].Reason, "deleteAllPayments") {
		t.Errorf("removed = %+v", s.Removed)
	}
	var log string
	if err := db.QueryRow(`SELECT verify_log_json FROM llm_outputs WHERE llm_call_id = ?`, s.CallID).Scan(&log); err != nil || !strings.Contains(log, "removed") {
		t.Errorf("verify log = %q, %v", log, err)
	}
}
