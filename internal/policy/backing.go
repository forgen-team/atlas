package policy

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// --- does anyone outside the code state this rule? (DESIGN §5.6 "정책 ↔ 문서 대조") ---
//
// Besides the exact message and the enum-like constant values (docs.go), a
// candidate is looked up in documents, tickets, PRs and chat by
//   - phrase:     the Korean core of its message, comment or test title —
//                 the sentence without its polite ending ("종료된 패키지만
//                 삭제할 수 있습니다" → "종료된 패키지만 삭제할 수"), so a
//                 ticket writing "…삭제할 수 있다" or "…삭제할 수 있음" agrees;
//   - code_value: the code values its conditions compare ('TERMINATE',
//                 'PENDING_PAYMENT', '횟수차감형');
//   - identifier: the specific names it uses (its function, the fields its
//                 conditions read: preventCouponRepeat, token_use).
// A probe counts only when it names this rule, not shared vocabulary: it must
// appear in at most maxProbeItems outside items and at most
// maxProbeCodeFiles code files, and at most maxProbeOwners of the checked
// candidates may use it (BadRequestError, className, ACTIVE, updated_at and
// "잠시 후 다시 시도해" are everybody's words). The exact-message matches of
// docs.go pass the same test, and a message too short to have a phrase core
// ("권한이 없습니다") backs nothing.

const (
	// maxProbeItems: a probe found in more outside items than this is
	// vocabulary (an error class, a common field), not one rule.
	maxProbeItems = 20
	// maxProbeOwners: a probe of more checked candidates than this is shared.
	maxProbeOwners = 2
	// maxProbeCodeFiles: a probe in more code files than this is the
	// codebase's vocabulary (className, ACTIVE), not one rule's.
	maxProbeCodeFiles = 10
	// minPhraseRunes / minPhraseWords: a phrase core needs this many runes
	// (spaces excluded) and words.
	minPhraseRunes = 9
	minPhraseWords = 3
)

// probe is one extra outside lookup of a candidate.
type probe struct {
	text   string
	kind   string // phrase | code_value | identifier
	signal int    // index into the candidate's signals
}

var (
	reIdent       = regexp.MustCompile(`[A-Za-z_$][A-Za-z0-9_$]*`)
	reSentenceEnd = regexp.MustCompile(`[.!?。\n]+`)
	reQuoteMarks  = regexp.MustCompile("[\"'`「」『』“”‘’()\\[\\]]")
	// politeEnd: the predicate ending of a Korean sentence, dropped from a
	// phrase core ("…할 수 있습니다" → "…할 수").
	politeEnd = []string{"있습니다", "없습니다", "않습니다", "됩니다", "합니다", "입니다", "습니다", "해주세요", "주세요", "바랍니다", "하세요",
		"있어요", "없어요", "않아요", "돼요", "해요", "예요", "이에요", "에요", "어요", "아요", "있다", "없다", "한다", "된다", "이다", "다", "요"}
	// copulaEnd: endings glued to a noun ("아이디입니다") — stripped, the noun kept.
	copulaEnd = []string{"입니다", "이에요", "예요", "이다", "임"}
	// jsWords are identifiers every file has.
	jsWords = set("undefined null true false this length value values index error errors data result response request params query body " +
		"status state type types item items list name names message code key keys id ids user users length")
)

// phraseCores are the Korean cores of a message / comment / test title:
// placeholders split it, every sentence becomes one core.
func phraseCores(t string) []string {
	var out []string
	for _, part := range rePlaceholder.Split(t, -1) {
		for _, sent := range reSentenceEnd.Split(part, -1) {
			if core := phraseCore(sent); core != "" && !contains(out, core) {
				out = append(out, core)
			}
		}
	}
	return out
}

// phraseCore drops quotes and the polite predicate ending; the rest must be
// at least minPhraseWords words and minPhraseRunes runes, four of them Hangul.
func phraseCore(sent string) string {
	fields := strings.Fields(reQuoteMarks.ReplaceAllString(sent, " "))
	for len(fields) > 0 && !hasHangul(fields[len(fields)-1]) { // trailing code / punctuation
		fields = fields[:len(fields)-1]
	}
	if len(fields) == 0 {
		return ""
	}
	last := fields[len(fields)-1]
	stripped := false
	for _, e := range copulaEnd {
		if strings.HasSuffix(last, e) && utf8.RuneCountInString(last) > utf8.RuneCountInString(e)+1 {
			fields[len(fields)-1] = strings.TrimSuffix(last, e)
			stripped = true
			break
		}
	}
	if !stripped {
		for _, e := range politeEnd {
			if strings.HasSuffix(last, e) {
				fields = fields[:len(fields)-1]
				break
			}
		}
	}
	if len(fields) < minPhraseWords {
		return ""
	}
	core := strings.Join(fields, " ")
	n, hangul := 0, 0
	for _, r := range core {
		if !unicode.IsSpace(r) {
			n++
		}
		if unicode.Is(unicode.Hangul, r) {
			hangul++
		}
	}
	if n < minPhraseRunes || hangul < 4 {
		return ""
	}
	return core
}

