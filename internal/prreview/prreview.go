// Package prreview turns a finished change-impact run of a pull request
// (impact.Run over base...head) into a review comment: the business rules
// the change touches, the impact scope, who to ask and which tests look
// missing. It is deterministic (no model); an optional summary only passes
// through the run's own citation-checked L7 sentences.
//
// The report never carries code: only repository paths, symbol names, card
// titles (which can be hidden) and counts. Each item says what it rests on
// (its evidence basis) so a reader can weigh it.
package prreview

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/impact"
)

// Marker starts every comment so the GitHub Action finds and edits its own
// comment instead of adding a new one per push.
const Marker = "<!-- atlas-review-pr -->"

// SchemaVersion is the JSON report version.
const SchemaVersion = 1

// Evidence bases of report items (rendered as the item's grade).
const (
	BasisCard      = "card"       // a policy card's status and grade
	BasisStatic    = "static"     // static graph (import / call / HTTP / DB)
	BasisHistory   = "history"    // co-change history (estimate)
	BasisRelated   = "related"    // same-file / shared target (estimate)
	BasisOwnership = "ownership"  // history ownership metric
	BasisRecent    = "recent"     // recent commits on the changed files
	BasisName      = "name_rule"  // test pair found by file-name convention
	BasisGraphTest = "graph_test" // no test file reached in the static graph
)

// Options shape a report.
type Options struct {
	// HideCardTitles drops every card title (they can be internal wording);
	// rules are then shown by status, grade, place and card id only.
	HideCardTitles bool
	// MaxItems caps each list in the comment (0 = DefaultMaxItems).
	MaxItems int
}

// DefaultMaxItems keeps a comment readable and far below GitHub's size limit.
const DefaultMaxItems = 10

// Extra is what the impact run does not hold and the caller reads from git.
type Extra struct {
	// Tree is every path at head (git ls-tree), for test pairs.
	Tree []string
	// Recent are the authors of recent commits on the changed files before
	// the change (merge base side), most commits first.
	Recent []Committer
	// SnapshotCommit is the commit the code map was read at; HeadCommit is
	// the resolved head. They differ when the map is older than the branch.
	SnapshotCommit, HeadCommit string
	// PlainTitles are the cards whose title is prose: written by a person or
	// a model, or renamed by narration. An extracted candidate's title is the
	// code expression it came from ("secret.length < MIN → 반환"), so it is
	// left out: the comment never carries code.
	PlainTitles map[string]bool
	// HeadBlobs are the git blob ids of the head tree by path. A changed
	// file whose code-map blob is the same has the head's line numbers, so
	// code-map lines can be held against the changed lines.
	HeadBlobs map[string]string
	// CardSpans are the code-map lines each linked card's evidence points
	// at, kept only in changed files whose code-map content is the head's.
	CardSpans map[string][]Span
	// Checks are the conditions and card-less rule candidates of those files.
	Checks []Check
	// PolicyCards counts the workspace's live policy cards (to say why no
	// rule is linked).
	PolicyCards int
}

// Span is a range of lines of a file.
type Span struct {
	Path       string `json:"path"`
	Start, End int    `json:"-"`
}

// Check kinds: a condition that looks like a permission or role check, an
// early-exit guard, or a rule candidate no card was made of yet.
const (
	CheckPermission = "permission"
	CheckGuard      = "guard"
	CheckCandidate  = "candidate"
)

// Check is a place on the changed lines that reads like a business rule but
// that no linked rule card covers. It carries no code: a place, a line and a
// kind only.
type Check struct {
	Path  string `json:"path"`
	At    string `json:"at"` // symbol path, else the file path
	Start int    `json:"line"`
	End   int    `json:"-"`
	Kind  string `json:"kind"`
}

var (
	rePermWord  = regexp.MustCompile(`(?i)(admin|role|permission|authori[sz]|superuser|is_?staff|is_?owner|privilege|\bacl\b)`)
	rePermCall  = regexp.MustCompile(`\b(can|has(Role|Permission|Access|Scope))[A-Z_]\w*`)
	checkBranch = map[string]bool{"guard": true}
)

