package impact

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/crossrepo"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/verify"
)

// How much code an answer reads: names and links alone say that a place is
// reached, only its lines say what happens there.
const (
	seedLines   = 40    // of a changed symbol
	headLines   = 14    // of a reached place whose link has no line
	aroundLines = 5     // each side of the line that links to the change
	nameLines   = 3     // each side of a line that names the changed field
	fieldLines  = 60    // of a place that names the changed field
	codeColumns = 180   // of one line
	codeBytes   = 60000 // of the whole pack
	patchLines  = 120   // of one changed file
	patchBytes  = 40000 // of one diff
)

// Span is the code an evidence item showed the model.
type Span struct {
	Line int    // the line to open: the linking line, else the first
	Text string // numbered lines, masked
}

// codeReader reads indexed files, each once (nil: not kept in the index).
type codeReader struct {
	db    *sql.DB
	files map[int64]*crossrepo.File
}

func (r *codeReader) file(ctx context.Context, id int64) *crossrepo.File {
	f, ok := r.files[id]
	if !ok {
		var err error
		if f, err = crossrepo.LoadFile(ctx, r.db, id); err != nil {
			f = nil // excluded: its name still speaks
		}
		r.files[id] = f
	}
	return f
}

// linkLine is the line that ties n to the change: the edge's own, or for a
// table the first line of n that names it (table edges keep no line).
func linkLine(f *crossrepo.File, n Node) int {
	if n.Via == nil || n.Via.Line > 0 || n.Via.Kind != "db" && n.Via.Kind != "db_shared" {
		return 0
	}
	words := strings.Fields(n.Via.Detail)
	if len(words) == 0 {
		return 0
	}
	table := words[len(words)-1]
	for _, name := range []string{table, camel(table)} {
		for _, l := range f.LinesWith(name) {
			if n.SymbolID == 0 || l >= n.Line && l <= n.EndLine {
				return l
			}
		}
	}
	return 0
}

// camel is order_lines as code names it: orderLines.
func camel(s string) string {
	parts := strings.Split(s, "_")
	for i, p := range parts {
		if r := []rune(p); i > 0 && len(r) > 0 {
			parts[i] = strings.ToUpper(string(r[0])) + string(r[1:])
		}
	}
	return strings.Join(parts, "")
}

// codeRange is the part of n to read: around the line that links it to the
// change, else its first lines; more of a changed symbol.
func codeRange(n Node) (from, to, at int) {
	start := max(n.Line, 1)
	end := max(n.EndLine, start)
	if n.Via != nil && n.Via.Line > 0 {
		return max(1, n.Via.Line-aroundLines), n.Via.Line + aroundLines, n.Via.Line
	}
	size := headLines
	if n.Via == nil {
		size = seedLines
	}
	if n.SymbolID == 0 { // a file: its end is not kept
		end = start + size - 1
	}
	return start, min(end, start+size-1), start
}

