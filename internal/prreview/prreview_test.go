package prreview

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/impact"
)

var update = flag.Bool("update", false, "rewrite testdata/*.golden.md")

func TestTestPairs(t *testing.T) {
	tests := testIndex([]string{
		"src/a/foo.service.spec.ts", "src/a/__tests__/bar.test.tsx", "test/a/baz.e2e-spec.ts", "src/a/foo.service.stories.ts",
		"pkg/x/x_test.go", "pkg/y/other_test.go",
		"app/m.py", "tests/test_m.py", "lib/tests/test_n.py",
		"src/test/java/com/acme/FooTest.java",
		"spec/models/user_spec.rb",
	})
	cases := map[string][]string{
		"src/a/foo.service.ts":            {"src/a/foo.service.spec.ts"}, // a story is not a test
		"src/a/bar.tsx":                   {"src/a/__tests__/bar.test.tsx"},
		"src/a/baz.ts":                    {"test/a/baz.e2e-spec.ts"},
		"src/a/none.ts":                   {},
		"pkg/x/x.go":                      {"pkg/x/x_test.go"},
		"pkg/y/y.go":                      {"pkg/y/other_test.go"}, // Go: the package's tests
		"m.py":                            {"tests/test_m.py"},
		"lib/n.py":                        {"lib/tests/test_n.py"},
		"src/main/java/com/acme/Foo.java": {"src/test/java/com/acme/FooTest.java"},
		"app/models/user.rb":              {"spec/models/user_spec.rb"},
	}
	for p, want := range cases {
		if got := TestPairs(p, tests); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
}

// fixture is a finished diff run: two changed files, one reached, three
// policy cards (one extracted with a code title, one narrated, one rejected).
func fixture() (impact.Run, Extra) {
	seedA := impact.Node{ID: "s1", Source: "api", SourceID: "src1", Path: "src/pay/refund.service.ts", Symbol: "src/pay/refund.service.ts#RefundService.refund", FileID: 1}
	seedB := impact.Node{ID: "s2", Source: "api", SourceID: "src1", Path: "src/pay/fee.ts", FileID: 2}
	reached := impact.Node{ID: "n1", Source: "api", SourceID: "src1", Path: "src/pay/pay.controller.ts", Symbol: "src/pay/pay.controller.ts#PayController.refund", FileID: 3, Depth: 1,
		Via: &impact.Via{From: "s1", Kind: "call_resolved", Certainty: "static"}}
	g := &impact.Graph{
		Seeds: []impact.Node{seedA, seedB},
		Nodes: []impact.Node{reached},
		Diff: &impact.DiffInfo{Source: "api", Base: "origin/main", Head: "0123456789abcdef0123456789abcdef01234567", MergeBase: "fedcba9876543210fedcba9876543210fedcba98",
			Files: []impact.DiffFile{
				{Path: "src/pay/refund.service.ts", Status: "M", InIndex: true, Ranges: [][2]int{{10, 12}}},
				{Path: "src/pay/fee.ts", Status: "M", InIndex: true},
				{Path: "src/pay/fee.spec.ts", Status: "M", InIndex: true},
				{Path: "src/pay/new.ts", Status: "A"},
				{Path: "README.md", Status: "M"},
			}},
		Ranked: []impact.Ranked{
			{Source: "api", SourceID: "src1", Path: "src/pay/refund.service.ts", Reasons: []string{"node"}},
			{Source: "api", SourceID: "src1", Path: "src/pay/pay.controller.ts", Reasons: []string{"node", "coupled"}},
			{Source: "api", SourceID: "src1", Path: "src/pay/receipt.ts", Reasons: []string{"related:sibling"}},
		},
		Coupled: []impact.Coupled{{Source: "api", Path: "src/pay/receipt.ts", With: "src/pay/fee.ts", Support: 4}},
		Policies: []impact.Policy{
			{CardID: "01CARDEXTRACTED0", Title: "refund: amount > order.paid → throw RefundTooLarge", Status: "unreviewed", Grade: "code", Node: "s1", Method: "evidence"},
			{CardID: "01CARDNARRATED00", Title: "환불은 결제 금액을 넘을 수 없어요 @pay-team [link](http://x) <b>", Status: "confirmed", Grade: "code", Node: "n1", Method: "evidence"},
			{CardID: "01CARDREJECTED00", Title: "old", Status: "rejected", Grade: "inferred", Node: "s2"},
		},
		Tests:     impact.Tests{Files: []impact.Node{}, Untested: []string{"s1", "s2"}},
		AskPeople: []impact.AskPerson{{IdentityID: "id1", DisplayName: "Kim", Share: 0.62, Files: 3, Window: "365d"}},
		Unseen:    impact.Unseen{Counts: map[string]int{"route_dynamic_path": 1}},
		Stats:     impact.GraphStats{Seeds: 2, Nodes: 1, Files: 3, Sources: 1, ByCertainty: map[string]int{"static": 1}, Components: []string{"api · pay"}},
	}
	x := Extra{
		Tree:           []string{"src/pay/refund.service.ts", "src/pay/refund.service.spec.ts", "src/pay/fee.ts", "src/pay/fee.spec.ts", "src/pay/new.ts", "README.md"},
		Recent:         []Committer{{Name: "Kim", Commits: 5}, {Name: "dependabot[bot]", Commits: 4}, {Name: "Lee `x`", Commits: 2}},
		SnapshotCommit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", HeadCommit: "0123456789abcdef0123456789abcdef01234567",
		PlainTitles: map[string]bool{"01CARDNARRATED00": true},
		CardSpans:   map[string][]Span{"01CARDEXTRACTED0": {{Path: "src/pay/refund.service.ts", Start: 11, End: 11}}},
		Checks: []Check{
			{Path: "src/pay/refund.service.ts", At: "src/pay/refund.service.ts#RefundService.refund", Start: 12, End: 12, Kind: CheckPermission}, // changed, no card
			{Path: "src/pay/refund.service.ts", At: "src/pay/refund.service.ts#RefundService.refund", Start: 11, End: 11, Kind: CheckCandidate},  // the card covers it
			{Path: "src/pay/refund.service.ts", At: "src/pay/refund.service.ts#RefundService.other", Start: 30, End: 30, Kind: CheckGuard},       // not changed
		},
		PolicyCards: 5,
	}
	return impact.Run{State: impact.StateDone, Graph: g}, x
}

func TestBuild(t *testing.T) {
	run, x := fixture()
	rep := Build(run, x, Options{})
	if len(rep.Rules) != 2 || rep.RulesOut != 1 {
		t.Fatalf("rules %+v, excluded %d", rep.Rules, rep.RulesOut)
	}
	if r := rep.Rules[0]; r.CardID != "01CARDNARRATED00" || r.Title == "" || r.Changed || r.At != "src/pay/pay.controller.ts#PayController.refund" {
		t.Errorf("confirmed rule first, with its title: %+v", r)
	}
	if r := rep.Rules[1]; r.Title != "" || r.TitleHidden != "code" || !r.Changed || r.Lines != "on" {
		t.Errorf("extracted rule keeps no title: %+v", r)
	}
	if got := []string{rep.People[0].Name, rep.People[1].Name}; len(rep.People) != 2 || got[1] != "Lee `x`" {
		t.Errorf("people (owner, then recent without the owner twice or bots): %+v", rep.People)
	}
	tr := rep.Tests
	if tr.CodeFiles != 3 || tr.Covered != 1 || !reflect.DeepEqual(tr.NoPair, []string{"src/pay/new.ts"}) || len(tr.PairUnchanged) != 1 || tr.PairUnchanged[0].Path != "src/pay/refund.service.ts" {
		t.Errorf("tests: %+v", tr)
	}
	if len(rep.Scope.Top) != 2 || rep.Scope.Top[0].Path != "src/pay/pay.controller.ts" || !reflect.DeepEqual(rep.Scope.Top[0].Basis, []string{BasisStatic, BasisHistory}) {
		t.Errorf("top leaves out changed files: %+v", rep.Scope.Top)
	}
	if len(rep.Checks) != 1 || rep.Checks[0].Start != 12 || rep.Checks[0].Kind != CheckPermission {
		t.Errorf("checks on changed lines no card covers: %+v", rep.Checks)
	}
	if !rep.Limits.SnapshotBehind || rep.Limits.NotIndexed != 1 {
		t.Errorf("limits: %+v", rep.Limits)
	}
	hidden := Build(run, x, Options{HideCardTitles: true})
	for _, r := range hidden.Rules {
		if r.Title != "" || r.TitleHidden == "" {
			t.Errorf("--hide-card-titles kept %+v", r)
		}
	}
}

// TestNoCodeInComment: the extracted card's code-expression title never
// reaches the comment or the JSON, and no title does with the setting on.
func TestNoCodeInComment(t *testing.T) {
	run, x := fixture()
	for _, o := range []Options{{}, {HideCardTitles: true}} {
		rep := Build(run, x, o)
		raw, _ := json.Marshal(rep)
		for _, out := range []string{Markdown(rep, RenderOptions{}), Markdown(rep, RenderOptions{Lang: LangEN}), string(raw)} {
			for _, leak := range []string{"order.paid", "RefundTooLarge", "amount >"} {
				if strings.Contains(out, leak) {
					t.Errorf("%+v: output carries code %q", o, leak)
				}
			}
			if o.HideCardTitles && strings.Contains(out, "환불은") {
				t.Errorf("hidden title shown")
			}
		}
	}
}

func TestMarkdownIsInert(t *testing.T) {
	run, x := fixture()
	md := Markdown(Build(run, x, Options{}), RenderOptions{})
	if !strings.HasPrefix(md, Marker+"\n") {
		t.Fatal("no marker")
	}
	for _, bad := range []string{"[link](", "<b>", "@pay-team", "`x``"} {
		if strings.Contains(md, bad) {
			t.Errorf("markdown lets %q through", bad)
		}
	}
}

func TestMarkdownGolden(t *testing.T) {
	run, x := fixture()
	rep := Build(run, x, Options{})
	for _, lang := range []string{LangKO, LangEN} {
		got := Markdown(rep, RenderOptions{Lang: lang, Version: "v0.0.0-test"})
		file := filepath.Join("testdata", "review."+lang+".golden.md")
		if *update {
			if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("%s differs from %s (go test ./internal/prreview -update):\n%s", lang, file, got)
		}
	}
}

func TestMaxItems(t *testing.T) {
	run, x := fixture()
	rep := Build(run, x, Options{})
	md := Markdown(rep, RenderOptions{Lang: LangKO, MaxItems: 1})
	if !strings.Contains(md, "외 1개는 atlas 화면에서 봐요") || strings.Count(md, "[이름 규칙]") != 1 {
		t.Errorf("caps:\n%s", md)
	}
}

func TestCountAuthors(t *testing.T) {
	got := countAuthors([]byte("Kim\nLee\nKim\n\nPark\nKim\nLee\n"))
	want := []Committer{{"Kim", 3}, {"Lee", 2}, {"Park", 1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestClassifyCondition(t *testing.T) {
	cases := map[[2]string]string{
		{"if", "password && auth.user.isAdmin"}:       CheckPermission,
		{"guard", "!(await canUpdateUser(auth, id))"}: CheckPermission,
		{"if", "user.role === 'owner'"}:               CheckPermission,
		{"guard", "!user"}:                            CheckGuard,
		{"if", "data.username && a !== b"}:            "",
		{"switch", "period"}:                          "",
		{"if", "candidate.score > 0"}:                 "", // "can" only as a call prefix
	}
	for in, want := range cases {
		if got := ClassifyCondition(in[0], in[1]); got != want {
			t.Errorf("%v: %q, want %q", in, got, want)
		}
	}
}

func TestOverlaps(t *testing.T) {
	r := [][2]int{{10, 12}, {20, 19}} // 20,19: lines removed after line 20
	for _, c := range []struct {
		s, e int
		want bool
	}{{9, 9, false}, {9, 10, true}, {12, 14, true}, {13, 13, false}, {20, 20, true}, {18, 21, true}, {21, 21, false}} {
		if got := overlaps(r, c.s, c.e); got != c.want {
			t.Errorf("%d-%d: %v", c.s, c.e, got)
		}
	}
}

// TestHeadlineMatchesBody: the headline's missing-test count is the number
// of files the section lists, and the static graph is only a basis there.
func TestHeadlineMatchesBody(t *testing.T) {
	run, x := fixture()
	rep := Build(run, x, Options{})
	md := Markdown(rep, RenderOptions{Lang: LangEN})
	listed := strings.Count(md, "[name rule")
	if !strings.Contains(md, fmt.Sprintf("missing tests: %d", listed)) || listed != rep.Tests.Missing() {
		t.Errorf("headline and list differ (%d listed):\n%s", listed, md)
	}
	if strings.Contains(md, "places no test reaches") {
		t.Error("separate graph count is back")
	}
}

// TestNoRulesSaysWhy: an empty rule list says which of the three reasons holds.
func TestNoRulesSaysWhy(t *testing.T) {
	run, x := fixture()
	run.Graph.Policies = nil
	x.Checks = nil
	for _, c := range []struct {
		cards, indexed int
		want           string
	}{{0, 3, "no policy cards yet"}, {5, 0, "none of the changed files is in the code map"}, {5, 3, "none of the workspace's 5 policy cards"}} {
		x.PolicyCards = c.cards
		rep := Build(run, x, Options{})
		rep.Scope.IndexedFiles = c.indexed
		if md := Markdown(rep, RenderOptions{Lang: LangEN}); !strings.Contains(md, c.want) {
			t.Errorf("%+v:\n%s", c, md)
		}
	}
}

func TestParseTree(t *testing.T) {
	paths, blobs := parseTree([]byte("100644 blob aaa\tsrc/a b.ts\x00160000 commit bbb\tvendor/x\x00"))
	if !reflect.DeepEqual(paths, []string{"src/a b.ts", "vendor/x"}) || len(blobs) != 1 || blobs["src/a b.ts"] != "aaa" {
		t.Errorf("%v %v", paths, blobs)
	}
}

func TestDefaultLanguageIsEnglish(t *testing.T) {
	run, x := fixture()
	if md := Markdown(Build(run, x, Options{}), RenderOptions{}); !strings.Contains(md, "## atlas change review") {
		t.Errorf("unknown language falls back to English:\n%s", md)
	}
}