// ClassifyCondition names the kind of a branch condition of the code map
// (kind guard | if | switch), or "" when it does not read like a rule.
func ClassifyCondition(kind, cond string) string {
	switch {
	case rePermWord.MatchString(cond) || rePermCall.MatchString(cond):
		return CheckPermission
	case checkBranch[kind]:
		return CheckGuard
	}
	return ""
}

// Committer is one recent author.
type Committer struct {
	Name    string `json:"name"`
	Commits int    `json:"commits"`
}

// Report is the review comment as data (--format json).
type Report struct {
	Version   int        `json:"version"`
	Source    string     `json:"source"`
	Base      string     `json:"base"`
	Head      string     `json:"head"`
	MergeBase string     `json:"mergeBase,omitempty"`
	Scope     Scope      `json:"scope"`
	Rules     []Rule     `json:"rules"`
	RulesOut  int        `json:"rulesExcluded"` // rejected / orphaned cards left out
	People    []Person   `json:"people"`
	Tests     TestReport `json:"tests"`
	Limits    Limits     `json:"limits"`
	Summary   []string   `json:"summary,omitempty"` // optional L7 sentences (citation checked)
	Titles    bool       `json:"cardTitles"`        // false when titles were hidden
	// Checks are rule-like places on the changed lines no rule card covers.
	Checks []Check `json:"uncoveredChecks"`
	// PolicyCards is the workspace's live policy cards (0: none made yet).
	PolicyCards int `json:"workspacePolicyCards"`
}

// Scope is the size of the change and of what it reaches.
type Scope struct {
	ChangedFiles   int            `json:"changedFiles"`
	ChangedCode    int            `json:"changedCodeFiles"` // = tests.codeFiles
	IndexedFiles   int            `json:"indexedFiles"`     // changed files found in the code map
	ChangedSymbols int            `json:"changedSymbols"`
	Reached        int            `json:"reached"`
	ReachedFiles   int            `json:"reachedFiles"`   // changed and reached files
	DependentFiles int            `json:"dependentFiles"` // reached files outside the change
	Sources        int            `json:"sources"`
	ByCertainty    map[string]int `json:"byCertainty"`
	Components     []string       `json:"components"`
	Coupled        int            `json:"coupled"`
	Top            []FileRef      `json:"top"` // files to look at first
}

// FileRef is a ranked file and what put it there.
type FileRef struct {
	Source string   `json:"source"`
	Path   string   `json:"path"`
	Basis  []string `json:"basis"`
}

// Rule is a policy card the change touches.
type Rule struct {
	CardID string `json:"cardId"`
	Title  string `json:"title,omitempty"`
	// TitleHidden says why there is no title: "code" (an extracted
	// candidate's title is code) or "setting" (--hide-card-titles).
	TitleHidden string `json:"titleHidden,omitempty"`
	Status      string `json:"status"`
	Grade       string `json:"grade"`
	At          string `json:"at"`      // path or symbol path it is linked to
	Changed     bool   `json:"changed"` // linked to a changed place (else a reached one)
	Method      string `json:"method"`  // link method (implements link / evidence anchor)
	// Lines says whether the card's evidence is on the changed lines (on) or
	// elsewhere in the changed files (off); "" when it cannot be told.
	Lines string `json:"lines,omitempty"`
}

// Person is someone to ask.
type Person struct {
	Name    string  `json:"name"`
	Basis   string  `json:"basis"` // ownership | recent
	Files   int     `json:"files,omitempty"`
	Share   float64 `json:"share,omitempty"`
	Window  string  `json:"window,omitempty"`
	Commits int     `json:"commits,omitempty"`
}

// TestReport lists changed code files whose tests look missing.
type TestReport struct {
	CodeFiles      int        `json:"codeFiles"`       // changed code files checked
	TestsChanged   int        `json:"testsChanged"`    // changed test files
	Covered        int        `json:"covered"`         // code files whose test pair also changed
	NoPair         []string   `json:"noPair"`          // no test file by name convention
	PairUnchanged  []PairMiss `json:"pairUnchanged"`   // a test pair exists but did not change
	GraphTests     int        `json:"graphTests"`      // test files reached in the graph
	GraphUntested  int        `json:"graphUntested"`   // changed places no test reaches (a second opinion, not counted)
	GraphUntestedK []string   `json:"graphUntestedAt"` // their paths / symbols
}

