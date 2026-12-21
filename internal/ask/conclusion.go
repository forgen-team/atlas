package ask

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Conclusion is the one sentence that sums up how the asked feature works end
// to end, in the same register as the answer sentences: where it starts, what it goes through and what it ends
// up storing or changing. The model writes it from its own answer sentences;
// Claims are the 1-based numbers of the verified claims it sums up. Answers
// saved before it, and answers whose conclusion did not pass, have none.
type Conclusion struct {
	Text   string `json:"text"`
	Claims []int  `json:"claims"`
}

// conclusionMax bounds the sentence: the contract asks for about 90 characters
// in one sentence. The bound is loose (the page shows the whole sentence,
// wrapped) so a slightly long gist is kept; past it is a paragraph, not the gist.
const conclusionMax = 220

// conclusionContract is added with the hero rules (non-impact questions).
const conclusionContract = `
- In "conclusion", write exactly ONE sentence of about 90 characters in Korean (never two sentences; at most 25 words in English) that sums up how it works end to end: where it starts (the screen or action), what it goes through (the request, the server) and what it ends up storing, changing or returning. Name the places, not every value, condition or refusal (the sentences below carry those). Write it as a plain statement in the same register as your answer sentences (in Korean the polite "~합니다" ending, e.g. "수금 화면에서 … 입력하면 서버가 … 저장하고 … 다시 계산합니다."), starting with the subject or the place, never with a filler lead such as "결국", "요약하면", "즉", "In short" or "In summary", in business words with no code identifiers, file names, paths or backticks. Say nothing your answer sentences do not say, and list in "claims" the "n" of the answer sentences it sums up. Use null when your sentences do not show how it works.`

// conclusionSchema is the conclusion part of the output schema.
const conclusionSchema = `,
 "conclusion":{"text":"one sentence","claims":[1,2]}`

// digits are the numbers in a sentence: a conclusion may only repeat numbers
// its claims state.
var digits = regexp.MustCompile(`\d+`)

// codeWord is an identifier-like word (camelCase, snake_case, a dotted or
// slashed name): a conclusion carries none its claims do not.
var codeWord = regexp.MustCompile(`[A-Za-z_$][\w$]*(?:[./][\w$]+)+|[A-Za-z$]*[a-z][A-Z][\w$]*|[A-Za-z$]+_[\w$]*`)

// conclusionOf keeps the model's conclusion only when it stands on verified
// claims: it cites at least one sentence, every sentence it cites passed
// verification, and it adds no number or code name those claims do not
// state. Backticks go (it is said in words); empty, too long or malformed is
// none.
func conclusionOf(out modelOutput, kept []int, claims []Claim) *Conclusion {
	if len(out.Conclusion) == 0 {
		return nil
	}
	var raw struct {
		Text   string `json:"text"`
		Claims []any  `json:"claims"`
	}
	if json.Unmarshal(out.Conclusion, &raw) != nil {
		return nil
	}
	text := dropLead(strings.Join(strings.Fields(strings.ReplaceAll(raw.Text, "`", "")), " "))
	if text == "" || utf8.RuneCountInString(text) > conclusionMax || !hasLetter(text) {
		return nil
	}
	claimOf := claimNumbers(out.Answer, kept)
	c := &Conclusion{Text: text, Claims: []int{}}
	for _, v := range raw.Claims {
		n := number(v)
		got, ok := claimOf[n]
		if !ok {
			if sentenceExists(out.Answer, n) {
				return nil // it sums up a sentence that did not pass
			}
			continue
		}
		if !containsInt(c.Claims, got) {
			c.Claims = append(c.Claims, got)
		}
	}
	if len(c.Claims) == 0 {
		return nil
	}
	var said strings.Builder
	for _, n := range c.Claims {
		said.WriteString(claims[n-1].Text)
		said.WriteString("\n")
	}
	hay := strings.ToLower(said.String())
	for _, d := range digits.FindAllString(text, -1) {
		if !strings.Contains(hay, d) {
			return nil
		}
	}
	for _, w := range codeWord.FindAllString(text, -1) {
		if !strings.Contains(hay, strings.ToLower(w)) {
			return nil
		}
	}
	return c
}

// numberedSentences: the model gave its sentences numbers ("n").
func numberedSentences(sentences []sentence) bool {
	for _, s := range sentences {
		if number(s.N) > 0 {
			return true
		}
	}
	return false
}

// sentenceExists: the model wrote a sentence numbered n (its "n", else its position).
func sentenceExists(sentences []sentence, n int) bool {
	if !numberedSentences(sentences) {
		return n >= 1 && n <= len(sentences)
	}
	for _, s := range sentences {
		if number(s.N) == n {
			return true
		}
	}
	return false
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// leads are filler openings a summary sentence does not need: the line already
// sits on top of the answer as its gist.
var leads = regexp.MustCompile(`^(?i:결국|요약하면|정리하면|즉|in short|in summary|to sum up)[,，]?\s+`)

// dropLead removes a filler opening and capitalises what is left when it is
// Latin text.
func dropLead(text string) string {
	rest := leads.ReplaceAllString(text, "")
	if rest == text || rest == "" {
		return text
	}
	r, size := utf8.DecodeRuneInString(rest)
	return string(unicode.ToUpper(r)) + rest[size:]
}
