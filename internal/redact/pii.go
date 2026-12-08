package redact

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// piiRule is a personal-data rule. reject (may be nil) drops candidates the
// regexp finds but that are not personal data after all; most false-positive
// suppression lives there because RE2 has no look-around. need (may be
// empty) are literals of which at least one must occur in the text, a cheap
// guard that keeps slow regexps off most files. find (may be nil) replaces
// the regexp when a rule is faster to run from a different anchor.
type piiRule struct {
	rule
	reject func(s string, start, end int) bool
	need   []string
	find   func(s string) [][]int
}

func (r piiRule) matches(s string) [][]int {
	if len(r.need) > 0 && !slices.ContainsFunc(r.need, func(n string) bool { return strings.Contains(s, n) }) {
		return nil
	}
	if r.find != nil {
		return r.find(s)
	}
	return r.re.FindAllStringSubmatchIndex(s, -1)
}

func pii(kind, expr string, group int, reject func(s string, start, end int) bool, need ...string) piiRule {
	return piiRule{rule: rule{kind, regexp.MustCompile(expr), group}, reject: reject, need: need}
}

// piiRules run after the secret rules, in order: longer, more specific
// numbers first so a 13-digit number is never half-eaten by a phone rule.
var piiRules = []piiRule{
	// 주민등록번호: YYMMDD + [1-4] + 6 digits. The date must exist (rejects most
	// 13-digit IDs). No check digit: numbers issued since 2020-10 are random.
	pii("rrn", `\d{6}-?[1-4]\d{6}`, 0, rejectRRN),
	// 외국인등록번호: same shape, 7th digit 5-8.
	pii("frn", `\d{6}-?[5-8]\d{6}`, 0, rejectRRN),
	// 카드번호: 15-16 digits (plain or grouped), issuer prefix, Luhn.
	pii("card", `\d{4}[- ]\d{4}[- ]\d{4}[- ]\d{3,4}|\d{4}[- ]\d{6}[- ]\d{5}|\d{15,16}`, 0, rejectCard),
	// 휴대전화: 010-XXXX-XXXX, 01[16789]-XXX(X)-XXXX, +82 forms.
	pii("mobile", `(?:\+82[- ]?0?|0)10[- .]?\d{4}[- .]?\d{4}|01[16789][- .]?\d{3,4}[- .]?\d{4}`, 0, rejectUnisolated),
	// 지역 전화: area code + 3-4 digit + 4 digit, separators required (plain
	// 10-digit numbers are indistinguishable from numeric constants). 080 is
	// left out: the toll-free 수신거부 number of an ad message is a business line.
	pii("phone", `\(?0(?:2|[3-6][1-5]|70)\)?[- .]\d{3,4}[- .]\d{4}`, 0, rejectUnisolated),
	// 이메일. Example domains are masked too (consistency over cleverness).
	pii("email", `[A-Za-z0-9][A-Za-z0-9._%+-]*@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`, 0, rejectEmail, "@"),
	// 건강보험증 번호 [추정 — 공식 형식 확인 필요]: 11 digits only counts when a
	// health-insurance keyword sits just before it on the same line.
	{rule: rule{kind: "health_ins"}, reject: rejectUnisolated, find: findHealthIns},
	// 한글 이름 + 생년월일이 같은 줄 20자 안에 붙어 있는 경우.
	{rule: rule{kind: "name_birth", group: 0}, find: findNameBirth},
}

// A name is exactly 3 syllables (2- and 4-syllable "names" are mostly
// ordinary words) starting with a common surname. nameBeforeRE matches the
// end of the text before a date: name, at most 6 separators, optional birth
// label. A hangul key followed by ':' or '=' ("접수일: '20240115'") never
// counts because those characters are not separators. A name after the date
// needs a birth label before the date (nameAfterRE).
var (
	nameBeforeRE = regexp.MustCompile(`([가-힣]{3})[ \t,/|(\[·"'-]{1,6}(?:` + birthLabel + `)?$`)
	labelRE      = regexp.MustCompile(birthLabel + `$`)
	nameAfterRE  = regexp.MustCompile(`^[ \t,/|)\]"']{1,6}([가-힣]{3})`)
	// 2006-01-02 / 2006.1.2 / 2006/1/2 / 2006년 1월 2일 (digit-only forms are found by birthCandidates).
	dottedDateRE = regexp.MustCompile(`^(?:19|20)\d{2}(?:[-./]\d{1,2}[-./]\d{1,2}| ?년 ?\d{1,2} ?월 ?\d{1,2} ?일)`)
)

const birthLabel = `(?i:생년월일|생일|출생일?|dob|birth\w*|bday)[ \t:：="'\])]{0,4}`

// nameWindow is how many bytes around a date are searched for the name.
const nameWindow = 48