// Missing is the count of changed code files listed as missing tests (the
// headline number and the list are the same set).
func (t TestReport) Missing() int { return len(t.NoPair) + len(t.PairUnchanged) }

// PairMiss is a changed file with test pairs that were left as they were.
type PairMiss struct {
	Path  string   `json:"path"`
	Tests []string `json:"tests"`
}

// Limits is what this report could not see.
type Limits struct {
	NotIndexed     int            `json:"notIndexed"` // changed files outside the code map
	Truncated      bool           `json:"truncated"`
	Unseen         map[string]int `json:"unseen"`
	SnapshotBehind bool           `json:"snapshotBehind"`
	SnapshotCommit string         `json:"snapshotCommit,omitempty"`
}

// statusOrder sorts rules: confirmed first, then the ones needing a look.
var statusOrder = map[string]int{cards.Confirmed: 0, cards.NeedsRecheck: 1, cards.Asked: 2, cards.Unreviewed: 3}

// Build makes the report of a finished run.
func Build(r impact.Run, x Extra, o Options) Report {
	rep := Report{Version: SchemaVersion, Titles: !o.HideCardTitles, Rules: []Rule{}, People: []Person{}, Checks: []Check{}, PolicyCards: x.PolicyCards,
		Scope:  Scope{ByCertainty: map[string]int{}, Components: []string{}, Top: []FileRef{}},
		Tests:  TestReport{NoPair: []string{}, PairUnchanged: []PairMiss{}, GraphUntestedK: []string{}},
		Limits: Limits{Unseen: map[string]int{}}}
	g := r.Graph
	if g == nil {
		return rep
	}
	if d := g.Diff; d != nil {
		rep.Source, rep.Base, rep.Head, rep.MergeBase = d.Source, d.Base, d.Head, d.MergeBase
	}
	rep.Scope = scope(g)
	ranges := diffRanges(g)
	rep.Rules, rep.RulesOut = rules(g, x, o.HideCardTitles, ranges)
	rep.Checks = uncoveredChecks(x, rep.Rules, ranges)
	rep.People = people(g.AskPeople, x.Recent)
	rep.Tests = missingTests(g, x.Tree)
	rep.Scope.ChangedCode = rep.Tests.CodeFiles
	rep.Limits = limits(g, x)
	if r.Summary != nil {
		for _, it := range r.Summary.Items {
			if t := strings.TrimSpace(it.Text); t != "" && !strings.Contains(t, "```") && !strings.Contains(t, "\n") {
				rep.Summary = append(rep.Summary, t)
			}
		}
	}
	return rep
}

func scope(g *impact.Graph) Scope {
	s := Scope{ByCertainty: map[string]int{}, Components: append([]string{}, g.Stats.Components...), Top: []FileRef{}}
	if g.Diff != nil {
		for _, f := range g.Diff.Files {
			s.ChangedFiles++
			if f.InIndex {
				s.IndexedFiles++
			}
		}
	}
	for _, n := range g.Seeds {
		if n.Symbol != "" {
			s.ChangedSymbols++
		}
	}
	s.Reached, s.ReachedFiles, s.Sources = g.Stats.Nodes, g.Stats.Files, g.Stats.Sources
	for k, v := range g.Stats.ByCertainty {
		s.ByCertainty[k] = v
	}
	s.Coupled = len(g.Coupled)
	changed := map[string]bool{}
	for _, n := range g.Seeds {
		changed[n.SourceID+":"+n.Path] = true
	}
	dependent := map[string]bool{}
	for _, n := range g.Nodes {
		if k := n.SourceID + ":" + n.Path; !changed[k] {
			dependent[k] = true
		}
	}
	s.DependentFiles = len(dependent)
	for _, f := range g.Ranked {
		if changed[f.SourceID+":"+f.Path] {
			continue // already in the PR: the reader wants the files around it
		}
		s.Top = append(s.Top, FileRef{Source: f.Source, Path: f.Path, Basis: rankBasis(f.Reasons)})
	}
	return s
}

