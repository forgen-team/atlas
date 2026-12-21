package terms

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Loanwords: a question written in Korean names much of what code calls in
// English by the English word spelled in Hangul (워크플로우 for workflow,
// 크리덴셜 for credential, 스크립트 for script). No dictionary has to list
// them: the Hangul spelling follows the English sounds, so each syllable is
// read back into the Latin letters that spell that sound in English, and a
// code word of the workspace spelled so is the word's alias. The workspace
// decides which: only a word its paths and symbols use on several files.
const (
	loanMinRunes = 2 // one syllable reads back into too many words
	loanPerWord  = 3
	// a word without a loanword's marks reads back only into a code word
	// this long: a native word of two syllables reads back into short
	// English words by chance (사레 → sale)
	loanMinLetters = 6
)

// loanMarked: the word has a syllable only a loanword spells — a lone
// consonant with the vowel Korean adds to it (크 트 스 드), or ㅅ before a
// y-vowel for the sh sound (션 셜 쇼).
func loanMarked(word string) bool {
	for _, r := range word {
		o := int(r) - 0xAC00
		if o < 0 || o >= 11172 {
			return false
		}
		i, m, f := o/588, o%588/28, o%28
		if (m == 18 && f == 0 && i != 11) || (i == 9 && loanShMedial[m] != nil) {
			return true
		}
	}
	return false
}

// Latin spellings of each jamo in English words, by the Korean loanword
// spelling (외래어 표기법) read backwards: the initial, the vowel and the final.
var (
	loanInitial = [][]string{
		{"g", "gg", "gu", "gh"},                 // ㄱ
		{"k", "c"},                              // ㄲ
		{"n", "nn", "kn"},                       // ㄴ
		{"d", "dd"},                             // ㄷ
		{"t"},                                   // ㄸ
		{"l", "ll", "r", "rr"},                  // ㄹ
		{"m", "mm"},                             // ㅁ
		{"b", "bb", "v"},                        // ㅂ
		{"p"},                                   // ㅃ
		{"s", "ss", "sh", "c", "sc", "th", "z"}, // ㅅ
		{"s", "ss"},                             // ㅆ
		{""},                                    // ㅇ
		{"j", "g", "z", "dg"},                   // ㅈ
		{"z", "tz"},                             // ㅉ
		{"ch", "tch", "t"},                      // ㅊ
		{"k", "c", "ck", "ch", "q", "cc"},       // ㅋ
		{"t", "tt", "th"},                       // ㅌ
		{"p", "pp", "f", "ff", "ph"},            // ㅍ
		{"h", "wh"},                             // ㅎ
	}
	loanMedial = [][]string{
		{"a", "u", "o"},                     // ㅏ
		{"a", "e", "ai"},                    // ㅐ
		{"ya", "ia"},                        // ㅑ
		{"ya"},                              // ㅒ
		{"u", "o", "e", "a", "i"},           // ㅓ
		{"e", "a", "ai", "ay", "ea"},        // ㅔ
		{"ye", "yo", "io", "ia", "ie"},      // ㅕ
		{"ye"},                              // ㅖ
		{"o", "au", "aw", "ow", "oa", "oo"}, // ㅗ
		{"wa", "wo", "ua"},                  // ㅘ
		{"wa"},                              // ㅙ
		{"we"},                              // ㅚ
		{"yo", "io"},                        // ㅛ
		{"u", "oo", "ou", "ew", "o"},        // ㅜ
		{"wo", "wa", "uo"},                  // ㅝ
		{"we"},                              // ㅞ
		{"wi", "wee", "ui"},                 // ㅟ
		{"u", "yu", "ew", "eu", "iu"},       // ㅠ
		{"", "e", "u", "i"},                 // ㅡ: mostly the vowel Korean adds to a lone consonant
		{"ui", "i"},                         // ㅢ
		{"i", "ee", "ea", "y", "e", "ie"},   // ㅣ
	}
	// the vowels of ㅅ before a y-vowel (셔, 션, 슈): the y is the sh sound
	loanShMedial = map[int][]string{2: {"a"}, 6: {"e", "o", "u", "a", "io", "ia"}, 7: {"e"}, 12: {"o"}, 17: {"u", "oo"}}
	loanFinal    = [][]string{{""}, {"k", "c", "ck", "g"}, {"k"}, {"x"}, {"n", "nn"}, {"n"}, {"n"}, {"t", "d"}, {"l", "ll", "r"}, {"l"}, {"lm"},
		{"l"}, {"l"}, {"l"}, {"l"}, {"l"}, {"m", "mm"}, {"p", "b"}, {"p"}, {"t", "d", "tt"}, {"t", "ss"}, {"ng", "n"}, {"t", "j"},
		{"t", "ch"}, {"k"}, {"t"}, {"p"}, {"t"}}
)

