package policy

import (
	"regexp"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/outlang"
)

// Claims are deterministic template sentences (no LLM). Each signal offers
// variants from the most to the least specific; the first one whose every
// literal is found in the signal's code quote is used (so the evidence
// engine grades it code).
//
// The words around the literals follow the workspace's output language
// (outlang: en or ko); the literals — code in backticks, quoted strings,
// numbers — are the same in both, so a sentence verifies against the same
// quote alike. The Korean sentences are the ones stored before the language
// existed, unchanged.

var reNumberLit = regexp.MustCompile(`^-?[0-9][0-9_]*(\.[0-9]+)?$`)

// quoted wraps a string literal for a claim in quotes the literal checker reads.
func quoted(t string) string {
	t = collapse(t)
	if !strings.ContainsAny(t, "'\n") {
		return "'" + t + "'"
	}
	return "「" + t + "」"
}

// code wraps code in backticks ("" when it cannot be).
func code(t string) string {
	t = collapse(t)
	if t == "" || strings.Contains(t, "`") {
		return ""
	}
	return "`" + t + "`"
}

// litPhrase shows one literal of the source: a number bare, a string in
// quotes, anything else as code.
func litPhrase(raw string) string {
	switch {
	case reNumberLit.MatchString(raw):
		return raw
	case len(raw) >= 2 && (raw[0] == '\'' || raw[0] == '"'):
		return quoted(raw[1 : len(raw)-1])
	}
	return code(raw)
}

func phrases(list []string) string {
	var out []string
	for _, l := range list {
		if p := litPhrase(l); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, ", ")
}

// claimVariants are the candidate sentences for one signal.
func claimVariants(s Signal, l outlang.Lang) []string {
	switch s.Kind {
	case SigConstant:
		return constantClaims(s, l)
	case SigCondition, SigPermission, SigDateTime:
		return conditionClaims(s, l)
	case SigSchema:
		list := codeList(s.Parts)
		if list == "" {
			return nil
		}
		return []string{code(s.Name) + l.Pick(" validation: ", " 검증: ") + list, l.Pick("Validation: ", "검증: ") + list}
	case SigTransition:
		if l != outlang.KO {
			v := "changes " + code(s.Name) + " to " + litPhrase(s.To)
			if s.From != "" {
				return []string{"changes " + code(s.Name) + " from " + litPhrase(s.From) + " to " + litPhrase(s.To), v}
			}
			return []string{v}
		}
		v := code(s.Name) + " 를 " + litPhrase(s.To) + " 로 바꾼다"
		if s.From != "" {
			return []string{litPhrase(s.From) + " 인 " + v, v}
		}
		return []string{v}
	case SigMessage:
		return []string{messageLabel(s.Effect, l) + ": " + quoted(s.Message)}
	case SigTest:
		return []string{l.Pick("Test: ", "테스트: ") + quoted(s.Name)}
	}
	return nil
}

// codeList shows each constraint as code (`min(8)`, `max(100)`).
func codeList(parts []string) string {
	var out []string
	for _, p := range parts {
		if c := code(p); c != "" {
			out = append(out, c)
		}
	}
	return strings.Join(out, ", ")
}

// messageLabel starts a message sentence; cards.ClassifyForm and the review
// board (messageKinds) read these prefixes in both languages.
func messageLabel(effect string, l outlang.Lang) string {
	switch effect {
	case "throw":
		return l.Pick("Error message", "오류 문구")
	case "respond":
		return l.Pick("Response message", "응답 문구")
	}
	return l.Pick("Notice message", "안내 문구")
}

func constantClaims(s Signal, l outlang.Lang) []string {
	name := code(s.Name)
	values, defined := l.Pick(" values: ", " 의 값: "), l.Pick(" is defined", " 이 정의되어 있다")
	switch {
	case len(s.Parts) > 0 && strings.Contains(s.Parts[0], ": "):
		var kv []string
		for _, p := range s.Parts {
			k, v, _ := strings.Cut(p, ": ")
			if lp := litPhrase(v); lp != "" {
				kv = append(kv, code(k)+" = "+lp)
			}
		}
		return []string{name + values + strings.Join(kv, ", "), name + defined}
	case len(s.Parts) > 0:
		return []string{name + values + phrases(s.Parts), name + defined}
	case reNumberLit.MatchString(s.Value):
		return []string{name + l.Pick(" is ", " 는 ") + s.Value + l.Pick("", " 이다")}
	}
	return []string{name + l.Pick(" is ", " 는 ") + quoted(s.Value) + l.Pick("", " 이다")}
}

func conditionClaims(s Signal, l outlang.Lang) []string {
	prefix := ""
	switch s.Kind {
	case SigPermission:
		prefix = l.Pick("Permission check: ", "권한 검사: ")
	case SigDateTime:
		prefix = l.Pick("Date/time rule: ", "날짜·시간 규칙: ")
	}
	if s.Effect == "guard" || s.Text == "" || s.Kind == SigDateTime && s.Effect == "" {
		return []string{prefix + code(s.Name) + l.Pick(" with ", " 에 ") + phrases(s.Literals)}
	}
	cond := code(s.Text)
	if s.Name != "" && s.Name == s.Text && s.Value != "" {
		return []string{prefix + code(s.Name) + l.Pick(" branches on ", " 가 ") + phrases(s.Literals) + l.Pick("", " 에 따라 나뉜다")} // switch
	}
	if l != outlang.KO {
		when := "When "
		if prefix != "" {
			when = "when "
		}
		var out []string
		for _, e := range effectPhrases(s, l) {
			out = append(out, prefix+when+cond+", "+e)
		}
		return append(out, prefix+when+cond+", the handling differs")
	}
	var out []string
	for _, e := range effectPhrases(s, l) {
		out = append(out, prefix+cond+" 이면 "+e)
	}
	return append(out, prefix+cond+" 일 때 처리가 달라진다")
}