// rankBasis maps rank reasons to evidence bases (deduplicated, in order).
func rankBasis(reasons []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, r := range reasons {
		b := BasisStatic
		switch {
		case r == "coupled":
			b = BasisHistory
		case strings.HasPrefix(r, "related"):
			b = BasisRelated
		}
		if !seen[b] {
			seen[b] = true
			out = append(out, b)
		}
	}
	return out
}

func rules(g *impact.Graph, x Extra, hideTitles bool, ranges map[string][][2]int) ([]Rule, int) {
	plain := x.PlainTitles
	nodes := map[string]impact.Node{}
	seed := map[string]bool{}
	for _, n := range g.Nodes {
		nodes[n.ID] = n
	}
	for _, n := range g.Seeds {
		nodes[n.ID], seed[n.ID] = n, true
	}
	out, excluded := []Rule{}, 0
	for _, p := range g.Policies {
		if _, ok := statusOrder[p.Status]; !ok { // rejected / orphaned: not a rule any more
			excluded++
			continue
		}
		at := p.Node
		if n, ok := nodes[p.Node]; ok {
			at = n.Path
			if n.Symbol != "" {
				at = n.Symbol
			}
		}
		r := Rule{CardID: p.CardID, Status: p.Status, Grade: p.Grade, At: at, Changed: seed[p.Node], Method: p.Method}
		for _, sp := range x.CardSpans[p.CardID] {
			if overlaps(ranges[sp.Path], sp.Start, sp.End) {
				r.Lines = "on"
				break
			}
			r.Lines = "off"
		}
		switch {
		case hideTitles:
			r.TitleHidden = "setting"
		case !plain[p.CardID]:
			r.TitleHidden = "code"
		default:
			r.Title = p.Title
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if statusOrder[a.Status] != statusOrder[b.Status] {
			return statusOrder[a.Status] < statusOrder[b.Status]
		}
		if (a.Lines == "on") != (b.Lines == "on") {
			return a.Lines == "on"
		}
		if a.Changed != b.Changed {
			return a.Changed
		}
		if ga, gb := evidence.GradeRank(a.Grade), evidence.GradeRank(b.Grade); ga != gb {
			return ga > gb
		}
		return a.CardID < b.CardID
	})
	return out, excluded
}

// diffRanges are the changed line ranges (head side) by path.
func diffRanges(g *impact.Graph) map[string][][2]int {
	out := map[string][][2]int{}
	if g.Diff == nil {
		return out
	}
	for _, f := range g.Diff.Files {
		if f.Status != "D" {
			out[f.Path] = f.Ranges
		}
	}
	return out
}

// overlaps reports whether lines start..end meet a changed range. A pure
// deletion is a range ending before it starts: the line after which lines
// were removed.
func overlaps(ranges [][2]int, start, end int) bool {
	if end < start {
		end = start
	}
	for _, r := range ranges {
		lo, hi := r[0], max(r[1], r[0])
		if start <= hi && end >= lo {
			return true
		}
	}
	return false
}

// uncoveredChecks keeps the checks on the changed lines that no listed rule
// card's evidence covers, once per place.
func uncoveredChecks(x Extra, rules []Rule, ranges map[string][][2]int) []Check {
	out := []Check{}
	var spans []Span
	for _, r := range rules {
		spans = append(spans, x.CardSpans[r.CardID]...)
	}
	seen := map[string]bool{}
	for _, c := range x.Checks {
		if !overlaps(ranges[c.Path], c.Start, c.End) {
			continue
		}
		covered := false
		for _, sp := range spans {
			if sp.Path == c.Path && c.Start <= max(sp.End, sp.Start) && max(c.End, c.Start) >= sp.Start {
				covered = true
				break
			}
		}
		key := fmt.Sprintf("%s:%d", c.Path, c.Start)
		if covered || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Start < out[j].Start
	})
	return out
}

// maxRecent is how many recent committers are added after the owners.
const maxRecent = 3

