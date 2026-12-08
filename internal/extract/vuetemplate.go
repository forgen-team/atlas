package extract

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/forgen-team/atlas/internal/parse"
)

// tagUse is one component tag used in a Vue <template> (first use per name).
type tagUse struct {
	name string
	line int
}

var (
	templateTag  = regexp.MustCompile(`<([A-Za-z][A-Za-z0-9_.-]*)`)
	dynamicIsRe  = regexp.MustCompile(`(?:^|\s)(?::|v-bind:)is\s*=\s*["']([^"']*)["']`)
	tagNameStart = []byte("<template")
)

// templateTags returns the component tags (PascalCase or kebab-case) used
// in the SFC's top-level <template>, plus <component :is="…"> uses as
// unseen. Plain lowercase HTML elements are skipped.
func templateTags(src []byte) ([]tagUse, []unseenFact) {
	start, end := templateBody(src)
	if start < 0 {
		return nil, nil
	}
	body := src[start:end]
	baseLine := bytes.Count(src[:start], []byte("\n")) + 1
	var tags []tagUse
	var unseen []unseenFact
	seen := map[string]bool{}
	for _, m := range templateTag.FindAllSubmatchIndex(body, -1) {
		if inComment(body, m[0]) {
			continue
		}
		name := string(body[m[2]:m[3]])
		line := baseLine + bytes.Count(body[:m[0]], []byte("\n"))
		if name == "component" {
			if is := dynamicIsRe.FindSubmatch(openTag(body, m[1])); is != nil {
				unseen = append(unseen, unseenFact{line: line, kind: UnseenDynamicComponent, note: clip(string(is[1]), 80)})
			}
			continue
		}
		if !isComponentTag(name) || seen[name] {
			continue
		}
		seen[name] = true
		tags = append(tags, tagUse{name: name, line: line})
	}
	return tags, unseen
}

// templateBody finds the body of the first top-level <template> outside the
// <script> blocks (nested <template #slot> tags are counted for depth).
func templateBody(src []byte) (int, int) {
	scripts := parse.VueScripts(src)
	inScript := func(i int) bool {
		for _, b := range scripts {
			if i >= int(b.ByteOffset) && i < int(b.ByteOffset)+len(b.Src) {
				return true
			}
		}
		return false
	}
	for i := 0; i < len(src); {
		j := bytes.Index(src[i:], tagNameStart)
		if j < 0 {
			return -1, -1
		}
		j += i
		if inScript(j) || inComment(src, j) || !tagBoundary(src, j+len(tagNameStart)) {
			i = j + 1
			continue
		}
		open := bytes.IndexByte(src[j:], '>')
		if open < 0 {
			return -1, -1
		}
		return j + open + 1, closingTemplate(src, j+open+1)
	}
	return -1, -1
}

func tagBoundary(src []byte, i int) bool {
	if i >= len(src) {
		return true
	}
	switch src[i] {
	case ' ', '\t', '\n', '\r', '>', '/':
		return true
	}
	return false
}

// closingTemplate returns the index of the </template> closing a body that starts at i.
func closingTemplate(src []byte, i int) int {
	depth := 1
	for k := i; k < len(src); k++ {
		if src[k] != '<' {
			continue
		}
		switch {
		case bytes.HasPrefix(src[k:], []byte("</template")) && tagBoundary(src, k+len("</template")):
			if depth--; depth == 0 {
				return k
			}
		case bytes.HasPrefix(src[k:], tagNameStart) && tagBoundary(src, k+len(tagNameStart)):
			depth++
		}
	}
	return len(src)
}

// inComment reports whether offset i lies inside an HTML comment.
func inComment(b []byte, i int) bool {
	open := bytes.LastIndex(b[:i], []byte("<!--"))
	if open < 0 {
		return false
	}
	return bytes.LastIndex(b[:i], []byte("-->")) < open
}

// openTag returns the attribute text of the tag whose name ends at i.
func openTag(b []byte, i int) []byte {
	if j := bytes.IndexByte(b[i:], '>'); j >= 0 {
		return b[i : i+j]
	}
	return b[i:]
}

// isComponentTag: PascalCase (<UserCard>, <Foo.Bar>) or kebab-case (<user-card>).
func isComponentTag(name string) bool {
	return name[0] >= 'A' && name[0] <= 'Z' || strings.Contains(name, "-")
}

