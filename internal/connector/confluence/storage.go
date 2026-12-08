package confluence

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// xnode is one element (name "") or text node of Confluence storage format.
// Element names keep their prefix: "p", "ac:structured-macro", "ri:page".
type xnode struct {
	name  string
	attrs map[string]string
	kids  []*xnode
	text  string
}

func (n *xnode) attr(k string) string { return n.attrs[k] }

// find returns the first descendant element called name.
func (n *xnode) find(name string) *xnode {
	for _, k := range n.kids {
		if k.name == name {
			return k
		}
		if f := k.find(name); f != nil {
			return f
		}
	}
	return nil
}

// parameter returns the value of <ac:parameter ac:name="key"> below n.
func (n *xnode) parameter(key string) string {
	for _, k := range n.kids {
		if k.name == "ac:parameter" && k.attr("ac:name") == key {
			return strings.TrimSpace(k.rawText())
		}
	}
	return ""
}

func (n *xnode) rawText() string {
	if n.name == "" {
		return n.text
	}
	var b strings.Builder
	for _, k := range n.kids {
		b.WriteString(k.rawText())
	}
	return b.String()
}

// parseStorage parses a storage-format fragment. It is XHTML with ac:/ri:
// prefixes that are never declared, so the decoder runs non-strict.
func parseStorage(src string) (*xnode, error) {
	d := xml.NewDecoder(strings.NewReader("<root>" + src + "</root>"))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	root := &xnode{name: "root"}
	stack := []*xnode{root}
	for {
		tok, err := d.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return root, nil
			}
			return nil, fmt.Errorf("confluence: storage format: %w", err)
		}
		top := stack[len(stack)-1]
		switch t := tok.(type) {
		case xml.StartElement:
			n := &xnode{name: qname(t.Name), attrs: map[string]string{}}
			for _, a := range t.Attr {
				n.attrs[qname(a.Name)] = a.Value
			}
			top.kids = append(top.kids, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			top.kids = append(top.kids, &xnode{text: string(t)})
		}
	}
}

func qname(n xml.Name) string {
	if n.Space != "" {
		return n.Space + ":" + n.Local
	}
	return n.Local
}

// StorageToMarkdown converts a storage-format page body to markdown:
// headings as #, lists, simple tables, links; macros are dropped except that
// code/noformat macros stay fenced and rich-text macro bodies (info, panel,
// expand …) keep their content.
func StorageToMarkdown(src string) (string, error) {
	root, err := parseStorage(src)
	if err != nil {
		return "", err
	}
	out := strings.TrimSpace(collapseBlank(blocks(root.kids, "")))
	return out, nil
}

func collapseBlank(s string) string {
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return s
}

// blocks renders sequential children; loose inline runs between blocks become
// paragraphs.
func blocks(kids []*xnode, prefix string) string {
	var b strings.Builder
	var run []*xnode
	flush := func() {
		if s := strings.TrimSpace(inlines(run)); s != "" {
			b.WriteString(indent(s, prefix) + "\n\n")
		}
		run = nil
	}
	for _, k := range kids {
		if k.name == "" || isInlineElem(k) {
			run = append(run, k)
			continue
		}
		flush()
		b.WriteString(block(k, prefix))
	}
	flush()
	return b.String()
}

func isInlineElem(n *xnode) bool {
	switch n.name {
	case "a", "strong", "b", "em", "i", "u", "s", "del", "code", "span", "br", "sub", "sup", "time", "small",
		"ac:link", "ac:image", "ac:emoticon", "ac:inline-comment-marker", "ri:user":
		return true
	case "ac:structured-macro", "ac:macro":
		// A macro without a body (status, jira, toc …) sits inside the line.
		return n.find("ac:plain-text-body") == nil && n.find("ac:rich-text-body") == nil
	}
	return false
}

func block(n *xnode, prefix string) string {
	switch n.name {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return prefix + strings.Repeat("#", int(n.name[1]-'0')) + " " + oneLine(inlines(n.kids)) + "\n\n"
	case "p", "div":
		return blocks(n.kids, prefix)
	case "ul", "ol":
		return list(n, prefix) + "\n"
	case "table":
		return table(n, prefix) + "\n"
	case "pre":
		return fence("", n.rawText(), prefix)
	case "blockquote":
		return blocks(n.kids, prefix+"> ")
	case "hr":
		return prefix + "---\n\n"
	case "ac:structured-macro", "ac:macro":
		return macro(n, prefix)
	case "ac:task-list":
		return taskList(n, prefix) + "\n"
	case "ac:layout", "ac:layout-section", "ac:layout-cell", "tbody", "thead", "ac:rich-text-body":
		return blocks(n.kids, prefix)
	}
	return blocks(n.kids, prefix)
}

func fence(lang, code, prefix string) string {
	return indent("```"+lang+"\n"+strings.Trim(code, "\n")+"\n```", prefix) + "\n\n"
}

// macro keeps code/noformat blocks and rich-text bodies; everything else
// (toc, children, jira, status, …) is removed.
func macro(n *xnode, prefix string) string {
	name := n.attr("ac:name")
	if body := n.find("ac:plain-text-body"); body != nil {
		if name == "code" || name == "noformat" {
			return fence(n.parameter("language"), body.rawText(), prefix)
		}
		return ""
	}
	if body := n.find("ac:rich-text-body"); body != nil {
		return blocks(body.kids, prefix)
	}
	return ""
}