func people(owners []impact.AskPerson, recent []Committer) []Person {
	out := []Person{}
	seen := map[string]bool{}
	for _, p := range owners {
		name := strings.TrimSpace(p.DisplayName)
		if name == "" {
			name = p.IdentityID
		}
		seen[strings.ToLower(name)] = true
		out = append(out, Person{Name: name, Basis: BasisOwnership, Files: p.Files, Share: p.Share, Window: p.Window})
	}
	added := 0
	for _, c := range recent {
		key := strings.ToLower(strings.TrimSpace(c.Name))
		if key == "" || seen[key] || isBot(key) || added == maxRecent {
			continue
		}
		seen[key] = true
		added++
		out = append(out, Person{Name: strings.TrimSpace(c.Name), Basis: BasisRecent, Commits: c.Commits})
	}
	return out
}

func isBot(name string) bool {
	return strings.HasSuffix(name, "[bot]") || strings.HasSuffix(name, "-bot") || name == "github-actions" || name == "dependabot"
}

func limits(g *impact.Graph, x Extra) Limits {
	l := Limits{Truncated: g.Truncated, Unseen: map[string]int{}}
	if g.Diff != nil {
		for _, f := range g.Diff.Files {
			if !f.InIndex && f.Status != "D" && isCode(f.Path) {
				l.NotIndexed++
			}
		}
	}
	for k, v := range g.Unseen.Counts {
		l.Unseen[k] = v
	}
	if x.SnapshotCommit != "" && x.HeadCommit != "" && x.SnapshotCommit != x.HeadCommit {
		l.SnapshotBehind, l.SnapshotCommit = true, x.SnapshotCommit
	}
	return l
}

// codeExts are the source files a test is expected for.
var codeExts = map[string]bool{".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true, ".vue": true, ".svelte": true,
	".go": true, ".py": true, ".java": true, ".kt": true, ".rb": true, ".php": true, ".cs": true, ".rs": true, ".swift": true, ".scala": true}

// isCode reports a source file (by role and extension) that tests are expected for.
func isCode(p string) bool {
	if filerole.Of(p) != filerole.Code || !codeExts[strings.ToLower(path.Ext(p))] {
		return false
	}
	base := strings.ToLower(path.Base(p))
	return !strings.HasSuffix(base, ".d.ts")
}

func missingTests(g *impact.Graph, tree []string) TestReport {
	t := TestReport{NoPair: []string{}, PairUnchanged: []PairMiss{}, GraphUntestedK: []string{}}
	t.GraphTests = len(g.Tests.Files)
	seeds := map[string]impact.Node{}
	for _, n := range g.Seeds {
		seeds[n.ID] = n
	}
	for _, id := range g.Tests.Untested {
		if n, ok := seeds[id]; ok && isCode(n.Path) {
			t.GraphUntested++
			at := n.Path
			if n.Symbol != "" {
				at = n.Symbol
			}
			t.GraphUntestedK = append(t.GraphUntestedK, at)
		}
	}
	if g.Diff == nil {
		return t
	}
	changed := map[string]bool{}
	for _, f := range g.Diff.Files {
		changed[f.Path] = true
		if filerole.IsTestCode(f.Path) && f.Status != "D" {
			t.TestsChanged++
		}
	}
	tests := testIndex(tree)
	for _, f := range g.Diff.Files {
		if f.Status == "D" || !testable(f.Path) {
			continue
		}
		pairs := TestPairs(f.Path, tests)
		if !isCode(f.Path) && len(pairs) == 0 {
			continue // a config-looking file nobody tests is not expected to have tests
		}
		t.CodeFiles++
		var touched bool
		for _, p := range pairs {
			if changed[p] {
				touched = true
			}
		}
		switch {
		case touched:
			t.Covered++
		case len(pairs) == 0:
			t.NoPair = append(t.NoPair, f.Path)
		default:
			t.PairUnchanged = append(t.PairUnchanged, PairMiss{Path: f.Path, Tests: pairs})
		}
	}
	return t
}

// testIndex keeps the runnable test files of a tree, by path.
// testable is a code file, or a config-looking one written in a code
// language (src/config/security.config.ts), which counts once it has tests.
func testable(p string) bool {
	if isCode(p) {
		return true
	}
	return filerole.Of(p) == filerole.Config && codeExts[strings.ToLower(path.Ext(p))]
}