// findNameBirth returns the spans "name … date" and "label date … name" of
// plausible birth dates. It looks for dates first (cheap) and only then at
// their surroundings, which is far faster on hangul-heavy code than a
// regexp that starts at every hangul run.
func findNameBirth(s string) [][]int {
	var spans [][]int
	last := 0
	for _, m := range birthCandidates(s) {
		ds, de := m[0], m[1]
		if ds < last || !isolatedBefore(s, ds) || !isolatedAfter(s, de) || !birthOK(s[ds:de]) {
			continue
		}
		before := s[runeStart(s, max(last, ds-nameWindow)):ds]
		if g := nameBeforeRE.FindStringSubmatchIndex(before); g != nil && wholeWord(before, g[2], g[3]) && looksLikeName(before[g[2]:g[3]]) {
			spans = append(spans, []int{ds - len(before) + g[2], de})
			last = de
			continue
		}
		if !labelRE.MatchString(before) {
			continue
		}
		after := s[de:min(len(s), de+nameWindow)]
		if g := nameAfterRE.FindStringSubmatchIndex(after); g != nil && wholeWord(s, de+g[2], de+g[3]) && looksLikeName(after[g[2]:g[3]]) {
			spans = append(spans, []int{ds, de + g[3]})
			last = de + g[3]
		}
	}
	return spans
}

// birthCandidates returns the date literals in s: runs of exactly 8 or 6
// digits (20060102, 060102) and dotted/hangul dates after a 4-digit year. A
// hand-written scan because a regexp tried at every digit is several times slower.
func birthCandidates(s string) [][]int {
	var out [][]int
	for i := 0; i < len(s); {
		if !isDigit(s[i]) {
			i++
			continue
		}
		j := i
		for j < len(s) && isDigit(s[j]) {
			j++
		}
		switch j - i {
		case 6, 8:
			out = append(out, []int{i, j})
		case 4:
			if m := dottedDateRE.FindStringIndex(s[i:min(len(s), i+24)]); m != nil {
				out = append(out, []int{i, i + m[1]})
			}
		}
		i = j
	}
	return out
}

// runeStart moves i forward to the start of a rune.
func runeStart(s string, i int) int {
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return i
}

// healthKeywords (lower case) must precede an 11-digit number for it to count as
// a health-insurance number.
var healthKeywords = func() []string {
	kw := []string{"건강보험", "보험증", "의료보험", "건보", "피보험자", "증번호"}
	for _, sep := range []string{"", "_", "-", " "} {
		kw = append(kw, "health"+sep+"ins", "insurance"+sep+"no", "insurance"+sep+"num", "insurance"+sep+"id")
	}
	return kw
}()

// healthTailRE is what follows a keyword: the rest of the word, up to 20
// non-digits on the same line, then 11 digits with optional separators.
var healthTailRE = regexp.MustCompile(`^[A-Za-z0-9_]*[^\n\d]{0,20}?(\d(?:[- ]?\d){10})`)

// findHealthIns finds the numbers after a keyword. Keywords are located with
// plain substring search, which is much faster than one big regexp on every file.
func findHealthIns(s string) [][]int {
	lower := asciiLower(s)
	var spans [][]int
	for _, kw := range healthKeywords {
		for from := 0; ; {
			i := strings.Index(lower[from:], kw)
			if i < 0 {
				break
			}
			from += i + len(kw)
			if m := healthTailRE.FindStringSubmatchIndex(s[from:min(len(s), from+80)]); m != nil {
				spans = append(spans, []int{from + m[2], from + m[3]})
			}
		}
	}
	slices.SortFunc(spans, func(a, b []int) int { return a[0] - b[0] })
	return slices.CompactFunc(spans, func(a, b []int) bool { return a[0] == b[0] })
}