// tightList matches a blank line in front of a nested list marker.
var tightList = regexp.MustCompile(`\n\n( *)(-|\d+\.) `)

func list(n *xnode, prefix string) string {
	var b strings.Builder
	i := 0
	for _, li := range n.kids {
		if li.name != "li" {
			continue
		}
		i++
		marker := "- "
		if n.name == "ol" {
			marker = fmt.Sprintf("%d. ", i)
		}
		pad := strings.Repeat(" ", len(marker))
		body := strings.TrimSpace(blocks(li.kids, pad))
		body = strings.TrimPrefix(tightList.ReplaceAllString(body, "\n$1$2 "), pad)
		b.WriteString(prefix + marker + indentTail(body, prefix) + "\n")
	}
	return b.String()
}

// indentTail prefixes every line after the first (the first follows a marker
// that already carries the prefix).
func indentTail(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i := 1; i < len(lines); i++ {
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}

func taskList(n *xnode, prefix string) string {
	var b strings.Builder
	for _, t := range n.kids {
		if t.name != "ac:task" {
			continue
		}
		mark := "- [ ] "
		if s := t.find("ac:task-status"); s != nil && strings.TrimSpace(s.rawText()) == "complete" {
			mark = "- [x] "
		}
		body := ""
		if tb := t.find("ac:task-body"); tb != nil {
			body = oneLine(inlines(tb.kids))
		}
		b.WriteString(prefix + mark + body + "\n")
	}
	return b.String()
}

// table renders rows as pipe lines; the first row is the header. Cell content
// is flattened to one line (nested blocks are joined by spaces).
func table(n *xnode, prefix string) string {
	var rows []*xnode
	collectRows(n, &rows)
	var b strings.Builder
	for r, row := range rows {
		var cells []string
		for _, c := range row.kids {
			if c.name == "td" || c.name == "th" {
				cells = append(cells, strings.ReplaceAll(oneLine(blocks(c.kids, "")), "|", `\|`))
			}
		}
		b.WriteString(prefix + "| " + strings.Join(cells, " | ") + " |\n")
		if r == 0 {
			b.WriteString(prefix + "|" + strings.Repeat(" --- |", len(cells)) + "\n")
		}
	}
	return b.String()
}

func collectRows(n *xnode, rows *[]*xnode) {
	for _, k := range n.kids {
		switch k.name {
		case "tr":
			*rows = append(*rows, k)
		case "tbody", "thead", "colgroup":
			collectRows(k, rows)
		}
	}
}

// inlines renders inline content; whitespace runs collapse to one space.
func inlines(kids []*xnode) string {
	var b strings.Builder
	for _, k := range kids {
		b.WriteString(inline(k))
	}
	return b.String()
}

func inline(n *xnode) string {
	switch n.name {
	case "":
		return squash(n.text)
	case "br":
		return "\n"
	case "strong", "b":
		return wrap("**", inlines(n.kids))
	case "em", "i":
		return wrap("*", inlines(n.kids))
	case "code":
		return wrap("`", n.rawText())
	case "s", "del":
		return wrap("~~", inlines(n.kids))
	case "a":
		text := strings.TrimSpace(inlines(n.kids))
		if href := n.attr("href"); href != "" && text != "" {
			return "[" + text + "](" + href + ")"
		}
		return text
	case "time":
		return n.attr("datetime")
	case "ac:link":
		return linkText(n)
	case "ac:image":
		return imageText(n)
	case "ri:user":
		return "@사용자"
	case "ac:structured-macro", "ac:macro":
		return strings.TrimSpace(macro(n, ""))
	case "ac:emoticon":
		return n.attr("ac:emoji-fallback")
	}
	return inlines(n.kids)
}

func linkText(n *xnode) string {
	for _, name := range []string{"ac:link-body", "ac:plain-text-link-body"} {
		if b := n.find(name); b != nil {
			if t := strings.TrimSpace(b.rawText()); t != "" {
				return t
			}
		}
	}
	if p := n.find("ri:page"); p != nil && p.attr("ri:content-title") != "" {
		return p.attr("ri:content-title")
	}
	if u := n.find("ri:user"); u != nil {
		return "@사용자"
	}
	if a := n.find("ri:attachment"); a != nil {
		return a.attr("ri:filename")
	}
	return ""
}

func imageText(n *xnode) string {
	if a := n.find("ri:attachment"); a != nil && a.attr("ri:filename") != "" {
		return "[이미지: " + a.attr("ri:filename") + "]"
	}
	return "[이미지]"
}

// wrap puts a markdown mark around s, keeping surrounding spaces outside it.
func wrap(mark, s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return s
	}
	lead := s[:len(s)-len(strings.TrimLeft(s, " \t\n"))]
	trail := s[len(strings.TrimRight(s, " \t\n")):]
	return lead + mark + t + mark + trail
}

// squash collapses runs of whitespace (HTML semantics) but keeps the single
// space at either end so neighbouring inline elements stay apart.
func squash(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == ' ' || r == '\n' || r == '\t' || r == '\r' || r == '\u00a0' {
			if !space {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func indent(s, prefix string) string {
	if prefix == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}
