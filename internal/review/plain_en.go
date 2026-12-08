package review

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/i18n"
)

// plainTitleEn is PlainTitle in English, in the same order: the code comment
// the rule came with → the message the code shows (kept in its language) →
// the condition put into words → the schema rule → the permission → the
// original title. Deterministic, no LLM.
func plainTitleEn(title string) string {
	head, rest := splitHead(title)
	msg := messageOf(rest)
	switch {
	case head != "" && (isNote(head) || isNoteEn(head)):
		if msg != "" && !strings.HasSuffix(head, "…") && commonPrefix(head, msg) < 6 {
			return clipText(head+" — "+msg, plainTitleMax)
		}
		return clipText(head, plainTitleMax)
	case msg != "":
		return clipText(msg, plainTitleMax)
	}
	if s, ok := plainRuleEn(rest); ok {
		return capFirst(clipText(predicateHeadEn(head)+s, plainTitleMax))
	}
	if s, ok := plainSchemaEn(rest); ok {
		return capFirst(clipText(s, plainTitleMax))
	}
	if m := rePermTitle.FindStringSubmatch(rest); m != nil {
		return clipText(i18n.T("review.plain.perm", m[1]), plainTitleMax)
	}
	return title
}

// isNoteEn: an English head that is a sentence (a code comment), not a symbol name.
func isNoteEn(head string) bool {
	return len(strings.Fields(head)) >= 3 && !reOperators.MatchString(head) && !LooksLikeCode(head)
}

// predicateHeadEn: "Update website permission: " for a rule inside
// canUpdateWebsite when the Korean title would name it too, "" otherwise.
func predicateHeadEn(head string) string {
	if !reCanName.MatchString(head) {
		return ""
	}
	if w := callWords(head); w == head || !hasHangul(w) {
		return ""
	}
	parts := reWords.FindAllString(head, -1)[1:]
	for i, p := range parts {
		parts[i] = strings.ToLower(p)
	}
	return strings.Join(parts, " ") + " permission: "
}

// effectEn: candidateTitle's effect word (policy effectWord / effectWordEn) as the start of "<effect> when <condition>".
var effectEn = map[string]string{"반환": "stops here", "오류": "error", "값 지정": "sets a value", "계산": "computes a value",
	"값 선택": "picks a value", "거절": "refused", "허용": "allowed",
	"return": "stops here", "error": "error", "set value": "sets a value", "compute": "computes a value",
	"pick value": "picks a value", "denied": "refused", "allowed": "allowed"}

// plainRuleEn puts "cond → effect", "NAME = value" or "name → to" into English.
func plainRuleEn(rest string) (string, bool) {
	if cond, effect, ok := strings.Cut(rest, " → "); ok {
		effect, _, _ = strings.Cut(effect, " '")
		words, ok := effectEn[strings.TrimSpace(effect)]
		if !ok {
			name, ok1 := operandEn(strings.TrimSpace(cond))
			to, ok2 := operandEn(strings.TrimSpace(effect))
			if ok1 && ok2 {
				return name + " changes to " + to, true
			}
			return "", false
		}
		c, ok := conditionEn(cond)
		if !ok {
			return "", false
		}
		return words + " when " + c, true
	}
	if name, value, ok := strings.Cut(rest, " = "); ok {
		n, ok1 := operandEn(strings.TrimSpace(name))
		v, ok2 := operandEn(strings.TrimSpace(value))
		if ok1 && ok2 {
			return n + " is " + v, true
		}
	}
	return "", false
}

// conditionEn: "a && (b || !c)" → "A and B or C is not set".
func conditionEn(cond string) (string, bool) {
	clauses, ops := splitTop(strings.TrimSpace(cond))
	if len(clauses) > 4 {
		return "", false
	}
	var b strings.Builder
	for i, cl := range clauses {
		s, ok := atomEn(cl)
		if !ok {
			return "", false
		}
		b.WriteString(s)
		if i < len(ops) {
			if ops[i] == "&&" {
				b.WriteString(" and ")
			} else {
				b.WriteString(" or ")
			}
		}
	}
	return b.String(), true
}

var compareEn = []struct{ op, text string }{
	{"!==", "%s is not %s"}, {"!=", "%s is not %s"}, {"===", "%s is %s"}, {"==", "%s is %s"},
	{"<=", "%s is at most %s"}, {">=", "%s is at least %s"}, {"<", "%s is less than %s"}, {">", "%s is more than %s"},
}