// fieldNames are the names a field link says its code uses: the column, and
// the name an alias found it by ("orders.total (sum)").
func fieldNames(v *Via) []string {
	if v == nil || v.Kind != "field" {
		return nil
	}
	column, alias, _ := strings.Cut(v.Detail, " (")
	_, column, _ = strings.Cut(column, ".")
	var out []string
	for _, name := range []string{column, strings.TrimSuffix(alias, ")")} {
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// fieldCode is every line of n that names the changed field, with the lines
// around it: a form reads, checks, trims and sends a value in different
// places, and its first mention is only its declaration.
func fieldCode(f *crossrepo.File, n Node) string {
	show := map[int]bool{}
	var at []int
	for _, name := range fieldNames(n.Via) {
		for _, l := range f.LinesWith(name) {
			if n.SymbolID == 0 || l >= n.Line && l <= n.EndLine {
				at = append(at, l)
			}
		}
	}
	// the naming lines first, then what is around them, nearest first
	for d := 0; d <= nameLines; d++ {
		for _, l := range at {
			for _, i := range []int{l - d, l + d} {
				if i >= 1 && i <= len(f.Lines()) && len(show) < fieldLines {
					show[i] = true
				}
			}
		}
	}
	var parts []string
	for i := 1; i <= len(f.Lines()); i++ {
		if !show[i] {
			continue
		}
		from := i
		for show[i+1] {
			i++
		}
		if text := numbered(f.Lines(), from, i); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n…\n")
}

func numbered(lines []string, from, to int) string {
	var b strings.Builder
	for i := max(from, 1); i <= min(to, len(lines)); i++ {
		l := strings.TrimRight(lines[i-1], " \t")
		if l == "" {
			continue
		}
		if r := []rune(l); len(r) > codeColumns {
			l = string(r[:codeColumns]) + "…"
		}
		fmt.Fprintf(&b, "%d\t%s\n", i, l)
	}
	return strings.TrimRight(b.String(), "\n")
}

// addCode puts the lines of each cited place under its evidence item, best
// placed first (pack order), until the byte budget is spent. An excluded
// file keeps its name only; changed code whose diff is in the pack (addPatch)
// is not repeated.
func addCode(ctx context.Context, db *sql.DB, p *l7Pack, g Graph) map[string]Span {
	nodes := map[string]Node{}
	for _, list := range [][]Node{sideNodes(g), g.Tests.Files, g.Parts, g.Nodes, g.Seeds} {
		for _, n := range list {
			nodes[n.ID] = n
		}
	}
	patched := map[string]bool{}
	if g.Diff != nil {
		for _, f := range g.Diff.Files {
			patched[g.Diff.Source+"\x00"+f.Path] = f.Patch != ""
		}
	}
	r := &codeReader{db: db, files: map[int64]*crossrepo.File{}}
	out := map[string]Span{}
	left := codeBytes
	for _, it := range p.pack.Items() {
		n, ok := nodes[p.nodeOf[it.Ref]]
		if !ok || n.Via == nil && patched[n.Source+"\x00"+n.Path] {
			continue
		}
		if _, seen := out[n.ID]; seen { // cited twice: the lines once
			continue
		}
		f := r.file(ctx, n.FileID)
		if f == nil {
			continue
		}
		if l := linkLine(f, n); l > 0 {
			via := *n.Via
			via.Line, n.Via = l, &via
		}
		from, to, at := codeRange(n)
		text := fieldCode(f, n)
		if text == "" {
			text = numbered(f.Lines(), from, to)
		}
		if text == "" || len(text) > left {
			continue
		}
		left -= len(text)
		p.pack.Extend(it.Ref, text)
		out[n.ID] = Span{Line: at, Text: text}
	}
	return out
}

// Requests of other repositories the answer follows to the screens behind them.
const (
	readRequests = 6
	readPlaces   = 4 // of one request
)

// addReaders puts the places that use a request another repository sends to
// the change ("R1" → path): the graph stops at the function that sends it,
// the person meets the change where its answer is used.
func addReaders(ctx context.Context, db *sql.DB, p *l7Pack, labels map[string]string, spans map[string]Span, g Graph, l outlang.Lang) (string, error) {
	shown := map[string]bool{}
	for _, n := range g.Nodes {
		shown[fmt.Sprintf("%s/%s:%d", n.Source, n.Path, max(n.Line, 1))] = true
	}
	var refs []string
	requests := 0
	for _, n := range g.Nodes {
		if n.Via == nil || n.Via.Kind != "http" || !n.Via.Cross || n.Via.Line == 0 {
			continue
		}
		if requests++; requests > readRequests {
			break
		}
		places, err := crossrepo.Readers(ctx, db, n.FileID, n.Via.Line, aroundLines)
		if err != nil {
			return "", err
		}
		for _, pl := range places[:min(len(places), readPlaces)] {
			loc, line, _ := crossrepo.CutRange(pl.At)
			at := strings.Replace(loc, ":", "/", 1)
			key := fmt.Sprintf("%s:%d", at, line)
			if shown[key] {
				continue
			}
			shown[key] = true
			var b strings.Builder
			for _, c := range pl.Code {
				fmt.Fprintf(&b, "%d\t%s\n", c.Line, c.Text)
			}
			text := strings.TrimRight(b.String(), "\n")
			node := fmt.Sprintf("R%d", len(refs)+1)
			quote := fmt.Sprintf(l.Pick("[uses the answer of %s] %s", "[%s 의 결과를 쓰는 곳] %s"), nodeName(n), at)
			if pl.In != "" {
				quote += "#" + pl.In
			}
			repo, path, _ := strings.Cut(loc, ":")
			ref := p.pack.Add(evidence.Evidence{Kind: evidence.KindMetric, Quote: quote + "\n" + text, Locator: evidence.Locator{Repo: repo, Path: path}})
			p.nodeOf[ref], labels[node], spans[node] = node, at, Span{Line: line, Text: text}
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 {
		return "", nil
	}
	return fmt.Sprintf(l.Pick("Places in the other repositories that use what the changed API returns or check what is sent to it: %s. Compare each with the change: a value it still allows or refuses, a field it reads, an error it swallows.\n",
		"바뀐 API 의 결과를 쓰거나 보낼 값을 검사하는 다른 저장소의 자리: %s. 하나씩 변경과 견준다: 아직 허용하거나 막는 값, 읽는 칸, 삼키는 오류.\n"), strings.Join(refs, ", ")), nil
}

// addPatch puts the changed lines of an attached branch or pull request in
// the pack ("D1" → path), before and after.
func addPatch(p *l7Pack, labels map[string]string, spans map[string]Span, d *DiffInfo, l outlang.Lang) string {
	if d == nil {
		return ""
	}
	var refs []string
	for _, f := range d.Files {
		if f.Patch == "" {
			continue
		}
		node := fmt.Sprintf("D%d", len(refs)+1)
		ref := p.pack.Add(evidence.Evidence{Kind: evidence.KindMetric, Quote: l.Pick("[changed lines: - before, + after] ", "[바뀐 줄: - 전, + 후] ") + d.Source + "/" + f.Path + "\n" + f.Patch,
			Locator: evidence.Locator{Repo: d.Source, Path: f.Path}})
		p.nodeOf[ref], labels[node] = node, d.Source+"/"+f.Path
		spans[node] = Span{Text: f.Patch}
		if len(f.Ranges) > 0 {
			spans[node] = Span{Line: f.Ranges[0][0], Text: f.Patch}
		}
		refs = append(refs, ref)
	}
	if len(refs) == 0 {
		return ""
	}
	return fmt.Sprintf(l.Pick("The changed lines themselves: %s. Say what they change, not what the whole file does.\n",
		"바뀐 줄 자체: %s. 파일이 하는 일이 아니라 이 줄이 바꾸는 것을 말한다.\n"), strings.Join(refs, ", "))
}

// patches splits a git patch by new path, masked, each cut at patchLines and
// all of them at patchBytes.
func patches(patch []byte) map[string]string {
	out := map[string]string{}
	left := patchBytes
	for _, part := range strings.Split("\n"+string(patch), "\ndiff --git ")[1:] {
		at := strings.Index(part, "\n@@ ")
		if at < 0 {
			continue
		}
		name := ""
		for _, l := range strings.Split(part[:at], "\n") {
			if v, ok := strings.CutPrefix(l, "+++ b/"); ok {
				name = v
			} else if v, ok := strings.CutPrefix(l, "--- a/"); ok && name == "" {
				name = v // a deleted file has no new path
			}
		}
		ls := crossrepo.MaskedLines(part[at+1:])
		if len(ls) > patchLines {
			ls = append(ls[:patchLines:patchLines], "…")
		}
		for i, l := range ls {
			if r := []rune(l); len(r) > codeColumns {
				ls[i] = string(r[:codeColumns]) + "…"
			}
		}
		text := strings.TrimRight(strings.Join(ls, "\n"), "\n")
		name = strings.TrimRight(name, "\t")
		if name == "" || len(text) > left {
			continue
		}
		left -= len(text)
		out[name] = text
	}
	return out
}

// Change is what happens at a place: what it does now, what it does once the
// change is in, and what to do about it. Each part passed the citation check
// on its own; one that did not is left out.
type Change struct {
	Now  string `json:"now,omitempty"`
	Then string `json:"then,omitempty"`
	Todo string `json:"todo,omitempty"`
}

// checkChange keeps the parts of c whose names and numbers are in the cited evidence.
func checkChange(ctx context.Context, db *sql.DB, p *l7Pack, c Change, refs []string) (*Change, error) {
	parts := []*string{&c.Now, &c.Then, &c.Todo}
	for _, part := range parts {
		if strings.TrimSpace(*part) == "" {
			*part = ""
			continue
		}
		res, err := verify.Check(ctx, db, &p.pack, []verify.Sentence{{Text: *part, EvidenceIDs: refs}}, verify.Options{Asked: p.asked})
		if err != nil {
			return nil, err
		}
		*part = ""
		if len(res.Kept) == 1 {
			*part = res.Kept[0].Text
		}
	}
	if c == (Change{}) {
		return nil, nil
	}
	return &c, nil
}