// componentKey normalizes component names the way Vue matches them:
// "user-card", "UserCard" and "userCard" are the same component.
func componentKey(name string) string {
	return strings.ToLower(strings.ReplaceAll(name, "-", ""))
}

var (
	vueEventRe = regexp.MustCompile(`(?:^|\s)(?:@|v-on:)(click|submit)(?:\.[\w-]+)*\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	vueLabelRe = regexp.MustCompile(`(?:^|\s)(aria-label|label|title)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	markupRe   = regexp.MustCompile(`<[^>]*>|\{\{[\s\S]*?\}\}`)
)

// templateUI returns the screen actions (@click / v-on:click / @submit with
// the button text) and the first <h1> / <title> heading of the SFC's
// top-level <template>. Actions come back unbound (sym -1): analyzeVue binds
// them to the script's functions by name.
func templateUI(src []byte) ([]uiAction, []uiLabel) {
	start, end := templateBody(src)
	if start < 0 {
		return nil, nil
	}
	body := src[start:end]
	baseLine := bytes.Count(src[:start], []byte("\n")) + 1
	var acts []uiAction
	var heads []uiLabel
	for _, m := range templateTag.FindAllSubmatchIndex(body, -1) {
		if inComment(body, m[0]) {
			continue
		}
		name := string(body[m[2]:m[3]])
		close, selfClosing := tagEnd(body, m[1])
		attrs := body[m[1]:close]
		line := baseLine + bytes.Count(body[:m[0]], []byte("\n"))
		inner := ""
		if !selfClosing {
			inner = elementText(body, close+1, name)
		}
		if (name == "h1" || name == "title") && len(heads) == 0 && nameLike(inner) {
			heads = append(heads, uiLabel{kind: LabelHeading, label: inner, line: line})
		}
		for _, ev := range vueEventRe.FindAllSubmatch(attrs, -1) {
			expr := string(ev[2]) + string(ev[3])
			label := inner
			if !nameLike(label) {
				label = attrLabel(attrs)
			}
			acts = append(acts, uiAction{event: string(ev[1]), handler: handlerName(expr), label: label, line: line, sym: -1})
		}
	}
	return acts, heads
}

// tagEnd is the index of the '>' closing the open tag whose attributes start
// at i (quoted values may hold '>'), and whether the tag closes itself.
func tagEnd(b []byte, i int) (int, bool) {
	var quote byte
	for k := i; k < len(b); k++ {
		c := b[k]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return k, k > i && b[k-1] == '/'
		}
	}
	return len(b), false
}

// elementText is the first run of plain text in the element named name
// whose content starts at i (between nested tags and {{ … }}: of
// <span v-if>삭제</span><span v-else>추가</span> it keeps 삭제, of a button
// with helper text below its label the label), spaces collapsed, clipped.
func elementText(b []byte, i int, name string) string {
	if i >= len(b) {
		return ""
	}
	open, closing := []byte("<"+name), []byte("</"+name)
	depth := 1
	for k := i; k < len(b); k++ {
		if b[k] != '<' {
			continue
		}
		switch {
		case bytes.HasPrefix(b[k:], closing) && tagBoundary(b, k+len(closing)):
			if depth--; depth == 0 {
				return firstText(markupRe.Split(string(b[i:k]), -1))
			}
		case bytes.HasPrefix(b[k:], open) && tagBoundary(b, k+len(open)):
			depth++
		}
	}
	return ""
}

func firstText(parts []string) string {
	for _, p := range parts {
		if s := cleanLabel(p); s != "" {
			return s
		}
	}
	return ""
}

// attrLabel is a static aria-label / label / title attribute in people's words.
func attrLabel(attrs []byte) string {
	found := map[string]string{}
	for _, m := range vueLabelRe.FindAllSubmatch(attrs, -1) {
		found[string(m[1])] = string(m[2]) + string(m[3])
	}
	for _, k := range []string{"aria-label", "label", "title"} {
		if s := cleanLabel(found[k]); nameLike(s) {
			return s
		}
	}
	return ""
}

// bindActions binds unbound template actions to the SFC's functions by name.
func bindActions(f *facts) {
	for i := range f.actions {
		a := &f.actions[i]
		if a.sym >= 0 || a.handler == "" || strings.Contains(a.handler, ".") {
			continue
		}
		for k, s := range f.symbols {
			if s.name == a.handler && (s.kind == "function" || s.kind == "method") {
				a.sym, a.bound = int32(k), BoundName
				break
			}
		}
	}
}
