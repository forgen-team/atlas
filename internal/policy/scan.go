package policy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/parse"
)

// fileScan is what one file yields.
type fileScan struct {
	signals  []Signal
	comments []Comment
	keys     []string // store-key literals outside reads (scan_store.go)
}

// scanFile parses one TS/JS/Vue file and returns its signals and flagged
// comments (lines are file lines; Symbol is filled later from symbols).
func scanFile(ctx context.Context, pool *parse.Pool, p string, src []byte) (fileScan, error) {
	var out fileScan
	text := string(src)
	test := filerole.IsTest(p)
	if strings.EqualFold(path.Ext(p), ".vue") {
		for _, b := range parse.VueScripts(src) {
			tr, err := pool.Parse(ctx, b.Lang, b.Src)
			if err != nil {
				return out, err
			}
			newScanner(tr, int(b.LineOffset), text, p, test, &out).run()
		}
		return out, nil
	}
	lang, ok := parse.LangForPath(p)
	if !ok {
		return out, nil
	}
	tr, err := pool.Parse(ctx, lang, src)
	if err != nil {
		return out, err
	}
	newScanner(tr, 0, text, p, test, &out).run()
	return out, nil
}

// scanner walks one tree (a file or one Vue script block).
type scanner struct {
	t       *parse.Tree
	lineOff int
	src     string // whole file (span hashes)
	path    string
	test    bool
	out     *fileScan
	// comments by the row they end on (leading-comment lookup).
	commentEnd map[uint32]int
	// imports: the names a test file imports from its own code (test refs).
	imports []string
}

func newScanner(t *parse.Tree, lineOff int, src, p string, test bool, out *fileScan) *scanner {
	return &scanner{t: t, lineOff: lineOff, src: src, path: p, test: test, out: out, commentEnd: map[uint32]int{}}
}

func (s *scanner) run() {
	if len(s.t.Nodes) == 0 {
		return
	}
	for i := range s.t.Nodes {
		if s.kind(i) == "comment" {
			s.commentEnd[s.t.Nodes[i].EndRow] = i
			s.onComment(i)
		}
	}
	for i := range s.t.Nodes {
		s.visit(i)
	}
}

// visit dispatches one node; test files only yield test names.
func (s *scanner) visit(i int) {
	k := s.kind(i)
	if s.test {
		switch k {
		case "import_statement":
			s.onTestImport(i)
		case "call_expression":
			s.onTestCall(i)
		}
		return
	}
	switch k {
	case "lexical_declaration":
		s.onConstDecl(i)
	case "enum_declaration":
		s.onEnum(i)
	case "public_field_definition":
		s.onStaticField(i)
	case "if_statement":
		s.onIf(i)
	case "ternary_expression":
		s.onTernary(i)
	case "switch_statement":
		s.onSwitch(i)
	case "call_expression":
		s.onCall(i)
	case "decorator":
		s.onDecorator(i)
	case "new_expression", "throw_statement":
		s.onThrowOrNew(i)
	case "pair":
		s.onPair(i)
	case "assignment_expression":
		s.onAssign(i)
	case "string", "template_string":
		s.onKeyLiteral(i)
	}
}

// add records a signal for node range [a, b] (b < 0: same as a).
func (s *scanner) add(sig Signal, a, b int) {
	if b < 0 {
		b = a
	}
	sig.Path = s.path
	sig.Start, sig.End = s.line(a), s.endLine(b)
	if sig.Text == "" {
		sig.Text = clip(collapse(s.text(a)), 160)
	}
	if note := s.leadingNote(a); note != "" && sig.Note == "" {
		sig.Note = note
		if row := s.t.Nodes[a].StartRow; row > 0 {
			if c, ok := s.commentEnd[row-1]; ok {
				sig.Start = s.line(c) // the span quotes the comment too
			}
		}
	}
	sig.Literals = uniq(sig.Literals)
	sig.Refs = uniq(sig.Refs)
	sig.Hash = evidence.SpanHash(s.src, sig.Start, sig.End)
	s.out.signals = append(s.out.signals, sig)
}

// leadingNote is the Korean text of the comment ending on the row just
// above the statement that contains node i.
func (s *scanner) leadingNote(i int) string {
	st := s.statement(i)
	row := s.t.Nodes[st].StartRow
	if row == 0 {
		return ""
	}
	c, ok := s.commentEnd[row-1]
	if !ok {
		return ""
	}
	return koreanPhrase(commentText(s.text(c)))
}

