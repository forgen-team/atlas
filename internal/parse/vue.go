package parse

import (
	"bytes"
	"regexp"
)

// Block is the body of one top-level <script> of a Vue SFC. Src is a
// sub-slice of the SFC; add ByteOffset to Tree byte offsets and LineOffset to
// Tree rows to get positions in the original file.
type Block struct {
	Lang       Lang // lang="ts" → TS, anything else (js, tsx, jsx, none) → TSX
	Setup      bool // <script setup>
	Src        []byte
	LineOffset uint32
	ByteOffset uint32
}

var (
	vueLangAttr  = regexp.MustCompile(`(?i)(?:^|\s)lang\s*=\s*["']?([a-z]+)`)
	vueSetupAttr = regexp.MustCompile(`(?i)(?:^|\s)setup(?:\s|=|/|$)`)
	vueTagName   = regexp.MustCompile(`^<([A-Za-z][A-Za-z0-9-]*)`)
)

// VueScripts returns the <script> and <script setup> blocks of a Vue SFC in
// source order. <template>, <style> and custom blocks are skipped.
func VueScripts(src []byte) []Block {
	var out []Block
	for i := 0; i < len(src); {
		j := bytes.IndexByte(src[i:], '<')
		if j < 0 {
			break
		}
		j += i
		if bytes.HasPrefix(src[j:], []byte("<!--")) {
			i = skipComment(src, j)
			continue
		}
		m := vueTagName.FindSubmatch(src[j:])
		if m == nil {
			i = j + 1
			continue
		}
		name := string(bytes.ToLower(m[1]))
		tagEnd := openTagEnd(src, j+len(m[0]))
		attrs := src[j+len(m[0]) : tagEnd]
		if tagEnd < len(src) && bytes.HasSuffix(bytes.TrimSpace(attrs), []byte("/")) {
			i = tagEnd + 1
			continue
		}
		body := min(tagEnd+1, len(src))
		var bodyEnd int
		bodyEnd, i = closeTag(src, body, name)
		if name == "script" {
			out = append(out, scriptBlock(src, attrs, body, bodyEnd))
		}
	}
	return out
}

func scriptBlock(src, attrs []byte, body, bodyEnd int) Block {
	b := Block{Lang: TSX, Setup: vueSetupAttr.Match(attrs), Src: src[body:bodyEnd],
		ByteOffset: uint32(body), LineOffset: uint32(bytes.Count(src[:body], []byte("\n")))}
	if m := vueLangAttr.FindSubmatch(attrs); m != nil && string(bytes.ToLower(m[1])) == "ts" {
		b.Lang = TS
	}
	return b
}

func skipComment(src []byte, j int) int {
	k := bytes.Index(src[j+4:], []byte("-->"))
	if k < 0 {
		return len(src)
	}
	return j + 4 + k + 3
}

// openTagEnd returns the index of the '>' closing the tag opened before i, honoring quotes.
func openTagEnd(src []byte, i int) int {
	var quote byte
	for ; i < len(src); i++ {
		c := src[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i
		}
	}
	return len(src)
}

// closeTag finds the end of a block body starting at body. It returns the
// body end and the index after the closing tag. <template> nests; other
// blocks end at the first matching close tag. A missing close tag ends at EOF.
func closeTag(src []byte, body int, name string) (bodyEnd, next int) {
	open, end := []byte("<"+name), []byte("</"+name)
	depth := 1
	for i := body; i < len(src); i++ {
		if src[i] != '<' {
			continue
		}
		rest := src[i:]
		switch {
		case name == "template" && bytes.HasPrefix(rest, []byte("<!--")):
			i = skipComment(src, i) - 1
		case hasTagPrefix(rest, end):
			if depth--; depth == 0 {
				return i, openTagEnd(src, i+len(end)) + 1
			}
		case name == "template" && hasTagPrefix(rest, open):
			depth++
		}
	}
	return len(src), len(src)
}

// hasTagPrefix reports whether s starts with tag (case-insensitive) followed by a tag delimiter.
func hasTagPrefix(s, tag []byte) bool {
	if len(s) < len(tag) || !bytes.EqualFold(s[:len(tag)], tag) {
		return false
	}
	if len(s) == len(tag) {
		return true
	}
	switch s[len(tag)] {
	case ' ', '\t', '\n', '\r', '>', '/':
		return true
	}
	return false
}
