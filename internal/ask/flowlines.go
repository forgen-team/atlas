package ask

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A lines item quotes chosen lines of one file, not a whole window: the
// refusals of a 700-line function, the inputs of a 1,000-line screen. Its
// locator spans the first to the last line (that is where a person opens it);
// its quote lists the lines as "<n>: <code>", so a claim can quote any of
// them and cite their numbers. One item instead of ten windows leaves the
// pack room for the screen and the server's side of the same feature.
const (
	linesMax     = 120 // lines one item quotes at most
	serverMax    = 150 // lines of a long function's own decisions (its comments are its account of each step)
	linesComment = 2   // lines of one comment block quoted
)

// quoteLines renders lines nums (1-based, sorted, unique) of lines as
// "<n>: <code>" rows, the code without its indentation.
func quoteLines(lines []string, nums []int) string {
	var b strings.Builder
	for _, n := range nums {
		if n < 1 || n > len(lines) {
			continue
		}
		b.WriteString(strconv.Itoa(n) + ": " + strings.TrimSpace(lines[n-1]) + "\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// lineSet collects chosen line numbers in the order of their priority, so
// a cap keeps the more telling ones; sorted() gives them in line order.
type lineSet struct {
	order []int
	seen  map[int]bool
}

func (ls *lineSet) add(n ...int) {
	if ls.seen == nil {
		ls.seen = map[int]bool{}
	}
	for _, x := range n {
		if x > 0 && !ls.seen[x] {
			ls.seen[x] = true
			ls.order = append(ls.order, x)
		}
	}
}

func (ls *lineSet) len() int { return len(ls.order) }

// sorted is the first limit lines added, in line order.
func (ls *lineSet) sorted(limit int) []int {
	out := append([]int{}, ls.order[:min(len(ls.order), limit)]...)
	slices.Sort(out)
	return out
}

// linesItem adds the lines item of nums in path (nothing when nums is empty
// or the file is not in the snapshot). It returns the item index, or -1.
func (s searcher) linesItem(ctx context.Context, items *[]Item, byPlace map[string]int, snap, path string, lines []string, nums []int, matched []string) (int, error) {
	if len(nums) == 0 {
		return -1, nil
	}
	place := "lines:" + snap + ":" + path + ":" + strconv.Itoa(nums[0]) + "-" + strconv.Itoa(nums[len(nums)-1])
	if i, ok := byPlace[place]; ok {
		return i, nil
	}
	ev, ok, err := s.codeSpan(ctx, snap, path, nums[0], nums[len(nums)-1], "")
	if err != nil || !ok {
		return -1, err
	}
	ev.Quote = quoteLines(lines, nums)
	i := len(*items)
	*items = append(*items, Item{Source: SourceFlow, Score: flowScore - i, Matched: matched, Evidence: ev})
	byPlace[place] = i
	return i, nil
}

var (
	// lineComment is a whole-line comment (// …, /* …, * … of a doc block).
	lineComment = regexp.MustCompile(`^\s*(?://|/\*|\*)`)
	// lineControl opens a branch or a loop: the condition a line runs under.
	lineControl = regexp.MustCompile(`^\s*(?:\}\s*)?(?:else\b|if\s*\(|for\s*\(|for\s+await\s*\(|while\s*\(|switch\s*\(|case\b|default\s*:)`)
	// guardCall is a call that refuses for the function: assertX(…),
	// this.ensureX(…), await guardX(…) — the refusal sits in the callee.
	guardCall = regexp.MustCompile(`^\s*(?:await\s+)?(?:[\p{L}_$][\p{L}\p{N}_$]*\.)?(?:assert|ensure|guard|check|verify|validate|require)[\p{Lu}_][\p{L}\p{N}_$]*\s*\(`)
	// guardName is a function named as a guard (assertNotX, ensureOwner):
	// its body holds refusals its callers only call.
	guardName = regexp.MustCompile(`^(?:assert|ensure|guard|check|verify|validate|require)(?:[\p{Lu}_]|$)`)
	// reasonLine is the message a throw carries on its next line.
	reasonLine = regexp.MustCompile(`^\s*(?:reason|message|msg|code|error)\s*:|^\s*['"\x60]`)
	// literalSet stores a row under a literal key: Map.set('미수처리', {…}).
	literalSet = regexp.MustCompile(`\.set\(\s*['"\x60][^'"\x60]+['"\x60]\s*,`)
	// writeStart begins a write of the query builder (insertInto / updateTable / insert / update).
	writeStart = regexp.MustCompile(`\.(?:insertInto|updateTable|insert|update|upsert)\(\s*['"\x60]`)
	// valuesOpen opens the values of that write: .values({ / .set({.
	valuesOpen = regexp.MustCompile(`\.(?:values|set)\(\s*\{`)
	// sideCall is a statement that only calls (its result unused): what the
	// function does besides returning — publish, recompute, append a ledger row.
	sideCall = regexp.MustCompile(`^\s*(?:await\s+)?(?:new\s+)?[\p{L}_$][\p{L}\p{N}_$.]*\s*\((?:.*\)\s*;?\s*$|[^)]*$)`)
	// txOpen runs the rest in a transaction: what follows it runs after commit.
	txOpen = regexp.MustCompile(`\.transaction\(\)`)
)

// conditionOf adds the lines a line i runs under: the branch and loop lines
// right above it (up to back lines, through comments) and the comment just
// above the topmost of them.
func conditionOf(ls *lineSet, lines []string, i, from, back int) {
	top := i
	for j := i - 1; j >= max(from, i-back); j-- {
		t := strings.TrimSpace(lines[j-1])
		switch {
		case t == "":
			j = 0 // a blank line ends the statement above
		case lineControl.MatchString(lines[j-1]):
			ls.add(j)
			top = j
		case lineComment.MatchString(lines[j-1]):
			continue
		default:
			j = 0
		}
	}
	commentAbove(ls, lines, top, from)
}

// commentAbove adds the first lines of the comment block right above line i.
func commentAbove(ls *lineSet, lines []string, i, from int) {
	first := 0
	for j := i - 1; j >= from && lineComment.MatchString(lines[j-1]); j-- {
		first = j
	}
	if first == 0 {
		return
	}
	for j, n := first, 0; j < i && n < linesComment; j++ {
		if t := strings.Trim(strings.TrimSpace(lines[j-1]), "/* "); t != "" {
			ls.add(j)
			n++
		}
	}
}

// refusalLines are where a long function refuses the request, one entry per
// refusal: the throw (or the guard call that throws for it), the message on
// the next line, and the condition it runs under. Lines from..end (1-based).
func refusalLines(lines []string, from, end int) []int {
	var ls lineSet
	for i := from; i <= end; i++ {
		l := lines[i-1]
		switch {
		case bodyThrow.MatchString(l):
			ls.add(i)
			if i < end && reasonLine.MatchString(lines[i]) {
				ls.add(i + 1)
			}
			conditionOf(&ls, lines, i, from, 4)
		case guardCall.MatchString(l):
			ls.add(i)
			conditionOf(&ls, lines, i, from, 3)
		}
	}
	return ls.sorted(linesMax)
}

// serverLines are what a long function decides by itself, past the request,
// most telling first (a cap drops the tail): the rows it stores under its
// own literal keys (Map.set('미수처리', …)) with their conditions, the calls
// it makes for their effect (append to a ledger, recompute, publish) and its
// transaction; the values it writes (.insertInto(…).values({…})); the first
// use of each request field; and the first line of each comment block, its
// own account of each step.
func serverLines(lines []string, from, end int) []int {
	var decides, writes, uses, comments lineSet
	used := map[string]bool{}
	for i := from; i <= end; i++ {
		l := lines[i-1]
		switch {
		case literalSet.MatchString(l):
			decides.add(i)
			conditionOf(&decides, lines, i, from, 3)
		case writeStart.MatchString(l):
			writes.add(i)
			for j := i; j <= min(i+2, end); j++ {
				if valuesOpen.MatchString(lines[j-1]) {
					writes.add(j)
					if strings.HasSuffix(strings.TrimSpace(lines[j-1]), "{") {
						for k := j + 1; k < blockEnd(lines, j, end); k++ {
							if !lineComment.MatchString(lines[k-1]) {
								writes.add(k)
							}
						}
					}
					break
				}
			}
		case txOpen.MatchString(l):
			decides.add(i)
		case effectCall(l):
			decides.add(i)
			commentAbove(&decides, lines, i, from)
		}
		for _, m := range bodyUse.FindAllStringSubmatch(l, -1) {
			if !used[m[1]] {
				used[m[1]] = true
				uses.add(i)
			}
		}
		if lineComment.MatchString(l) && (i == from || !lineComment.MatchString(lines[i-2])) {
			if t := strings.Trim(strings.TrimSpace(l), "/* "); t != "" {
				comments.add(i)
			}
		}
	}
	var ls lineSet
	for _, part := range []lineSet{decides, writes, uses, comments} {
		ls.add(part.order...)
	}
	return ls.sorted(serverMax)
}

// collectionCall changes a local collection, not the world (list.push(x), map.set(k, v)).
var collectionCall = regexp.MustCompile(`\.(?:push|set|add|delete|unshift|splice|sort|forEach|map|filter|reduce)\(`)

// effectCall: a statement that only calls a function (its result unused):
// not a branch or a loop, a refusal, a log line, or a local collection's change.
func effectCall(l string) bool {
	if !sideCall.MatchString(l) || lineControl.MatchString(l) || guardCall.MatchString(l) || bodyThrow.MatchString(l) {
		return false
	}
	t := strings.TrimSpace(l)
	for _, w := range []string{"return ", "return(", "typeof ", "logger.", "console.", "super(", "this."} {
		if strings.HasPrefix(t, w) || strings.HasPrefix(strings.TrimPrefix(t, "await "), w) {
			return false
		}
	}
	head, _, _ := strings.Cut(t, "(")
	return !collectionCall.MatchString(head + "(")
}
