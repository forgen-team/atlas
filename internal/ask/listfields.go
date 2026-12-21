package ask

import (
	"regexp"
	"strings"
)

// maxListFields caps the rows added under one list value.
const maxListFields = 20

// A list value's element fields, read from the code of the pack: the
// answer named the list (a "fields" row) but not what each element of it
// carries, though the code it was given shows that. The rows are added
// under the list (Sub) with the code they were read from (Ref) and no
// sentence (Claims empty): the screen says they come from the code.
//
// Where the code shows an element's fields, in this order:
//   - the element's type, when the list is declared with one
//     (`key: T[]`, `key: Array<T>`, `key: Type.Array(T)`) and T is defined
//     in the pack (`type T = {…}`, `interface T {…}`, `T = Type.Object({…})`);
//   - the fields taken from each element where the list is walked
//     (`of key) { const {…}`, `key.map(({…})`, `key.forEach(({…})`).
var (
	reElemIdent       = `[\p{L}_$][\p{L}\p{N}_$]*`
	reFieldLine   = regexp.MustCompile(`(?m)^\s*(?:readonly\s+)?(` + reElemIdent + `)\??\s*:\s*([^;\n,]*)`)
	reDestructure = regexp.MustCompile(`^\s*(` + reElemIdent + `)`)
	reComment     = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*`)
)

// listElemFields adds the element fields under each list row of a fields
// block that has no sub rows yet. items are the pack's items in order.
func listElemFields(h *Hero, items []Item) {
	if h == nil || h.Kind != HeroFields {
		return
	}
	named := map[string]bool{}
	for _, it := range h.Items {
		named[strings.ToLower(it.Key)] = true
	}
	var out []HeroItem
	for i, it := range h.Items {
		out = append(out, it)
		if it.Sub || it.Key == "" || (i+1 < len(h.Items) && h.Items[i+1].Sub) {
			continue
		}
		key := lastWord(it.Key)
		if key == "" {
			continue
		}
		fields, ref := elementFields(key, items)
		added := 0
		for _, f := range fields {
			if named[strings.ToLower(f.name)] || added == maxListFields {
				continue
			}
			added++
			out = append(out, HeroItem{Label: f.name, Key: f.name, Detail: f.typ, Sub: true, Ref: ref, Claims: []int{}})
		}
	}
	h.Items = out
}

// lastWord is the last identifier of a key ("body.수리견적" → 수리견적).
func lastWord(key string) string {
	words := keyWord.FindAllString(key, -1)
	if len(words) == 0 {
		return ""
	}
	return words[len(words)-1]
}

type elemField struct {
	name, typ string
}

// elementFields finds what each element of the list key carries, and the
// ref of the code that shows it.
func elementFields(key string, items []Item) ([]elemField, string) {
	q := regexp.QuoteMeta(key)
	typeOf := regexp.MustCompile(`(?:^|[^\p{L}\p{N}_$])` + q + `\??\s*:\s*(?:Array<\s*(` + reElemIdent + `)\s*>|(` + reElemIdent + `)\s*\[\]|(?:Type|t)\.Array\(\s*(` + reElemIdent + `))`)
	for _, it := range items {
		m := typeOf.FindStringSubmatch(it.Evidence.Quote)
		if m == nil {
			continue
		}
		name := firstNonEmpty(m[1], m[2], m[3])
		if fields, ref := typeFields(name, items); len(fields) > 0 {
			return fields, ref
		}
	}
	walked := []*regexp.Regexp{
		regexp.MustCompile(`\bof\s+` + q + `(?:\.(?:entries|values)\(\))?\s*\)\s*\{\s*const\s*\{([^}]*)\}`),
		regexp.MustCompile(`const\s*\{([^}]*)\}\s*of\s+` + q + `\b`),
		regexp.MustCompile(`const\s*\[\s*` + reElemIdent + `\s*,\s*\{([^}]*)\}\s*\]\s*of\s+` + q + `\.entries\(\)`),
		regexp.MustCompile(q + `\s*\.\s*(?:map|forEach|flatMap|filter)\(\s*(?:async\s*)?\(\s*\{([^}]*)\}`),
	}
	for _, it := range items {
		for _, re := range walked {
			if m := re.FindStringSubmatch(it.Evidence.Quote); m != nil {
				if fields := destructured(m[1]); len(fields) > 0 {
					return fields, it.Ref
				}
			}
		}
	}
	return nil, ""
}

// typeFields are the fields of the type name defined in the pack.
func typeFields(name string, items []Item) ([]elemField, string) {
	q := regexp.QuoteMeta(name)
	def := regexp.MustCompile(`(?:type\s+` + q + `\s*=\s*\{|interface\s+` + q + `(?:\s+extends\s+[^{]+)?\s*\{|\b` + q + `\s*=\s*(?:Type|t)\.Object\(\s*\{)`)
	for _, it := range items {
		code := it.Evidence.Quote
		loc := def.FindStringIndex(code)
		if loc == nil {
			continue
		}
		body := reComment.ReplaceAllString(braceBody(code[loc[1]:]), "")
		var fields []elemField
		seen := map[string]bool{}
		for _, m := range reFieldLine.FindAllStringSubmatch(topLevel(body), -1) {
			if seen[m[1]] {
				continue
			}
			seen[m[1]] = true
			fields = append(fields, elemField{name: m[1], typ: strings.TrimSpace(strings.TrimRight(m[2], ",;"))})
		}
		if len(fields) > 0 {
			return fields, it.Ref
		}
	}
	return nil, ""
}

// braceBody is the text up to the brace that closes an opened one (or all of it).
func braceBody(s string) string {
	depth := 1
	for i, r := range s {
		switch r {
		case '{', '(', '[':
			depth++
		case '}', ')', ']':
			depth--
			if depth == 0 {
				return s[:i]
			}
		}
	}
	return s
}

// topLevel drops what nested braces hold, so only the body's own fields are read.
func topLevel(s string) string {
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '{', '(', '[':
			if depth == 0 {
				b.WriteRune(r)
			}
			depth++
			continue
		case '}', ')', ']':
			if depth > 0 {
				depth--
			}
			if depth == 0 {
				b.WriteRune(r)
			}
			continue
		}
		if depth == 0 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// destructured are the names of a destructuring pattern's fields
// ("id, 견적명: 입력견적명, 단가 = 0, ...rest" → id, 견적명, 단가).
func destructured(s string) []elemField {
	var out []elemField
	seen := map[string]bool{}
	for _, part := range strings.Split(reComment.ReplaceAllString(s, ""), ",") {
		p := strings.TrimSpace(part)
		if strings.HasPrefix(p, "...") {
			continue
		}
		m := reDestructure.FindStringSubmatch(p)
		if m == nil || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		out = append(out, elemField{name: m[1]})
	}
	return out
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
