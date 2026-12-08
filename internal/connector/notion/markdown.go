package notion

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

type richText struct {
	PlainText   string `json:"plain_text"`
	Href        string `json:"href"`
	Annotations struct {
		Bold          bool `json:"bold"`
		Italic        bool `json:"italic"`
		Strikethrough bool `json:"strikethrough"`
		Code          bool `json:"code"`
	} `json:"annotations"`
}

// plain joins rich text without any markup (titles, code blocks).
func plain(rts []richText) string {
	var b strings.Builder
	for _, r := range rts {
		b.WriteString(r.PlainText)
	}
	return b.String()
}

// inline renders rich text with bold, italic, strikethrough, code and links.
func inline(rts []richText) string {
	var b strings.Builder
	for _, r := range rts {
		t := r.PlainText
		if t == "" {
			continue
		}
		a := r.Annotations
		if a.Code {
			t = "`" + t + "`"
		}
		if a.Bold {
			t = "**" + t + "**"
		}
		if a.Italic {
			t = "*" + t + "*"
		}
		if a.Strikethrough {
			t = "~~" + t + "~~"
		}
		if r.Href != "" {
			t = "[" + t + "](" + r.Href + ")"
		}
		b.WriteString(t)
	}
	return b.String()
}

type fileRef struct {
	URL string `json:"url"`
}

// payload is the union of the fields the block types we read can have; only
// the object under the key named by the block's type is filled.
type payload struct {
	RichText        []richText   `json:"rich_text"`
	Caption         []richText   `json:"caption"`
	Checked         bool         `json:"checked"`
	Language        string       `json:"language"`
	Title           string       `json:"title"`
	URL             string       `json:"url"`
	Expression      string       `json:"expression"`
	Name            string       `json:"name"`
	Type            string       `json:"type"`
	External        *fileRef     `json:"external"`
	HasColumnHeader bool         `json:"has_column_header"`
	Cells           [][]richText `json:"cells"`
	Icon            *struct {
		Emoji string `json:"emoji"`
	} `json:"icon"`
	SyncedFrom *struct {
		BlockID string `json:"block_id"`
	} `json:"synced_from"`
}

type block struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	HasChildren bool   `json:"has_children"`
	InTrash     bool   `json:"in_trash"`
	p           payload
}

func (b *block) UnmarshalJSON(data []byte) error {
	type plainBlock block
	if err := json.Unmarshal(data, (*plainBlock)(b)); err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if body, ok := raw[b.Type]; ok {
		return json.Unmarshal(body, &b.p)
	}
	return nil
}

// Page-size guards: a page is cut off (with a note) beyond these.
const (
	maxBlocksPerPage = 3000
	maxDepth         = 8
)

// renderer turns the block tree of one page into markdown.
type renderer struct {
	c      *client
	budget int
	cut    bool
}

// pageMarkdown renders the blocks under pageID. Child pages and child
// databases are only referenced: they are collected as their own items.
func (c *client) pageMarkdown(ctx context.Context, pageID string) (string, error) {
	r := &renderer{c: c, budget: maxBlocksPerPage}
	out, err := r.children(ctx, pageID, "", 0)
	if err != nil {
		return "", err
	}
	if r.cut {
		out += "\n\n[… 블록이 너무 많아 일부를 생략했습니다]"
	}
	return strings.TrimSpace(out), nil
}

func (r *renderer) fetch(ctx context.Context, id string) ([]block, error) {
	var all []block
	cursor := ""
	for {
		q := url.Values{"page_size": {"100"}}
		if cursor != "" {
			q.Set("start_cursor", cursor)
		}
		var page struct {
			Results    []block `json:"results"`
			HasMore    bool    `json:"has_more"`
			NextCursor string  `json:"next_cursor"`
		}
		if err := r.c.do(ctx, "GET", "/blocks/"+id+"/children", q, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Results...)
		if !page.HasMore || page.NextCursor == "" {
			return all, nil
		}
		cursor = page.NextCursor
	}
}

// children renders the blocks under id; list items are tight, everything
// else is separated by a blank line.
func (r *renderer) children(ctx context.Context, id, indent string, depth int) (string, error) {
	blocks, err := r.fetch(ctx, id)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	num, prevKind := 0, ""
	for _, b := range blocks {
		if b.InTrash {
			continue
		}
		if r.budget <= 0 || depth > maxDepth {
			r.cut = true
			break
		}
		r.budget--
		if b.Type == "numbered_list_item" {
			num++
		} else {
			num = 0
		}
		text, err := r.block(ctx, b, indent, num, depth)
		if err != nil {
			return "", err
		}
		if text == "" {
			continue
		}
		kind := listKind(b.Type)
		if out.Len() > 0 {
			if kind != "" && kind == prevKind {
				out.WriteString("\n")
			} else {
				out.WriteString("\n\n")
			}
		}
		out.WriteString(text)
		prevKind = kind
	}
	return out.String(), nil
}

