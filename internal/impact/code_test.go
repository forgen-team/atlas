package impact

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

// TestAnswerReadsCode: the model is given the lines of the changed and
// reached code and the diff's own lines, and each part of "now, then, todo"
// is kept only when what it names is in the cited code.
func TestAnswerReadsCode(t *testing.T) {
	dir, _ := gitRepo(t)
	db := fixture(t, dir)
	g, err := Analyze(ctx, db, Input{Kind: KindDiff, Source: "shop-backend", Base: "main", Head: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	var patch string
	for _, f := range g.Diff.Files {
		if f.Path == "src/pay/service.ts" {
			patch = f.Patch
		}
	}
	if !strings.HasPrefix(patch, "@@ ") || !strings.Contains(patch, "\n-") || !strings.Contains(patch, "\n+") {
		t.Fatalf("patch = %q", patch)
	}
	settings := egress.Defaults()
	settings.Provider = llm.ProviderAnthropic
	if err := egress.Save(ctx, db, settings); err != nil {
		t.Fatal(err)
	}
	if _, err := egress.Give(ctx, db, "tester", time.Now()); err != nil {
		t.Fatal(err)
	}
	ref := ""
	for r, node := range pack(g, outlang.KO).nodeOf {
		if node == sid(symCalc) {
			ref = r
		}
	}
	answer := `{"answer":[{"section":"risk","text":"할인 계산이 달라진다.","now":"` + "`calcDiscount`" + ` 가 할인을 계산한다.","then":"` + "`madeUpName`" + ` 이 돈다.","todo":"","evidenceIds":["` + ref + `"]}]}`
	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sent = string(body)
		out, _ := json.Marshal(map[string]any{"model": "m", "content": []map[string]string{{"type": "text", "text": answer}}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 1}})
		_, _ = w.Write(out)
	}))
	defer srv.Close()
	client := &egress.Client{DB: db, Base: llm.Config{AnthropicAPIKey: "sk-test-0000", AnthropicBaseURL: srv.URL, RetryDelay: time.Millisecond}}
	s := Answer(ctx, db, client, g, "할인을 바꾸면?", nil, false, outlang.KO)
	if s.Status != SummaryOK || len(s.Items) != 1 {
		t.Fatalf("answer = %+v", s)
	}
	if c := s.Items[0].Change; c == nil || !strings.Contains(c.Now, "calcDiscount") || c.Then != "" || c.Todo != "" {
		t.Errorf("change = %+v", c)
	}
	if !strings.Contains(sent, "바뀐 줄 자체") || !strings.Contains(sent, `3\\t`) && !strings.Contains(sent, `3\t`) {
		t.Errorf("the prompt has no code lines or diff")
	}
	if sp := s.Spans["D2"]; sp.Line != 4 || sp.Text != patch { // D1 is the new file
		t.Errorf("the diff's span = %+v", sp)
	}
	if sp := s.Spans[sid(symFetch)]; sp.Line == 0 || sp.Text == "" {
		t.Errorf("a request of the other repository has no lines: %+v", sp)
	}
}

func TestCodeRange(t *testing.T) {
	for _, c := range []struct {
		name         string
		n            Node
		from, to, at int
	}{
		{"a caller: around the call", Node{SymbolID: 1, Line: 10, EndLine: 90, Via: &Via{Line: 40}}, 35, 45, 40},
		{"no link line: its first lines", Node{SymbolID: 1, Line: 10, EndLine: 90, Via: &Via{}}, 10, 23, 10},
		{"a changed symbol", Node{SymbolID: 1, Line: 10, EndLine: 30}, 10, 30, 10},
		{"a file", Node{}, 1, seedLines, 1},
	} {
		if from, to, at := codeRange(c.n); from != c.from || to != c.to || at != c.at {
			t.Errorf("%s: %d-%d @%d", c.name, from, to, at)
		}
	}
}

func TestPatches(t *testing.T) {
	got := patches([]byte("diff --git a/x.ts b/x.ts\n--- a/x.ts\n+++ b/x.ts\n@@ -1 +1 @@\n-a\n+b\ndiff --git a/gone.ts b/gone.ts\n--- a/gone.ts\n+++ /dev/null\n@@ -1 +0,0 @@\n-c\n"))
	if got["x.ts"] != "@@ -1 +1 @@\n-a\n+b" || got["gone.ts"] != "@@ -1 +0,0 @@\n-c" {
		t.Errorf("patches = %q", got)
	}
}
