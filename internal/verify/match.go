package verify

import (
	"context"
	"errors"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/redact"
)

// Matching of steps 3 and 4 tolerates what does not change a fact: the
// spelling of the excerpt (markdown emphasis and escapes, typographic quotes,
// odd spaces), the masks the outbound filter put in the prompt, the place an
// evidence names (its repository, file, symbol, PR or document id, line
// range), an elided middle ("a … b") and the quote marks a model adds around
// an excerpt cut mid-sentence. A value the excerpt does not hold still fails.

var (
	// reEscape: a markdown backslash escape ("\(" "\~" "\_").
	reEscape = regexp.MustCompile(`\\([!-/:-@\[-` + "`" + `{-~])`)
	// reEmphasis: bold / strong markers (** and __), never a single * or _ (code).
	reEmphasis = regexp.MustCompile(`\*\*|__`)
	// reLineRef: a line reference in a sentence — "9행", "12번째 줄", "line 9", "L9".
	reLineRef = regexp.MustCompile(`([0-9]+)\s*(?:번째\s*)?(?:행|줄|라인)|(?i:\blines?\s+|\bL)([0-9]+)\b`)
	// reGlued: a number glued to the word it is part of ("2FA", "3D", "4xx").
	reGlued = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])([0-9]+)([A-Za-z][A-Za-z0-9]*)`)
	// reDotted: a member path written in a sentence ("custom.dotenv.include").
	reDotted = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*(?:\.[A-Za-z_$][A-Za-z0-9_$]*)+$`)
	// reElision: where a model left part of an excerpt out.
	reElision = regexp.MustCompile(`\s*(?:…|\.{3,}|«(?:PII|SECRET):[a-z_]+»)\s*`)
)

var typographic = strings.NewReplacer(
	"“", `"`, "”", `"`, "„", `"`, "‘", "'", "’", "'", "‚", "'",
	"\u00a0", " ", "\u2007", " ", "\u202f", " ", "\u200b", "", "\ufeff", "", "\r\n", "\n", "\r", "\n",
)

// normText is the excerpt as matching reads it: typographic quotes made
// straight, odd spaces made plain, markdown escapes and emphasis removed.
func normText(s string) string {
	s = typographic.Replace(s)
	s = reEscape.ReplaceAllString(s, "$1")
	return reEmphasis.ReplaceAllString(s, "")
}

// Literals is the step-3 check of one sentence against one evidence: every
// number, identifier, quoted string and backtick code of the sentence is
// looked up in the evidence's quote (and its PR number / issue key), then —
// when not there — in the excerpt with the outbound masks applied, in the
// names of its place and, for "N행", in its line range. The evaluator re-checks
// claims with it (internal/eval) so both use one rule.
func Literals(claim string, ev evidence.Evidence) evidence.Verification {
	raw := SearchText(ev)
	v := evidence.Verify(claim, raw)
	if v.OK || len(v.Literals) == 0 {
		return v
	}
	text := normText(raw)
	masked, n, _ := redact.Text(raw)
	place := placeNames(ev)
	lines := lineRefs(claim)
	changed := false
	for i, l := range v.Literals {
		if l.Found {
			continue
		}
		byPlace := place != "" && (l.Kind != evidence.LitNumber || refersTo(claim, l.Norm)) && foundOne(l.Literal, place)
		if byPlace || l.Kind != evidence.LitNumber && placeLine(ev, l.Norm, claim) || foundOne(l.Literal, raw) || foundOne(l.Literal, text) || n > 0 && foundOne(l.Literal, masked) ||
			l.Kind == evidence.LitNumber && (inRange(ev, lines, l.Norm) || gluedIn(claim, l.Norm, raw+"\n"+place)) {
			v.Literals[i].Found, changed = true, true
		}
	}
	if !changed {
		return v
	}
	v.Matched, v.Missing = []string{}, []string{}
	for _, l := range v.Literals {
		if l.Found {
			v.Matched = append(v.Matched, l.Text)
		} else {
			v.Missing = append(v.Missing, l.Text)
		}
	}
	v.OK = len(v.Missing) == 0
	return v
}