// candidateProbesOut are the extra lookups of a candidate, in signal order.
func candidateProbesOut(c *Candidate) []probe {
	var out []probe
	seen := map[string]bool{}
	add := func(text, kind string, i int) {
		if text == "" || seen[text] {
			return
		}
		seen[text] = true
		out = append(out, probe{text: text, kind: kind, signal: i})
	}
	for i, s := range c.Signals {
		for _, t := range []string{s.Message, s.Note, testTitle(s)} {
			for _, core := range phraseCores(t) {
				if core != collapse(s.Message) { // the whole message is matched by matchSignal
					add(core, "phrase", i)
				}
			}
		}
		if s.Kind == SigCondition || s.Kind == SigPermission || s.Kind == SigTransition {
			for _, l := range s.Literals {
				if v := literalCode(l); v != "" {
					add(v, "code_value", i)
				}
			}
		}
		if s.Kind == SigCondition || s.Kind == SigPermission || s.Kind == SigDateTime {
			for _, id := range reIdent.FindAllString(s.Text, -1) {
				if specificIdent(id) {
					add(id, "identifier", i)
				}
			}
		}
	}
	if n := shortSymbol(c.Symbol); specificIdent(n) {
		add(n, "identifier", 0)
	}
	return out
}

func testTitle(s Signal) string {
	if s.Kind == SigTest {
		return s.Name
	}
	return ""
}

// literalCode is an enum-like code value of a compared literal: an
// uppercase code (TERMINATE, PENDING_PAYMENT) or a Korean code word
// ('횟수차감형') of at least four runes without spaces.
func literalCode(l string) string {
	if len(l) < 2 || !strings.ContainsAny(l[:1], `'"`+"`") {
		return ""
	}
	v := strings.Trim(l, `'"`+"`")
	if reCodeValue.MatchString(v) {
		return v
	}
	if strings.ContainsAny(v, " \t") || utf8.RuneCountInString(v) < 4 {
		return ""
	}
	for _, r := range v {
		if !unicode.Is(unicode.Hangul, r) {
			return ""
		}
	}
	return v
}

// specificIdent: a camelCase / snake_case name of at least six characters
// that is not a word every file has.
func specificIdent(id string) bool {
	if len(id) < 6 || jsWords[strings.ToLower(id)] {
		return false
	}
	hump, lower := false, false
	for i, r := range id {
		if unicode.IsUpper(r) && i > 0 && lower {
			hump = true
		}
		lower = unicode.IsLower(r)
	}
	return hump || strings.Contains(strings.Trim(id, "_"), "_")
}

// backer finds outside mentions of the probes of many candidates.
type backer struct {
	c      *corpus
	owners map[string]int   // probe → checked candidates using it
	items  map[string][]hit // probe → outside hits (≤ maxProbeItems+1), memoized
	files  map[string][]hit // probe → markdown hits, memoized
	done   map[string]bool  // probes already looked up
	code   map[string]int   // probe → code files containing it (≤ maxProbeCodeFiles+1), memoized
	probes map[*Candidate][]probe
}

func newBacker(c *corpus, cands []*Candidate) *backer {
	b := &backer{c: c, owners: map[string]int{}, items: map[string][]hit{}, files: map[string][]hit{}, done: map[string]bool{}, code: map[string]int{},
		probes: map[*Candidate][]probe{}}
	for _, cand := range cands {
		ps := candidateProbesOut(cand)
		b.probes[cand] = ps
		seen := map[string]bool{}
		for _, p := range ps {
			seen[p.text] = true
		}
		for _, s := range cand.Signals {
			seen[collapse(s.Message)] = true
		}
		for t := range seen {
			b.owners[t]++
		}
	}
	return b
}