func effectPhrases(s Signal, l outlang.Lang) []string {
	if l != outlang.KO {
		return effectPhrasesEn(s)
	}
	switch s.Effect {
	case "throw":
		if s.Message != "" {
			return []string{"오류를 낸다: " + quoted(s.Message), "오류를 낸다"}
		}
		return []string{"오류를 낸다"}
	case "assign":
		if s.Name != "" && s.Value != "" {
			return []string{code(s.Name) + " 를 " + litPhrase(s.Value) + " 로 정한다", code(s.Name) + " 를 바꾼다"}
		}
		return []string{"값을 바꾼다"}
	case "return":
		if s.Value != "" {
			return []string{code(s.Value) + " 을 반환한다", "반환한다"}
		}
		return []string{"처리를 멈춘다"}
	case "calc":
		return []string{code(s.EffectText) + " 을 계산한다", "금액·값을 계산한다"}
	case EffectDeny:
		if s.Message != "" {
			return []string{"거절한다: " + quoted(s.Message), "거절한다"}
		}
		return []string{"거절한다"}
	case EffectAllow:
		return []string{"허용한다"}
	case "value":
		if s.Value != "" {
			return []string{litPhrase(s.Value) + " 을 쓴다"}
		}
	}
	return nil
}

// effectPhrasesEn is effectPhrases in English, variant for variant.
func effectPhrasesEn(s Signal) []string {
	switch s.Effect {
	case "throw":
		if s.Message != "" {
			return []string{"throws: " + quoted(s.Message), "throws an error"}
		}
		return []string{"throws an error"}
	case "assign":
		if s.Name != "" && s.Value != "" {
			return []string{"sets " + code(s.Name) + " to " + litPhrase(s.Value), "changes " + code(s.Name)}
		}
		return []string{"changes a value"}
	case "return":
		if s.Value != "" {
			return []string{"returns " + code(s.Value), "returns"}
		}
		return []string{"stops"}
	case "calc":
		return []string{"computes " + code(s.EffectText), "computes an amount or value"}
	case EffectDeny:
		if s.Message != "" {
			return []string{"denies: " + quoted(s.Message), "denies"}
		}
		return []string{"denies"}
	case EffectAllow:
		return []string{"allows"}
	case "value":
		if s.Value != "" {
			return []string{"uses " + litPhrase(s.Value)}
		}
	}
	return nil
}

// pickClaim returns the first variant whose literals are all in quote.
func pickClaim(s Signal, quote string, l outlang.Lang) (string, bool) {
	for _, v := range claimVariants(s, l) {
		if strings.Contains(v, "``") || strings.HasPrefix(v, " ") {
			continue
		}
		if evidence.Verify(v, quote).OK {
			return v, true
		}
	}
	return "", false
}

// candidateTitle is the card / list title of a candidate, its words in the
// output language (the review board reads both: review.PlainTitle).
func candidateTitle(s *Signal, l outlang.Lang) string {
	sum := ""
	switch s.Kind {
	case SigConstant:
		sum = s.Name + " = " + s.Value
	case SigCondition, SigPermission, SigDateTime:
		sum = s.Text
		if s.Effect != "" && s.Effect != "guard" {
			sum += " → " + effectWords(l)[s.Effect]
		}
		if s.Text == "" {
			sum = s.Name + " " + strings.Join(s.Literals, ", ")
		}
	case SigSchema:
		sum = s.Name + l.Pick(" validates ", " 검증 ") + s.Value
	case SigTransition:
		sum = s.Name + " → " + s.To
	case SigMessage:
		sum = "'" + s.Message + "'"
	case SigTest:
		sum = l.Pick("test '", "테스트 '") + s.Name + "'"
	}
	if s.Message != "" && s.Kind != SigMessage { // the message whole, the code cut first
		q := "'" // a message with an apostrophe (Team's) is quoted with "
		if strings.Contains(s.Message, "'") {
			q = `"`
		}
		sum = clip(collapse(sum), 50) + " " + q + clip(collapse(s.Message), 90) + q
	}
	head := shortSymbol(s.Symbol)
	if s.Note != "" {
		head = s.Note
	}
	if head != "" {
		sum = head + ": " + sum
	}
	return clip(collapse(sum), titleMax(s))
}

// titleMax: 90 runes, more when the title carries a message (kept whole up to 90).
func titleMax(s *Signal) int {
	if s.Message != "" && s.Kind != SigMessage {
		return 180
	}
	return 90
}

// effectWord / effectWordEn: the effect at the end of a condition title
// ("cond → 오류" / "cond → error"); review.effectText and review.effectEn
// read both sets back.
var (
	effectWord = map[string]string{"throw": "오류", "assign": "값 지정", "return": "반환", "calc": "계산", "value": "값 선택",
		EffectDeny: "거절", EffectAllow: "허용"}
	effectWordEn = map[string]string{"throw": "error", "assign": "set value", "return": "return", "calc": "compute", "value": "pick value",
		EffectDeny: "denied", EffectAllow: "allowed"}
)

func effectWords(l outlang.Lang) map[string]string {
	if l == outlang.KO {
		return effectWord
	}
	return effectWordEn
}