// asciiLower lowercases A-Z only, so byte offsets stay valid for any UTF-8.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// isolated reports whether s[start:end] is not part of a longer token:
// no word char, '-', '.', '+' or '\' before it (UUID segments, versions,
// regex escapes) and no word char, '-' or ".<digit>" after it.
func isolated(s string, start, end int) bool {
	if start > 0 {
		switch c := s[start-1]; {
		case isWord(c), c == '-', c == '.', c == '+', c == '\\':
			return false
		}
	}
	if end < len(s) {
		c := s[end]
		if isWord(c) || c == '-' || (c == '.' && end+1 < len(s) && isDigit(s[end+1])) {
			return false
		}
	}
	return true
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isWord(c byte) bool {
	return isDigit(c) || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

func rejectUnisolated(s string, start, end int) bool { return !isolated(s, start, end) }

// rrnKeywords: an unhyphenated number starting with 1 is also a 13-digit
// epoch-millisecond timestamp (1.0e12-1.99e12), so it needs a nearby keyword.
var rrnKeywords = regexp.MustCompile(`(?i)주민|등록번호|생년|rrn|ssn|resident|jumin|birth|idnum|id_?no`)

func rejectRRN(s string, start, end int) bool {
	if !isolated(s, start, end) {
		return true
	}
	v := s[start:end]
	if !validMD(v[2:4], v[4:6]) {
		return true
	}
	if v[0] == '1' && !strings.Contains(v, "-") {
		return !rrnKeywords.MatchString(lineOf(s, start))
	}
	return false
}

// validMD checks a month/day (year unknown, so Feb 29 passes).
func validMD(mm, dd string) bool {
	m, err1 := strconv.Atoi(mm)
	d, err2 := strconv.Atoi(dd)
	if err1 != nil || err2 != nil || m < 1 || m > 12 || d < 1 {
		return false
	}
	return d <= [...]int{0, 31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}[m]
}

func lineOf(s string, pos int) string {
	from := strings.LastIndexByte(s[:pos], '\n') + 1
	to := strings.IndexByte(s[pos:], '\n')
	if to < 0 {
		return s[from:]
	}
	return s[from : pos+to]
}

func rejectCard(s string, start, end int) bool {
	if !isolated(s, start, end) {
		return true
	}
	d := digitsOf(s[start:end])
	if len(d) < 15 || len(d) > 16 || !cardPrefix(d) {
		return true
	}
	return !luhn(d)
}

// cardPrefix: Amex/JCB/Diners (3), Visa (4), Mastercard (51-55, 2221-2720), Discover/UnionPay (6).
// Digits 1, 7, 8, 9 and 0 never start a card, which also drops 16-digit
// timestamps (20240101120000xx) and numeric IDs.
func cardPrefix(d string) bool {
	switch d[0] {
	case '3', '4', '6':
		return true
	case '5':
		return d[1] >= '1' && d[1] <= '5'
	case '2':
		n, _ := strconv.Atoi(d[:4])
		return n >= 2221 && n <= 2720
	}
	return false
}

func digitsOf(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if isDigit(s[i]) {
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func luhn(d string) bool {
	sum := 0
	for i, alt := len(d)-1, false; i >= 0; i, alt = i-1, !alt {
		n := int(d[i] - '0')
		if alt {
			if n *= 2; n > 9 {
				n -= 9
			}
		}
		sum += n
	}
	return sum%10 == 0
}

// notEmailTLD are file extensions that look like a TLD in "logo@2x.png".
var notEmailTLD = set("png", "jpg", "jpeg", "gif", "svg", "webp", "ico", "bmp", "css", "scss", "less", "js", "jsx", "mjs", "cjs", "ts", "tsx",
	"json", "md", "html", "htm", "vue", "map", "woff", "woff2", "ttf", "eot", "otf", "mp4", "webm", "mov", "pdf", "xml", "yml", "yaml", "txt", "lock", "go", "py", "java", "kt")

func rejectEmail(s string, start, end int) bool {
	v := s[start:end]
	at := strings.IndexByte(v, '@')
	local, domain := v[:at], strings.ToLower(v[at+1:])
	if local == "git" || local == "ssh" { // git@github.com:org/repo — an SSH user, not a person
		return true
	}
	if notEmailTLD[domain[strings.LastIndexByte(domain, '.')+1:]] {
		return true
	}
	// logo@2x.png, icon@3x.svg: first domain label is an image density.
	return imageDensity.MatchString(domain)
}

var imageDensity = regexp.MustCompile(`^\dx\.`)

// surnames: the common Korean surnames; a name starts with one of them.
var surnames = func() map[rune]bool {
	m := map[rune]bool{}
	for _, r := range "김이박최정강조윤장임한오서신권황안송류전홍고문양손배백허유남심노하곽성차주우구민나진지엄채원천방공현함변염여추도소석선설마길연위표명기반왕금옥육인맹제모탁국어은편용예경봉사부" {
		m[r] = true
	}
	return m
}()

func looksLikeName(w string) bool {
	r, _ := utf8.DecodeRuneInString(w)
	return surnames[r]
}

// wholeWord: the name is a complete run of hangul, not a slice of a longer word.
func wholeWord(s string, start, end int) bool {
	if start > 0 {
		if r, _ := utf8.DecodeLastRuneInString(s[:start]); isHangul(r) {
			return false
		}
	}
	if end < len(s) {
		if r, _ := utf8.DecodeRuneInString(s[end:]); isHangul(r) {
			return false
		}
	}
	return true
}

func isHangul(r rune) bool { return r >= '가' && r <= '힣' }

func isolatedBefore(s string, start int) bool { return start == 0 || !isDigit(s[start-1]) }
func isolatedAfter(s string, end int) bool    { return end >= len(s) || !isDigit(s[end]) }

var digitRuns = regexp.MustCompile(`\d+`)

// birthOK checks that a date literal is a plausible birth date: a real
// calendar date whose year is 1900-2019. Later dates in text next to a name
// are document or schedule dates, not births; for 6-digit literals YY 20-29
// is ambiguous (1920s birth or 2020s document) and is rejected.
func birthOK(v string) bool {
	nums := digitRuns.FindAllString(v, -1)
	var year, md1, md2 string
	switch {
	case len(nums) == 1 && len(nums[0]) == 8:
		year, md1, md2 = nums[0][:4], nums[0][4:6], nums[0][6:]
	case len(nums) == 1 && len(nums[0]) == 6:
		n := nums[0]
		if n[0] == '2' {
			return false
		}
		year, md1, md2 = n[:2], n[2:4], n[4:]
	case len(nums) == 3:
		year, md1, md2 = nums[0], nums[1], nums[2]
	default:
		return false
	}
	y, _ := strconv.Atoi(year)
	return (len(year) == 2 || y >= 1900 && y <= 2019) && validMD(md1, md2)
}