// foundOne checks one literal against text, a quoted string or code with an
// elided middle ("a ... b") part by part in order.
func foundOne(l evidence.Literal, text string) bool {
	if l.Kind == evidence.LitNumber {
		for _, n := range evidence.ExtractNumbers(text) {
			if n.Norm == l.Norm {
				return true
			}
		}
		return false
	}
	if l.Kind == evidence.LitIdent {
		return evidence.Verify("`"+l.Norm+"`", text).OK
	}
	if reDotted.MatchString(l.Norm) { // a.b.c: each member is a name of the excerpt (YAML keys, nested fields)
		for _, part := range strings.Split(l.Norm, ".") {
			if !evidence.Verify("`"+part+"`", text).OK {
				return false
			}
		}
		return true
	}
	flat := collapseSpace(text)
	return strings.Contains(flat, collapseSpace(l.Norm)) || inOrder(flat, l.Norm) || inOrder(collapseSpace(normText(text)), normText(l.Norm))
}

// gluedIn: the sentence writes number norm as part of a word ("2FA") and the
// text holds that word (any case, also inside a name: "Crawling2faFailed").
func gluedIn(claim, norm, text string) bool {
	lower := strings.ToLower(text)
	for _, m := range reGlued.FindAllStringSubmatch(claim, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && strconv.Itoa(n) == norm && strings.Contains(lower, strings.ToLower(m[1]+m[2])) {
			return true
		}
	}
	return false
}