func atomEn(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if inner, ok := unwrapParens(s); ok {
		return conditionEn(inner)
	}
	for _, cw := range compareEn {
		a, b, ok := strings.Cut(s, " "+cw.op+" ")
		if !ok {
			continue
		}
		left, ok1 := operandEn(a)
		if r := strings.TrimSpace(b); r == "null" || r == "undefined" {
			if !ok1 {
				return "", false
			}
			if strings.HasPrefix(cw.op, "!") {
				return left + " is set", true
			}
			return left + " is not set", true
		}
		right, ok2 := operandEn(b)
		if !ok1 || !ok2 {
			return "", false
		}
		return strings.Replace(strings.Replace(cw.text, "%s", left, 1), "%s", right, 1), true
	}
	if m := reIncludes.FindStringSubmatch(s); m != nil { // roles.includes(Roles.ADMIN) → ADMIN is in roles
		list, ok1 := operandEn(m[2])
		item, ok2 := operandEn(enumMember(m[3]))
		if ok1 && ok2 {
			if m[1] == "!" {
				return item + " is not in " + list, true
			}
			return item + " is in " + list, true
		}
	}
	if strings.HasPrefix(s, "!") && !strings.HasPrefix(s, "!=") {
		return flagEn(strings.TrimPrefix(s, "!"), true)
	}
	return flagEn(s, false)
}

// flagWordsEn: last names that read as a state (product.active → "product is active").
var flagWordsEn = map[string]bool{"active": true, "enabled": true, "disabled": true, "valid": true, "invalid": true,
	"expired": true, "deleted": true, "locked": true, "verified": true, "allowed": true, "required": true,
	"public": true, "private": true, "visible": true, "hidden": true, "empty": true, "blocked": true, "paid": true}

// flagEn: a bare operand as a yes/no — "user is admin", "has access",
// "can update website", "parent id is set" — or its negation.
func flagEn(s string, neg bool) (string, bool) {
	s = strings.TrimSpace(s)
	if inner, ok := unwrapParens(s); ok {
		s = strings.TrimSpace(inner)
	}
	s = strings.ReplaceAll(strings.TrimSpace(strings.TrimPrefix(s, "await ")), "?.", ".")
	if m := reCallOperand.FindStringSubmatch(s); m != nil && rePredicateCall.MatchString(lastSegment(m[1])) {
		parts := lowerWords(lastSegment(m[1]))
		verb, words := parts[0], strings.Join(parts[1:], " ")
		switch {
		case verb == "can" && neg:
			return "cannot " + words, true
		case verb == "can":
			return "can " + words, true
		case verb == "has" && neg:
			return "has no " + words, true
		case verb == "has":
			return "has " + words, true
		case neg:
			return "not " + words, true
		}
		return words, true
	}
	segs := strings.Split(s, ".")
	last := segs[len(segs)-1]
	parts := lowerWords(last)
	prefix := ""
	if len(parts) > 1 && (parts[0] == "is" || parts[0] == "has") {
		prefix = parts[0]
	}
	if prefix == "" && !(len(parts) == 1 && flagWordsEn[parts[0]]) || !reIdent.MatchString(last) {
		o, ok := operandEn(s)
		if neg {
			return o + " is not set", ok
		}
		return o + " is set", ok
	}
	word := strings.Join(parts, " ")
	if prefix != "" {
		word = strings.Join(parts[1:], " ")
	}
	holder := ""
	if len(segs) > 1 {
		h, ok := operandEn(strings.Join(segs[:len(segs)-1], "."))
		if !ok {
			return "", false
		}
		if !allDropped(segs[:len(segs)-1]) {
			holder = h + " "
		}
	}
	switch {
	case prefix == "has" && neg:
		return holder + "has no " + word, true
	case prefix == "has":
		return holder + "has " + word, true
	case holder == "" && neg:
		return "not " + word, true
	case holder == "":
		return word, true
	case neg:
		return holder + "is not " + word, true
	}
	return holder + "is " + word, true
}

func allDropped(segs []string) bool {
	for _, s := range segs {
		if !dropSegment[s] {
			return false
		}
	}
	return true
}

// operandEn: a literal, a number, a dotted name or a call in English words ("" / false when it is an expression).
func operandEn(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if inner, ok := unwrapParens(s); ok {
		return operandEn(inner)
	}
	s = strings.ReplaceAll(strings.TrimSpace(strings.TrimPrefix(s, "await ")), "?.", ".")
	if m := reCallOperand.FindStringSubmatch(s); m != nil && rePredicateCall.MatchString(lastSegment(m[1])) {
		return strings.Join(lowerWords(lastSegment(m[1])), " "), true
	}
	switch {
	case s == "":
		return "", false
	case reNumber.MatchString(s), s == "true", s == "false":
		return s, true
	case len(s) >= 2 && (s[0] == '\'' || s[0] == '"') && s[len(s)-1] == s[0]:
		return "'" + s[1:len(s)-1] + "'", true
	}
	segs := strings.Split(s, ".")
	var words []string
	count := false
	for i, seg := range segs {
		if !reIdent.MatchString(seg) {
			return "", false
		}
		if i == len(segs)-1 && i > 0 && (seg == "length" || seg == "size") {
			count = true
			continue
		}
		if dropSegment[seg] && len(segs) > 1 {
			continue
		}
		words = append(words, segmentWordsEn(seg))
	}
	if len(words) == 0 {
		words = []string{segmentWordsEn(segs[len(segs)-1])}
	}
	out := strings.Join(words, " ")
	if count {
		out = "number of " + out
	}
	return out, true
}