// statement climbs to the enclosing statement / declaration / class member.
func (s *scanner) statement(i int) int {
	for j := i; j >= 0; j = s.parent(j) {
		k := s.kind(j)
		if strings.HasSuffix(k, "_statement") || strings.HasSuffix(k, "_declaration") || k == "public_field_definition" ||
			k == "pair" || k == "property_signature" || k == "enum_assignment" {
			return j
		}
	}
	return i
}

// --- tree helpers ---

func (s *scanner) kind(i int) string { return s.t.Nodes[i].Kind }

func (s *scanner) text(i int) string { return s.t.Text(i) }

func (s *scanner) field(i int, name string) int { return s.t.ChildByField(i, name) }

func (s *scanner) parent(i int) int { return int(s.t.Nodes[i].Parent) }

func (s *scanner) line(i int) int { return int(s.t.Nodes[i].StartRow) + 1 + s.lineOff }

func (s *scanner) endLine(i int) int { return int(s.t.Nodes[i].EndRow) + 1 + s.lineOff }

// named returns the named, non-extra children of i.
func (s *scanner) named(i int) []int {
	var out []int
	for _, c := range s.t.Children(i) {
		if n := &s.t.Nodes[c]; n.Named && !n.Extra {
			out = append(out, c)
		}
	}
	return out
}

func (s *scanner) hasToken(i int, tok string) bool {
	for _, c := range s.t.Children(i) {
		if !s.t.Nodes[c].Named && s.text(c) == tok {
			return true
		}
	}
	return false
}

// unwrap looks through parentheses, `as` / `satisfies` / non-null.
func (s *scanner) unwrap(i int) int {
	for i >= 0 {
		switch s.kind(i) {
		case "parenthesized_expression", "as_expression", "satisfies_expression", "non_null_expression":
			kids := s.named(i)
			if len(kids) == 0 {
				return i
			}
			i = kids[0]
		default:
			return i
		}
	}
	return i
}

// args returns the argument nodes of a call / new expression.
func (s *scanner) args(call int) []int {
	if as := s.field(call, "arguments"); as >= 0 && s.kind(as) == "arguments" {
		return s.named(as)
	}
	return nil
}

// stringValue returns a string literal's value (or a template's raw text
// with ${…} kept); tmpl reports a template with substitutions.
func (s *scanner) stringValue(i int) (v string, ok bool) {
	switch s.kind(i) {
	case "string":
		t := s.text(i)
		if len(t) >= 2 {
			return t[1 : len(t)-1], true
		}
	case "template_string":
		t := s.text(i)
		if len(t) >= 2 {
			return t[1 : len(t)-1], true
		}
	}
	return "", false
}

// --- text helpers ---

var reSpace = regexp.MustCompile(`\s+`)

func collapse(t string) string { return strings.TrimSpace(reSpace.ReplaceAllString(t, " ")) }

func clip(t string, n int) string {
	r := []rune(t)
	if len(r) <= n {
		return t
	}
	return string(r[:n]) + "…"
}

func hasHangul(t string) bool {
	for _, r := range t {
		if unicode.Is(unicode.Hangul, r) {
			return true
		}
	}
	return false
}

// commentText strips comment markers and JSDoc stars.
func commentText(c string) string {
	c = strings.TrimPrefix(c, "//")
	c = strings.TrimPrefix(c, "/*")
	c = strings.TrimSuffix(c, "*/")
	var lines []string
	for _, l := range strings.Split(c, "\n") {
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "*"))
		if l != "" && !strings.HasPrefix(l, "@") {
			lines = append(lines, l)
		}
	}
	return collapse(strings.Join(lines, " "))
}

// koreanPhrase is a comment's text when it has Hangul, clipped to one short phrase.
func koreanPhrase(t string) string {
	if !hasHangul(t) {
		return ""
	}
	t = strings.TrimLeft(t, "0123456789.)-:* ")
	if i := strings.Index(t, ". "); i > 0 {
		t = t[:i]
	}
	t = strings.TrimSpace(strings.TrimSuffix(t, "."))
	if !hasHangul(t) {
		return ""
	}
	return clip(t, 40)
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range in {
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// textHash is a short sha256 of text (comments, which span hashes ignore).
func textHash(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:16])
}