// back adds the probe hits of cand to its document matches: at most one
// hit per probe, documents (markdown) first, then outside items.
func (b *backer) back(ctx context.Context, cand *Candidate) error {
	for _, p := range b.probes[cand] {
		if b.owners[p.text] > maxProbeOwners {
			continue
		}
		hs, err := b.lookup(ctx, p)
		if err != nil {
			return err
		}
		if len(hs) == 0 {
			continue
		}
		h := hs[0]
		cand.Docs.Matches = append(cand.Docs.Matches, DocHit{Probe: p.text, Kind: p.kind, Value: p.text, Where: h.ref.where(), Line: h.line,
			Quote: h.text, Signal: p.signal, hit: h})
	}
	return nil
}

// keepSpecific drops the message matches of cand whose message is shared
// vocabulary: used by more than maxProbeOwners checked candidates or found
// in more than maxProbeItems outside items ("권한이 없습니다").
func (b *backer) keepSpecific(ctx context.Context, cand *Candidate) error {
	out := cand.Docs.Matches[:0]
	for _, d := range cand.Docs.Matches {
		if d.Kind == "message" {
			m := collapse(d.Probe)
			if b.owners[m] > maxProbeOwners {
				continue
			}
			if phraseCore(m) == "" { // "권한이 없습니다", "관리자에게 문의해 주세요": says no rule of its own
				continue
			}
			if _, err := b.lookup(ctx, probe{text: m, kind: "phrase"}); err != nil {
				return err
			}
			if len(b.items[m]) > maxProbeItems {
				continue
			}
			if n, err := b.codeFiles(ctx, m); err != nil || n > maxProbeCodeFiles {
				if err != nil {
					return err
				}
				continue
			}
		}
		out = append(out, d)
	}
	cand.Docs.Matches = out
	return nil
}

// lookup returns the lines stating p (markdown first), or nothing when p is
// in more than maxProbeItems outside items.
func (b *backer) lookup(ctx context.Context, p probe) ([]hit, error) {
	if !b.done[p.text] {
		b.done[p.text] = true
		if utf8.RuneCountInString(p.text) < 3 {
			return nil, nil
		}
		q := `"` + strings.ReplaceAll(p.text, `"`, `""`) + `"`
		var files, items []hit
		if err := b.c.searchFiles(ctx, q, p.text, 1, &files); err != nil {
			return nil, err
		}
		if err := b.c.searchItems(ctx, q, p.text, maxProbeItems+1, &items); err != nil {
			return nil, err
		}
		b.files[p.text], b.items[p.text] = keepStated(files, p), keepStated(items, p)
	}
	items := b.items[p.text]
	if len(items) > maxProbeItems {
		return nil, nil
	}
	if len(items)+len(b.files[p.text]) > 0 {
		n, err := b.codeFiles(ctx, p.text)
		if err != nil || n > maxProbeCodeFiles {
			return nil, err
		}
	}
	return append(append([]hit{}, b.files[p.text]...), items...), nil
}

// codeFiles counts the indexed files containing t (up to maxProbeCodeFiles+1).
func (b *backer) codeFiles(ctx context.Context, t string) (int, error) {
	if n, ok := b.code[t]; ok {
		return n, nil
	}
	var n int
	err := b.c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT rowid FROM code_fts WHERE code_fts MATCH ? LIMIT ?)`,
		`"`+strings.ReplaceAll(t, `"`, `""`)+`"`, maxProbeCodeFiles+1).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count code files: %w", err)
	}
	b.code[t] = n
	return n, nil
}

// keepStated keeps the hits whose line states p as a whole word (names and
// codes) or as a phrase that does not start inside a word.
func keepStated(hs []hit, p probe) []hit {
	var out []hit
	for _, h := range hs {
		if p.kind == "phrase" && phraseIn(h.text, p.text) || p.kind != "phrase" && statedWord(h.text, p.text) {
			out = append(out, h)
		}
	}
	return out
}

// statedWord: w occurs with no letter, digit or underscore on either side.
func statedWord(text, w string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], w)
		if j < 0 {
			return false
		}
		a, b := i+j, i+j+len(w)
		before, _ := utf8.DecodeLastRuneInString(text[:a])
		after, _ := utf8.DecodeRuneInString(text[b:])
		if (a == 0 || !wordRune(before)) && (b == len(text) || !wordRune(after)) {
			return true
		}
		i = a + 1
	}
}

// phraseIn: the phrase occurs not preceded by a letter (Korean endings may follow).
func phraseIn(text, p string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], p)
		if j < 0 {
			return false
		}
		a := i + j
		before, _ := utf8.DecodeLastRuneInString(text[:a])
		if a == 0 || !wordRune(before) {
			return true
		}
		i = a + 1
	}
}

func wordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