// loanPattern matches the lower-case English spellings a Hangul loanword
// (two syllables or more) reads back into; nil for anything else.
func loanPattern(word string) *regexp.Regexp {
	if utf8.RuneCountInString(word) < loanMinRunes {
		return nil
	}
	alt := func(list []string) string {
		l := append([]string{}, list...)
		sort.SliceStable(l, func(i, j int) bool { return len(l[i]) > len(l[j]) })
		return "(?:" + strings.Join(l, "|") + ")"
	}
	type syl struct{ i, m, f int }
	var syls []syl
	for _, r := range word {
		o := int(r) - 0xAC00
		if o < 0 || o >= 11172 {
			return nil
		}
		syls = append(syls, syl{o / 588, o % 588 / 28, o % 28})
	}
	var b strings.Builder
	b.WriteString("^")
	for k, s := range syls {
		ini, med := loanInitial[s.i], loanMedial[s.m]
		switch {
		case s.i == 9 && loanShMedial[s.m] != nil: // 셔 션 슈: sh / ti / ci / si
			ini, med = []string{"sh", "ti", "ci", "si", "ssi", "s"}, loanShMedial[s.m]
		case (s.i == 9 || s.i == 14 || s.i == 12) && s.m == 20 && s.f == 0: // 시 치 지 at a syllable's end: dash, batch, image
			med = append(append([]string{}, med...), "")
		case s.i == 11 && s.m == 13 && k > 0: // 우 after a vowel: the w of flow, low
			med = append(append([]string{}, med...), "w")
		case s.i == 11 && s.m == 20 && k > 0: // 이 after a vowel: the i/y of a diphthong (마이 my)
			med = append(append([]string{}, med...), "")
		}
		if k > 0 && s.i == 9 && syls[k-1].f == 1 { // 익스: x
			b.WriteString("(?:s|ss|)")
			b.WriteString(alt(med))
		} else if soft, hard, ok := softC(ini, med); ok && len(soft) > 0 {
			// ㅅ written c is the s sound only before e, i, y (cent, city):
			// 서버 is server, never cover
			b.WriteString("(?:" + alt(hard) + alt(med) + "|" + alt([]string{"c", "sc"}) + alt(soft) + ")")
		} else {
			if ok {
				ini = hard // no vowel here lets c be the s sound
			}
			b.WriteString(alt(ini))
			b.WriteString(alt(med))
		}
		b.WriteString("r?") // the r English writes after a vowel and Korean drops (워크 work, 포트 port)
		fin := loanFinal[s.f]
		if s.f == 1 && k+1 < len(syls) && syls[k+1].i == 9 {
			fin = append(append([]string{}, fin...), "x")
		}
		if s.f == 8 && k+1 < len(syls) && syls[k+1].i == 5 { // 플로: one l written twice in Hangul
			fin = append(append([]string{}, fin...), "")
		}
		b.WriteString(alt(fin))
	}
	b.WriteString("e?s?$") // a silent e (노드 node) and the plural
	return regexp.MustCompile(b.String())
}

// softC splits an initial's spellings that write c for the s sound (ㅅ):
// the other spellings, and the vowels a soft c may stand before. soft is
// ok is false when the initial has no such c.
func softC(ini, med []string) (soft, hard []string, ok bool) {
	if !slices.Contains(ini, "sc") {
		return nil, nil, false
	}
	for _, i := range ini {
		if i != "c" && i != "sc" {
			hard = append(hard, i)
		}
	}
	soft = []string{}
	for _, m := range med {
		if m != "" && strings.ContainsRune("eiy", rune(m[0])) {
			soft = append(soft, m)
		}
	}
	return soft, hard, true
}

// loaned are the workspace's code words a Hangul loanword spells (cached):
// those of the most files first.
func (ix *codeIndex) loaned(word string) []string {
	if ix == nil {
		return nil
	}
	ix.mu.Lock()
	got, ok := ix.loans[word]
	ix.mu.Unlock()
	if ok {
		return got
	}
	got = ix.loan(word)
	ix.mu.Lock()
	ix.loans[word] = got
	ix.mu.Unlock()
	return got
}

func (ix *codeIndex) loan(word string) []string {
	re := loanPattern(word)
	if re == nil {
		return nil
	}
	type hit struct {
		tok   string
		files int
	}
	var hits []hit
	marked := loanMarked(word)
	for tok, ids := range ix.tokens {
		if len(ids) >= romanMinFiles && (marked || len(tok) >= loanMinLetters) && re.MatchString(tok) {
			hits = append(hits, hit{tok, len(ids)})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].files != hits[j].files {
			return hits[i].files > hits[j].files
		}
		return hits[i].tok < hits[j].tok
	})
	var out []string
	for _, h := range hits[:min(len(hits), loanPerWord)] {
		out = append(out, h.tok)
	}
	return out
}
