package impact

import (
	"strings"
	"testing"
)

func TestCodeownersLastRuleWins(t *testing.T) {
	rules := parseCodeowners("# owners\n* @all\n/src/pay/ @team/pay # money\n*.md @docs\n[Section]\nsrc/pay/refund.ts @refund\n")
	cases := map[string]string{
		"src/pay/service.ts": "@team/pay",
		"src/pay/refund.ts":  "@refund",
		"README.md":          "@docs",
		"src/user/a.ts":      "@all",
	}
	for p, want := range cases {
		r, ok := matchOwners(rules, p)
		if !ok || r.owners[0] != want {
			t.Fatalf("%s: got %v %v, want %s", p, r, ok, want)
		}
	}
}

func TestCodeownersMatchForms(t *testing.T) {
	yes := [][2]string{{"docs/*", "docs/a.md"}, {"api/", "svc/api/x.ts"}, {"**/api/", "svc/api/x.ts"}, {"/src/a.ts", "src/a.ts"}, {"src/pay/**", "src/pay/x/y.ts"}}
	no := [][2]string{{"/api/", "svc/api/x.ts"}, {"*.go", "a.ts"}, {"/src/a.ts", "lib/src/a.ts"}}
	for _, c := range yes {
		if !codeownersMatch(c[0], c[1]) {
			t.Errorf("%q should match %q", c[0], c[1])
		}
	}
	for _, c := range no {
		if codeownersMatch(c[0], c[1]) {
			t.Errorf("%q should not match %q", c[0], c[1])
		}
	}
}

func TestAreaOf(t *testing.T) {
	if got := areaOf(Node{Path: "src/modules/user/user.ts"}); got != "src/modules" {
		t.Fatalf("areaOf = %q", got)
	}
	if got := areaOf(Node{Path: "src/x.ts", Component: "billing"}); got != "billing" {
		t.Fatalf("areaOf component = %q", got)
	}
	if got := areaOf(Node{Path: "main.go"}); got != "/" {
		t.Fatalf("areaOf root = %q", got)
	}
	if got := areaAt(Node{Path: "apis/src/routes/a.ts", Component: "chat"}, 0); got != "apis/src/routes" {
		t.Fatalf("areaAt folder = %q", got)
	}
}

// 신경 쓸 사람 두 줄: 바꾸는 코드의 사람(바꾼 파일의 소유자)과 영향받는 쪽의 사람(다른 영역·저장소별, 바꾼 영역은 뺌).
func TestChangeAndAreaPeople(t *testing.T) {
	g := analyze(t, Input{Kind: KindSymbols, Targets: []string{"src/pay/service.ts#calcDiscount"}})
	var change []string
	for _, p := range g.ChangePeople {
		change = append(change, p.DisplayName)
	}
	if strings.Join(change, ",") != "Alice,Bob" {
		t.Fatalf("changePeople = %v", change)
	}
	if len(g.AreaPeople) != 1 {
		t.Fatalf("areaPeople = %+v", g.AreaPeople)
	}
	a := g.AreaPeople[0]
	if a.Area != "src/api" || a.Source != "shop-frontend" || a.Files != 1 || len(a.People) != 2 || a.People[0].DisplayName != "Carol" {
		t.Fatalf("area = %+v", a)
	}
}