// placeNames are the names an evidence's place gives: repository, path, file
// name and stem, symbol, PR / document id, issue key. Line numbers are left
// out (only a "N행" reference may use them, see inRange).
func placeNames(ev evidence.Evidence) string {
	l := ev.Locator
	var out []string
	add := func(s ...string) {
		for _, x := range s {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
	}
	if l.Path != "" {
		base := path.Base(l.Path)
		stem, _, _ := strings.Cut(base, ".")
		add(l.Path, base, stem)
		if l.Repo != "" {
			add(l.Repo, l.Repo+"/"+l.Path)
		}
	}
	add(l.Symbol, l.DocID, l.IssueKey, l.Heading)
	if l.PRNumber > 0 {
		add("#" + strconv.Itoa(l.PRNumber))
	}
	if repo, num, ok := strings.Cut(l.DocID, "#"); ok { // "internal-erp-backend#3372"
		add(repo, "#"+num, "PR #"+num)
	}
	return strings.Join(out, "\n")
}

// refersTo: the sentence writes number norm as a reference ("#3372", "PR 3372"),
// the only way a number may be matched by the place's names.
func refersTo(claim, norm string) bool {
	return regexp.MustCompile(`(?:#|(?i:\bPR)\s*#?)` + regexp.QuoteMeta(norm) + `\b`).MatchString(claim)
}

// lineRefs are the line numbers a sentence refers to ("9행", "line 12").
func lineRefs(claim string) map[string]bool {
	out := map[string]bool{}
	for _, m := range reLineRef.FindAllStringSubmatch(claim, -1) {
		for _, g := range m[1:] {
			if g != "" {
				if n, err := strconv.Atoi(g); err == nil {
					out[strconv.Itoa(n)] = true
				}
			}
		}
	}
	return out
}

// rePlaceLine is a place written with its line: "file.ts:12", "src/a/file.ts:12-14",
// "repo:src/a/file.ts:12".
var rePlaceLine = regexp.MustCompile(`^(?:([\w.-]+):)?([\w./@-]*\.[A-Za-z]+):(\d+)(?:-(\d+))?$`)

var (
	reBareLine = regexp.MustCompile(`^:\d+(?:-\d+)?$`)
	reFileLine = regexp.MustCompile("`((?:[\\w.-]+:)?[\\w./@-]*\\.[A-Za-z]+):\\d+(?:-\\d+)?`")
)

// placeLine: lit names the file of the code span (whole path, a tail of it or
// its name) and lines the span covers — "file.ts:12" said of the code at
// file.ts 3-17 is the place of that code, not text it has to contain.
func placeLine(ev evidence.Evidence, lit, claim string) bool {
	lit = strings.TrimSpace(lit)
	if m := reBareLine.FindStringSubmatch(lit); m != nil { // "`a.ts:352` 와 `:278`": the file said just before
		for _, f := range reFileLine.FindAllStringSubmatch(claim[:max(0, strings.Index(claim, "`"+lit+"`"))], -1) {
			if placeLine(ev, f[1]+lit, "") {
				return true
			}
		}
		return false
	}
	m := rePlaceLine.FindStringSubmatch(lit)
	l := ev.Locator
	if m == nil || l.Path == "" {
		return false
	}
	file := m[2]
	if m[1] == "" && l.Repo != "" && strings.HasPrefix(file, l.Repo+"/") { // "repo/src/a.ts:12"
		file = strings.TrimPrefix(file, l.Repo+"/")
		if ev.Kind != evidence.KindCodeSpan { // facts naming "repo:src/a.ts:12"
			return strings.Contains(SearchText(ev), l.Repo+":"+file+":"+m[3])
		}
	}
	if ev.Kind != evidence.KindCodeSpan || l.StartLine <= 0 {
		return false
	}
	if m[1] != "" && m[1] != l.Repo {
		return false
	}
	if l.Path != file && !strings.HasSuffix(l.Path, "/"+file) {
		return false
	}
	from, err := strconv.Atoi(m[3])
	if err != nil {
		return false
	}
	to := from
	if m[4] != "" {
		if to, err = strconv.Atoi(m[4]); err != nil || to < from {
			return false
		}
	}
	end := max(l.EndLine, l.StartLine)
	return from >= l.StartLine && to <= end
}

// inRange: number norm is a line the sentence refers to and the code span covers.
func inRange(ev evidence.Evidence, lines map[string]bool, norm string) bool {
	if ev.Kind != evidence.KindCodeSpan || !lines[norm] {
		return false
	}
	n, err := strconv.Atoi(norm)
	return err == nil && n >= ev.Locator.StartLine && n <= ev.Locator.EndLine
}

// QuoteMatches is step 4: the model's quote occurs in the excerpt (as
// normText reads both), with an elided middle matched part by part, the
// quote marks around it ignored, and an outbound mask standing for any text.
func QuoteMatches(excerpt, quote string) bool {
	if evidence.QuoteIn(excerpt, quote) {
		return true
	}
	q := strings.TrimSpace(normText(quote))
	q = strings.Trim(q, `"'`+"`「」『』 ")
	q = strings.TrimRight(q, ".。,")
	if strings.TrimSpace(reElision.ReplaceAllString(q, "")) == "" {
		return false
	}
	return inOrder(collapseSpace(normText(excerpt)), q)
}

// inOrder: every part of q between elisions occurs in text, in order.
func inOrder(text, q string) bool {
	parts := reElision.Split(collapseSpace(q), -1)
	at, hit := 0, false
	for _, p := range parts {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		if len(parts) > 1 && utf8.RuneCountInString(p) < minPartRunes {
			return false // "a … b" with a one-letter part would match almost anything
		}
		i := strings.Index(text[at:], p)
		if i < 0 {
			return false
		}
		at, hit = at+i+len(p), true
	}
	return hit
}

func collapseSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// minPartRunes: each part of an elided quote or literal is at least this long.
const minPartRunes = 3

// widenRunes bounds how far an excerpt cut mid-line is read on into its source.
const widenRunes = 120

// Excerpt is the text steps 3 and 4 read for an evidence: its quote, and for
// a document, ticket or PR excerpt the rest of the lines it was cut in (at
// most widenRunes each side) from the stored item, so a name or sentence the
// cut split ("유니크(`청구제출명세") is read whole. An excerpt no longer in its
// item is left as it is. The evaluator reads claims the same way.
func Excerpt(ctx context.Context, db evidence.DB, ev evidence.Evidence) (evidence.Evidence, error) {
	id := ev.Locator.ItemID
	if id == "" || ev.Kind == evidence.KindCodeSpan || strings.TrimSpace(ev.Quote) == "" {
		return ev, nil
	}
	raw, err := evidence.GetItem(ctx, db, id)
	if errors.Is(err, evidence.ErrNotFound) {
		return ev, nil
	}
	if err != nil {
		return ev, err
	}
	ev.Quote = widenIn(raw.Title+"\n"+raw.Body, ev.Quote)
	return ev, nil
}

func widened(ctx context.Context, db evidence.DB, items []Item) ([]Item, error) {
	out := make([]Item, len(items))
	for i, it := range items {
		ev, err := Excerpt(ctx, db, it.Evidence)
		if err != nil {
			return nil, err
		}
		out[i], out[i].Evidence = it, ev
	}
	return out, nil
}

// widenIn extends quote, where it occurs in source, to the line ends around it.
func widenIn(source, quote string) string {
	at := strings.Index(source, quote)
	if at < 0 {
		return quote
	}
	start, end := at, at+len(quote)
	for n := 0; start > 0 && source[start-1] != '\n' && n < widenRunes; n++ {
		_, size := utf8.DecodeLastRuneInString(source[:start])
		start -= size
	}
	for n := 0; end < len(source) && source[end] != '\n' && n < widenRunes; n++ {
		_, size := utf8.DecodeRuneInString(source[end:])
		end += size
	}
	return source[start:end]
}

func quoteFound(items []Item, q string) bool {
	for _, it := range items {
		if QuoteMatches(it.Evidence.Quote, q) {
			return true
		}
	}
	return false
}