func testIndex(tree []string) map[string]bool {
	out := map[string]bool{}
	for _, p := range tree {
		// filerole does not know RSpec / minitest names yet.
		if filerole.IsTestCode(p) || strings.HasSuffix(p, "_spec.rb") || strings.HasSuffix(p, "_test.rb") {
			out[p] = true
		}
	}
	return out
}

// TestPairs finds the tests of a source file by name convention, among the
// test files of the tree:
//
//	dir/foo.ts      ↔ dir/foo.spec.ts, dir/foo.test.ts, dir/__tests__/foo(.test).ts, test/… mirror of src/…
//	dir/foo.go      ↔ dir/foo_test.go (else any dir/*_test.go: Go tests a package)
//	dir/foo.py      ↔ dir/test_foo.py, dir/foo_test.py, dir/tests/test_foo.py, tests/… mirror
//	src/main/…/Foo.java ↔ src/test/…/FooTest.java (Tests, IT), same for .kt
//	app/…/foo.rb    ↔ spec/…/foo_spec.rb, test/…/foo_test.rb
func TestPairs(p string, tests map[string]bool) []string {
	dir, base := path.Dir(p), path.Base(p)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	var cands []string
	add := func(ps ...string) { cands = append(cands, ps...) }
	mirrors := mirrorDirs(dir)
	switch strings.ToLower(ext) {
	case ".go":
		add(path.Join(dir, stem+"_test.go"))
	case ".py":
		for _, d := range append([]string{dir, path.Join(dir, "tests")}, mirrors...) {
			add(path.Join(d, "test_"+stem+".py"), path.Join(d, stem+"_test.py"))
		}
	case ".java", ".kt", ".scala":
		td := strings.Replace(dir, "src/main/", "src/test/", 1)
		for _, sfx := range []string{"Test", "Tests", "IT", "Spec"} {
			add(path.Join(td, stem+sfx+ext))
		}
	case ".rb":
		rel := strings.TrimPrefix(strings.TrimPrefix(dir, "app/"), "lib/")
		add(path.Join("spec", rel, stem+"_spec.rb"), path.Join("test", rel, stem+"_test.rb"))
	default: // JS / TS family: any test extension (foo.ts ↔ foo.spec.tsx is rare but legal)
		for _, d := range append([]string{dir, path.Join(dir, "__tests__")}, mirrors...) {
			add(path.Join(d, stem+".")) // prefix: matched below
		}
	}
	out := []string{}
	seen := map[string]bool{}
	keep := func(t string) {
		if !seen[t] && t != p {
			seen[t] = true
			out = append(out, t)
		}
	}
	for _, c := range cands {
		if strings.HasSuffix(c, ".") { // JS prefix candidate
			for t := range tests {
				if rest, ok := strings.CutPrefix(t, c); ok && jsTestRest(rest) {
					keep(t)
				}
			}
			continue
		}
		if tests[c] {
			keep(c)
		}
	}
	if len(out) == 0 && strings.EqualFold(ext, ".go") { // Go: the package's tests
		for t := range tests {
			if path.Dir(t) == dir && strings.HasSuffix(t, "_test.go") {
				keep(t)
			}
		}
	}
	sort.Strings(out)
	return out
}

// jsTestRest accepts "spec.ts", "test.tsx", "e2e-spec.ts" and, inside
// __tests__ or test/, a bare "ts".
func jsTestRest(rest string) bool {
	parts := strings.Split(rest, ".")
	switch len(parts) {
	case 1:
		return codeExts["."+parts[0]]
	case 2:
		return (parts[0] == "spec" || parts[0] == "test" || parts[0] == "e2e-spec") && codeExts["."+parts[1]]
	}
	return false
}

// mirrorDirs are the test roots that mirror a source dir: src/a/b →
// test/a/b, tests/a/b, test/src/a/b; a/b (no src) → test/a/b, tests/a/b.
func mirrorDirs(dir string) []string {
	rel := strings.TrimPrefix(dir, "src/")
	if dir == "src" || dir == "." {
		rel = ""
	}
	out := []string{path.Join("test", rel), path.Join("tests", rel)}
	if strings.HasPrefix(dir, "src/") || dir == "src" {
		out = append(out, path.Join("test", dir))
	}
	return out
}