// listKind groups consecutive list items of one kind into a tight list; ""
// for blocks that are not list items.
func listKind(t string) string {
	switch t {
	case "bulleted_list_item", "toggle":
		return "bullet"
	case "numbered_list_item":
		return "number"
	case "to_do":
		return "todo"
	}
	return ""
}

// block renders one block and its children.
func (r *renderer) block(ctx context.Context, b block, indent string, num, depth int) (string, error) {
	p := b.p
	switch b.Type {
	case "table":
		return r.table(ctx, b, indent)
	case "child_page":
		return indent + "[하위 페이지: " + p.Title + "]", nil
	case "child_database":
		return indent + "[하위 데이터베이스: " + p.Title + "]", nil
	}
	head, nest := r.head(b, indent, num)
	if strings.TrimSpace(head) == "" {
		head = ""
	}
	if head == "" && !b.HasChildren {
		return "", nil
	}
	if !b.HasChildren {
		return head, nil
	}
	src := b.ID
	if p.SyncedFrom != nil && p.SyncedFrom.BlockID != "" {
		src = p.SyncedFrom.BlockID // a copy of a synced block holds no children itself
	}
	sub, err := r.children(ctx, src, nest, depth+1)
	if err != nil {
		return "", err
	}
	if (b.Type == "quote" || b.Type == "callout") && sub != "" {
		return head + "\n>\n" + prefixLines(sub, "> "), nil
	}
	return join(head, sub), nil
}

// head is the block's own markdown and the indent its children get.
func (r *renderer) head(b block, indent string, num int) (string, string) {
	p := b.p
	text := inline(p.RichText)
	list := indent + "  "
	switch b.Type {
	case "paragraph":
		return indent + text, indent
	case "heading_1", "heading_2", "heading_3", "heading_4":
		return indent + strings.Repeat("#", int(b.Type[len(b.Type)-1]-'0')) + " " + text, indent
	case "bulleted_list_item", "toggle":
		return indent + "- " + text, list
	case "numbered_list_item":
		return fmt.Sprintf("%s%d. %s", indent, num, text), indent + "   "
	case "to_do":
		box := "[ ]"
		if p.Checked {
			box = "[x]"
		}
		return indent + "- " + box + " " + text, list
	case "quote":
		return indent + "> " + text, indent
	case "callout":
		if p.Icon != nil && p.Icon.Emoji != "" {
			text = p.Icon.Emoji + " " + text
		}
		return indent + "> " + text, indent
	case "code":
		lang := p.Language
		if lang == "plain text" {
			lang = ""
		}
		return indent + "```" + lang + "\n" + plain(p.RichText) + "\n" + indent + "```", indent
	case "divider":
		return indent + "---", indent
	case "equation":
		return indent + "$$\n" + p.Expression + "\n" + indent + "$$", indent
	case "bookmark", "embed", "link_preview":
		return indent + linkLine(p.URL, p.Caption), indent
	case "image", "file", "pdf", "video", "audio":
		return indent + mediaLine(p), indent
	}
	return "", indent // column_list, column, synced_block: children only; the rest is skipped
}

// linkLine is "[caption](url)" or the bare url.
func linkLine(u string, caption []richText) string {
	if c := plain(caption); c != "" && u != "" {
		return "[" + c + "](" + u + ")"
	}
	return u
}

// mediaLine keeps external links; Notion-hosted files have expiring signed
// URLs, which are not stored (only the name / caption).
func mediaLine(p payload) string {
	label := firstNonEmpty(plain(p.Caption), p.Name)
	if p.External != nil && p.External.URL != "" {
		return "[" + firstNonEmpty(label, p.External.URL) + "](" + p.External.URL + ")"
	}
	return "[파일: " + firstNonEmpty(label, "이름 없음") + "]"
}

func (r *renderer) table(ctx context.Context, b block, indent string) (string, error) {
	rows, err := r.fetch(ctx, b.ID)
	if err != nil {
		return "", err
	}
	var lines [][]string
	for _, row := range rows {
		cells := make([]string, len(row.p.Cells))
		for i, c := range row.p.Cells {
			cells[i] = strings.ReplaceAll(strings.ReplaceAll(inline(c), "|", `\|`), "\n", " ")
		}
		lines = append(lines, cells)
	}
	if len(lines) == 0 {
		return "", nil
	}
	if !b.p.HasColumnHeader {
		lines = append([][]string{make([]string, len(lines[0]))}, lines...)
	}
	sep := make([]string, len(lines[0]))
	for i := range sep {
		sep[i] = "---"
	}
	out := []string{row(lines[0]), row(sep)}
	for _, l := range lines[1:] {
		out = append(out, row(l))
	}
	return indent + strings.Join(out, "\n"+indent), nil
}

func row(cells []string) string { return "| " + strings.Join(cells, " | ") + " |" }

func prefixLines(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

// join puts the children below the block; list children stay tight.
func join(head, sub string) string {
	switch {
	case sub == "":
		return head
	case head == "":
		return sub
	case strings.HasPrefix(strings.TrimLeft(sub, " "), "- ") || strings.HasPrefix(strings.TrimLeft(sub, " "), "1. "):
		return head + "\n" + sub
	}
	return head + "\n\n" + sub
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}
