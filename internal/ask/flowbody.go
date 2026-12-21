package ask

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/flow"
)

const (
	bodyTables     = 2  // lookup tables of a long main function quoted as windows
	bodyWindowSpan = 24 // lines of one window at most
	bodyMinLines   = 80 // a function this long is read in windows, not by its head alone
)

var (
	// bodyRule: where a long function decides: it refuses (throw) or looks a
	// value up in a table it declares (const 결제수단우선순위: … = {).
	bodyThrow = regexp.MustCompile(`^\s*throw\b`)
	bodyTable = regexp.MustCompile(`^\s*(?:const|let)\s+[\p{L}_$][\p{L}\p{N}_$]*\s*(?::[^=]+)?=\s*(?:\{|\[|new Set\(\[|new Map\(\[)\s*$`)
)

// longBody is the chain's first long function (a create service of 700
// lines: its head says only what it takes) with its file's lines.
type longBody struct {
	snap  string
	sp    flow.StepSpan
	sym   evidence.Symbol
	lines []string
}

func (s searcher) longBody(ctx context.Context, snaps map[string]string, spans map[string]flow.StepSpan, steps []flow.Step) (*longBody, error) {
	for _, st := range steps {
		if st.Kind != "function" {
			continue
		}
		sp, ok := spans[st.ID]
		snap := snaps[sp.Source]
		if !ok || snap == "" {
			continue
		}
		sym, err := evidence.SymbolAt(ctx, s.db, snap, sp.Path, sp.Start)
		if errors.Is(err, evidence.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if sym.EndLine-sym.StartLine < bodyMinLines {
			continue
		}
		content, err := evidence.FileContent(ctx, s.db, snap, sp.Path)
		if err != nil {
			return nil, err
		}
		lines := strings.Split(content, "\n")
		sym.EndLine = min(sym.EndLine, len(lines))
		return &longBody{snap: snap, sp: sp, sym: sym, lines: lines}, nil
	}
	return nil, nil
}

// bodyItems reads the chain's long function where it decides: its lookup
// tables in windows, then two lines items over the rest of its body: every
// refusal (a throw, a guard call such as assertX(…), with the condition and
// the comment above it), and what the server fills in itself (values it
// sets, rows it writes, what it calls after the transaction, its comments).
// The two items stand for what used to be up to ten windows.
func (s searcher) bodyItems(ctx context.Context, items *[]Item, byPlace map[string]int, snaps map[string]string, spans map[string]flow.StepSpan, steps []flow.Step, matched []string) error {
	b, err := s.longBody(ctx, snaps, spans, steps)
	if err != nil || b == nil {
		return err
	}
	from, end := max(b.sym.StartLine, b.sp.End+1), b.sym.EndLine
	for _, w := range tableWindowsOf(b.lines, from, end) {
		place := b.snap + ":" + b.sp.Path + ":" + strconv.Itoa(w[0])
		if _, ok := byPlace[place]; ok {
			continue
		}
		ev, ok, err := s.codeSpan(ctx, b.snap, b.sp.Path, w[0], w[1], b.sym.SymbolPath)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		byPlace[place] = len(*items)
		*items = append(*items, Item{Source: SourceFlow, Score: flowScore - len(*items), Matched: matched, Evidence: ev})
	}
	for _, nums := range [][]int{refusalLines(b.lines, from, end), serverLines(b.lines, from, end)} {
		if len(nums) == 0 {
			continue
		}
		if _, err := s.linesItem(ctx, items, byPlace, b.snap, b.sp.Path, b.lines, nums, matched); err != nil {
			return err
		}
	}
	return nil
}

// tableWindowsOf is the lookup tables of start..end (1-based), each whole
// up to bodyWindowSpan lines, bodyTables at most, in line order.
func tableWindowsOf(lines []string, start, end int) [][2]int {
	var out [][2]int
	for i := start; i <= end && len(out) < bodyTables; i++ {
		if bodyTable.MatchString(lines[i-1]) && isTable(lines, i, end) {
			w := [2]int{i, min(blockEnd(lines, i, end), i+bodyWindowSpan-1)}
			out = append(out, w)
			i = w[1]
		}
	}
	return out
}

// bodyUse is a request field read in the function (body.과수금금사용여부):
// where each input the API takes is acted on.
var bodyUse = regexp.MustCompile(`\bbody\.([\p{L}_$][\p{L}\p{N}_$]*)`)

// tableRow is one entry of a lookup table: a literal, or a key with one.
var tableRow = regexp.MustCompile(`^\s*(?:['"\x60]|-?\d|(?:\[[^\]]+\]|['"]?[\p{L}\p{N}_$-]+['"]?)\s*:\s*(?:['"\x60]|-?\d|true\b|false\b|null\b))`)

// isTable: the block line i opens is a lookup table, its rows (comments
// aside) values: not a computed list or a message object.
func isTable(lines []string, i, end int) bool {
	rows, lits := 0, 0
	for j := i + 1; j < blockEnd(lines, i, end); j++ {
		t := strings.TrimSpace(lines[j-1])
		if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*") {
			continue
		}
		rows++
		if tableRow.MatchString(lines[j-1]) {
			lits++
		}
	}
	return lits >= 3 && lits*10 >= rows*8
}

// blockEnd is the line closing the block a line opens (its indentation
// again, starting with a closer), or end.
func blockEnd(lines []string, i, end int) int {
	l := lines[i-1]
	indent := len(l) - len(strings.TrimLeft(l, " \t"))
	for j := i + 1; j <= end; j++ {
		t := strings.TrimSpace(lines[j-1])
		in := len(lines[j-1]) - len(strings.TrimLeft(lines[j-1], " \t"))
		if t != "" && in <= indent && strings.ContainsAny(t[:1], "}])") {
			return j
		}
	}
	return end
}
