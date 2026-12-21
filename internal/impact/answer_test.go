package impact

import (
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/outlang"
)

// TestNoInternalIDs: the model is shown code names, not node ids, for what a
// node depends on and what a policy card is linked to, and an id it still
// writes becomes the name (a person never reads "s399").
func TestNoInternalIDs(t *testing.T) {
	g := Graph{
		Seeds:    []Node{{ID: "s399", Source: "be", Path: "src/acct/backfill.go", Symbol: "src/acct/backfill.go#Backfill"}},
		Nodes:    []Node{{ID: "f40", Source: "web", Path: "src/acct/hint.ts", Depth: 1, Via: &Via{Kind: "call", Certainty: "static", From: "s399"}}},
		Policies: []Policy{{CardID: "01CARD", Title: "새 계정은 8주까지 다시 읽는다", Node: "s399"}},
	}
	p := pack(g, outlang.KO)
	text := p.pack.Format()
	if strings.Contains(text, "s399") || !strings.Contains(text, "be/src/acct/backfill.go#Backfill 에 의존") || !strings.Contains(text, "be/src/acct/backfill.go#Backfill 에 연결") {
		t.Errorf("pack shows an internal id:\n%s", text)
	}
	if got := nameIDs("s399 를 바꾸면 f40 과 s1x 가", nodeNames(g)); got != "`be/src/acct/backfill.go#Backfill` 를 바꾸면 `web/src/acct/hint.ts` 과 s1x 가" {
		t.Errorf("nameIDs = %q", got)
	}
}

// TestAddValues: code naming a column's values joins the evidence with its own
// refs and labels, and the prompt names those refs; no values, no line.
func TestAddValues(t *testing.T) {
	g := Graph{Seeds: []Node{{ID: "s1", Source: "be", Path: "src/receipts.ts"}}}
	p := pack(g, outlang.KO)
	labels := map[string]string{}
	if got := addValues(p, labels, Values{}, outlang.KO); got != "" {
		t.Errorf("no values: %q", got)
	}
	n := p.pack.Len()
	vals := Values{Column: "수금상세.결제수단", Table: "결제수단우선순위", Code: []evidence.Evidence{
		{Kind: evidence.KindCodeSpan, Quote: "case '카드':", Locator: evidence.Locator{Repo: "fe", Path: "src/enrich.ts", StartLine: 3, EndLine: 9}},
		{Kind: evidence.KindCodeSpan, Quote: "결제수단: '현금'", Locator: evidence.Locator{Repo: "bi", Path: "src/analytics.ts", StartLine: 1, EndLine: 4}},
	}}
	line := addValues(p, labels, vals, outlang.KO)
	if p.pack.Len() != n+2 {
		t.Fatalf("pack len %d, want %d", p.pack.Len(), n+2)
	}
	if !strings.Contains(line, "수금상세 표 결제수단 칼럼") || strings.Contains(line, "수금상세.결제수단") || !strings.Contains(line, "결제수단우선순위") || strings.Count(line, "E") < 2 {
		t.Errorf("prompt line = %q", line)
	}
	if labels["V1"] != "fe/src/enrich.ts" || labels["V2"] != "bi/src/analytics.ts" {
		t.Errorf("labels = %v", labels)
	}
	var nodes []string
	for _, node := range p.nodeOf {
		if strings.HasPrefix(node, "V") {
			nodes = append(nodes, node)
		}
	}
	if len(nodes) != 2 {
		t.Errorf("value nodes = %v", nodes)
	}
}

// TestAddValuesKinds: the precedent and the registries get lines of their
// own naming their refs; table and column are never joined in the prompt.
func TestAddValuesKinds(t *testing.T) {
	p := pack(Graph{}, outlang.KO)
	labels := map[string]string{}
	code := func(path string) evidence.Evidence {
		return evidence.Evidence{Kind: evidence.KindCodeSpan, Quote: path, Locator: evidence.Locator{Repo: "be", Path: path, StartLine: 1, EndLine: 3}}
	}
	vals := Values{Column: "수금상세.결제수단", Table: "결제수단우선순위", Sibling: "선수금",
		Code:  []evidence.Evidence{code("src/enrich.ts"), code("src/prepaid.ts"), code("src/access-log.ts")},
		Kinds: []string{"", ValuePrecedent, ValueRegistry}}
	out := addValues(p, labels, vals, outlang.KO)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 {
		t.Fatalf("prompt = %q", out)
	}
	if !strings.Contains(lines[0], "결제수단 칼럼") || !strings.Contains(lines[1], "선수금") || !strings.Contains(lines[2], "표 이름") || strings.Contains(out, "수금상세.결제수단") {
		t.Errorf("prompt = %q", out)
	}
	for i, l := range lines[:3] {
		if strings.Count(l, "E") != 1 {
			t.Errorf("line %d names %d refs: %q", i, strings.Count(l, "E"), l)
		}
	}
	if labels["V3"] != "be/src/access-log.ts" {
		t.Errorf("labels = %v", labels)
	}
	// the code holding a number the question changes: a line of its own
	// naming the number, no column line
	p = pack(Graph{}, outlang.KO)
	out = addValues(p, map[string]string{}, Values{Literal: "8", Code: []evidence.Evidence{code("src/route.ts"), code("src/form.tsx")}, Kinds: []string{ValueLiteral, ValueLiteral}}, outlang.KO)
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 2 || !strings.Contains(lines[0], "숫자 8") || strings.Count(lines[0], "E") != 2 {
		t.Errorf("literal prompt = %q", out)
	}
	// no kinds: all name the values
	p = pack(Graph{}, outlang.EN)
	if out := addValues(p, map[string]string{}, Values{Column: "a.b", Code: []evidence.Evidence{code("x.ts")}}, outlang.EN); strings.Count(out, "\n") != 2 {
		t.Errorf("values only = %q", out)
	}
}

// TestAddSaid: code found by the question's words alone joins the evidence
// with refs of its own, and the prompt says nothing leads there.
func TestAddSaid(t *testing.T) {
	p := pack(Graph{Seeds: []Node{{ID: "s1", Source: "be", Path: "src/receipts.ts"}}}, outlang.KO)
	labels := map[string]string{}
	if got := addSaid(p, labels, nil, outlang.KO); got != "" {
		t.Errorf("none: %q", got)
	}
	n := p.pack.Len()
	line := addSaid(p, labels, []evidence.Evidence{{Kind: evidence.KindCodeSpan, Quote: "연락처 가림", Locator: evidence.Locator{Repo: "fe", Path: "src/mask.ts", StartLine: 3, EndLine: 9}}}, outlang.KO)
	if p.pack.Len() != n+1 || labels["W1"] != "fe/src/mask.ts" || p.nodeOf[p.pack.Items()[n].Ref] != "W1" {
		t.Errorf("pack %d labels %v", p.pack.Len(), labels)
	}
	if !strings.Contains(line, p.pack.Items()[n].Ref) || !strings.Contains(line, "대부분은 관련이 없다") {
		t.Errorf("prompt line = %q", line)
	}
}