// segmentWordsEn: a name in words — memoPinLimit → "memo pin limit",
// LIMIT_TIME → "limit time", isAdmin → "admin", ADMIN → "admin" (a known
// word); another upper-case word and Korean stay as they are.
func segmentWordsEn(seg string) string {
	if hasHangul(seg) {
		return seg
	}
	if !strings.ContainsAny(seg, "_abcdefghijklmnopqrstuvwxyz") { // ADMIN → admin (a known word), else as is
		if _, known := wordKo[strings.ToLower(seg)]; known {
			return strings.ToLower(seg)
		}
		return seg
	}
	parts := lowerWords(seg)
	if len(parts) > 1 && (parts[0] == "is" || parts[0] == "has" || parts[0] == "get") {
		parts = parts[1:]
	}
	if len(parts) == 0 {
		return seg
	}
	return strings.Join(parts, " ")
}

func lowerWords(name string) []string {
	parts := reWords.FindAllString(name, -1)
	for i, p := range parts {
		parts[i] = strings.ToLower(p)
	}
	if len(parts) == 0 {
		return []string{name}
	}
	return parts
}

// plainSchemaEn puts "username 검증 MinLength(4)" / "password 검증
// MinLength(6).MaxLength(16)" into words: "Username: at least 4 characters",
// "Password: 6–16 characters".
func plainSchemaEn(rest string) (string, bool) {
	m := reSchemaRule.FindStringSubmatch(rest)
	if m == nil {
		return "", false
	}
	field, ok := operandEn(m[1])
	if !ok {
		return "", false
	}
	args := map[string]string{}
	var names []string
	for _, c := range reConstraint.FindAllStringSubmatch(m[2], -1) {
		arg, _, _ := strings.Cut(c[2], ", {")
		args[c[1]] = strings.TrimSpace(arg)
		names = append(names, c[1])
	}
	var parts []string
	for _, n := range names {
		if lo, hi := args["MinLength"], args["MaxLength"]; lo != "" && hi != "" && (n == "MinLength" || n == "MaxLength") {
			if n == "MinLength" {
				parts = append(parts, lo+"–"+hi+" characters")
			}
			continue
		}
		if w := constraintWordsEn(n, args[n]); w != "" {
			parts = append(parts, w)
		}
	}
	if len(parts) == 0 {
		return "", false
	}
	return field + ": " + strings.Join(parts, ", "), true
}

func constraintWordsEn(name, arg string) string {
	first, second, two := strings.Cut(arg, ",")
	first, second = strings.TrimSpace(first), strings.TrimSpace(second)
	switch name {
	case "MinLength":
		return "at least " + first + " characters"
	case "MaxLength":
		return "at most " + first + " characters"
	case "Length":
		if two {
			return first + "–" + second + " characters"
		}
		return first + " characters"
	case "min", "gte", "Min":
		return "at least " + first
	case "max", "lte", "Max":
		return "at most " + first
	case "length":
		return first + " characters"
	case "IsIn", "enum", "oneOf", "IsEnum", "nativeEnum":
		return "one of " + strings.Trim(arg, "[]")
	case "email", "IsEmail":
		return "email format"
	case "regex", "Matches", "matches", "pattern":
		return "checked against a pattern"
	case "positive", "IsPositive":
		return "positive"
	case "nonnegative":
		return "0 or more"
	case "nonempty":
		return "not empty"
	}
	return ""
}

// capFirst capitalizes a sentence that starts with a plain English word
// (one of the dictionary or the rule words), not with a code name ("qq", "uid").
func capFirst(s string) string {
	word, _, _ := strings.Cut(s, " ")
	word = strings.TrimRight(word, ":")
	if _, known := wordKo[word]; !known && !leadWords[word] {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

var leadWords = map[string]bool{"stops": true, "error": true, "sets": true, "computes": true, "picks": true,
	"refused": true, "allowed": true, "number": true, "not": true, "cannot": true}
