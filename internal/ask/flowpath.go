package ask

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/flow"
)

// The path of a feature answer is its chain read as one list (static
// analysis, no model): where people press (the screen), what it goes
// through (the request function, the API, the server functions) and, under
// each of those steps, where it branches off (the refusals and guards it
// runs, with the condition each runs under) and what it stores (tables and
// columns). Every step, condition and write carries its place (path:line)
// and its code line, so the answer says where each part of the behaviour is.
const (
	pathMaxSteps   = 12  // steps of one path
	pathMaxConds   = 12  // conditions under one step (the rest are counted in More)
	pathMaxWrites  = 8   // writes (and reads, sends) under one step
	pathMaxColumns = 24  // columns of one write
	pathCodeMax    = 160 // runes of one code line
	pathUpLines    = 80  // lines walked up for the branch a line runs under
	pathRouteLines = 80  // lines of a route registration read
	pathPressLines = 40  // lines of a screen read above the line sending the request
)

// PathStep is one step of the path. Kind is press (the screen people use)
// or pass (code the request goes through); Layer says which: screen |
// client (the front-end request function) | route (the API, its handler
// folded in) | function (a server function).
type PathStep struct {
	Kind   string      `json:"kind"`
	Layer  string      `json:"layer"`
	Title  string      `json:"title"`
	Func   string      `json:"func,omitempty"` // a screen's handler sending the request
	Step   string      `json:"step,omitempty"` // the chain step (FlowStep.ID)
	Loc    PathLoc     `json:"loc"`
	Code   string      `json:"code,omitempty"` // the code line at Loc
	Ref    string      `json:"ref,omitempty"`  // pack item holding Loc
	Conds  []PathCond  `json:"conds,omitempty"`
	More   int         `json:"more,omitempty"` // conditions left out
	Writes []PathWrite `json:"writes,omitempty"`
	Reads  []PathRead  `json:"reads,omitempty"`
	Sends  []PathLine  `json:"sends,omitempty"` // calls leaving the process (events, HTTP, queues, mail)
}

// PathRead is a table a step reads (the chain's table name; Name is the
// code's when they differ). Line 0: the chain says the step reads it but
// its code was not read.
type PathRead struct {
	Table string `json:"table"`
	Name  string `json:"name,omitempty"`
	Line  int    `json:"line,omitempty"`
	Code  string `json:"code,omitempty"`
	Ref   string `json:"ref,omitempty"`
}

// PathLoc is a place in the code; the conditions and writes of a step are
// in its file, so they carry line numbers only.
type PathLoc struct {
	Source string `json:"source"`
	Path   string `json:"path"`
	Line   int    `json:"line,omitempty"`
}

// PathLine is one line of code (a statement of several lines joined). Not:
// the code runs when this condition does not hold (an else).
type PathLine struct {
	Line int    `json:"line"`
	Code string `json:"code"`
	Not  bool   `json:"not,omitempty"`
	To   string `json:"to,omitempty"` // a send's target: what it sends or where (sendTarget)
}

// PathOmit is a chain step the path does not show (no refusal, write or
// send found in it, or past pathMaxSteps): its function and place, for the
// list folded under the path.
type PathOmit struct {
	Func string  `json:"func"`
	Loc  PathLoc `json:"loc"`
	Ref  string  `json:"ref,omitempty"`
}

// PathCond is where a step branches off: Then refuses (throw | guard: a
// call that refuses for it | reply: an error response) or, on a screen,
// sends the request (branch), under When (the branch it runs in, nil =
// always). Message is the literal it carries; for a guard, what its callee
// refuses with (its message, else its error or status).
type PathCond struct {
	Kind    string    `json:"kind"`
	When    *PathLine `json:"when,omitempty"`
	Then    PathLine  `json:"then"`
	Message string    `json:"message,omitempty"`
	Ref     string    `json:"ref,omitempty"`
}

// PathWrite is a row a step stores: the table (the chain's table name;
// Name is the code's when they differ), insert | update | delete | upsert,
// the columns it sets and the branch it runs under. Line 0: the chain says
// the step writes the table but its code was not read.
type PathWrite struct {
	Table   string    `json:"table"`
	Name    string    `json:"name,omitempty"`
	Op      string    `json:"op"`
	Columns []string  `json:"columns,omitempty"`
	When    *PathLine `json:"when,omitempty"`
	Line    int       `json:"line,omitempty"`
	Code    string    `json:"code,omitempty"`
	Ref     string    `json:"ref,omitempty"`
}

var (
	// inlineThrow refuses on the branch line itself: if (x) throw new …
	inlineThrow = regexp.MustCompile(`^\s*(?:\}\s*)?(?:else\s+)?if\s*\(.*\)\s*\{?\s*throw\b`)
	// rethrow passes a caught error on (throw e): no condition of its own.
	rethrow = regexp.MustCompile(`^\s*throw\s+[\p{L}_$][\p{L}\p{N}_$]*\s*;?\s*$`)
	// errorReply answers with an error status: reply.code(404), res.status(403), reply.badRequest(…).
	errorReply = regexp.MustCompile(`\b(?:reply|res|response|ctx)\s*\.\s*(?:(?:code|status)\s*\(\s*4\d\d|(?:badRequest|unauthorized|forbidden|notFound|conflict|unprocessableEntity)\s*\()`)
	// readCall reads a table of a query builder: selectFrom('t'), innerJoin('t as x', …),
	// or from(t) of a table object.
	readCall = regexp.MustCompile(`\.(?:selectFrom|(?:inner|left|right|full)?Join)\(\s*['"\x60]([^'"\x60]+)['"\x60]|[^\p{L}\p{N}_$]\.from\(\s*([\p{L}_$][\p{L}\p{N}_$.]*)\s*\)`)
	// sendCall leaves the process: an SDK command sent (client.send(new XCommand(…))),
	// an HTTP request (fetch, axios, got, http.request), a message published or queued, a mail sent.
	sendCall = regexp.MustCompile(`\.send\(\s*new\s+[\p{L}_$][\p{L}\p{N}_$]*Command\(|(?:^|[^\p{L}\p{N}_$.])(?:fetch|axios|got)(?:\.(?:get|post|put|patch|delete|request))?\(|\bhttps?\.request\(|\.(?:publish|sendMessage|sendMessageBatch|sendMail|sendEmail|enqueue)\(`)
	// refusedWith is what a refusal answers: the error it throws, or the status it replies.
	refusedWith = regexp.MustCompile(`\bnew\s+([\p{L}_$][\p{L}\p{N}_$]*(?:Error|Exception))\b|\.(?:code|status)\s*\(\s*(4\d\d)|\.(badRequest|unauthorized|forbidden|notFound|conflict|unprocessableEntity)\s*\(`)
	// ifLine opens an if (else if included): the condition of an else.
	ifLine = regexp.MustCompile(`^\s*(?:\}\s*)?(?:else\s+)?if\s*\(`)
	// writeCall is a write of a query builder: insertInto('t') / updateTable('t')
	// / deleteFrom('t') (a quoted table), or insert(t) / update(t) of a table
	// object (followed by its values or set).
	writeCall = regexp.MustCompile(`\.(insertInto|updateTable|deleteFrom|insert|update|upsert|delete)\(\s*(?:['"\x60]([^'"\x60]+)['"\x60]|([\p{L}_$][\p{L}\p{N}_$.]*)\s*\))`)
	// columnKey is a key of an object literal: name:, 'name':, a shorthand name, ...spread.
	columnKey = regexp.MustCompile(`^\s*(\.\.\.[\p{L}_$][\p{L}\p{N}_$.]*|[\p{L}_$][\p{L}\p{N}_$]*|'[^']+'|"[^"]+")\s*(?::|,|$)`)
)

// writeOps maps the builder call to the write it makes.
var writeOps = map[string]string{"insertInto": "insert", "insert": "insert", "updateTable": "update", "update": "update",
	"deleteFrom": "delete", "delete": "delete", "upsert": "upsert"}

// pathBody is the lines of a step's file and the range of its code (1-based).
type pathBody struct {
	lines     []string
	from, end int
}

// pathNode is a chain step ready to become a path step: its place, its code
// and the tables the chain says it touches. Spine steps (the screen, the
// request, the API and the function its handler calls) are always shown;
// the other functions only when they refuse or store something.
type pathNode struct {
	step   FlowStep
	layer  string
	title  string
	fn     string
	loc    PathLoc
	body   *pathBody
	tables []flow.Step
	spine  bool
}

// pathOf turns the nodes (chain order) into the path: the spine, and the
// other functions that refuse, store or send something out (a function
// with no refusal, write or send found is left out, and so is every step
// past pathMaxSteps — PackFlow.PathTotal counts all, and the second result
// lists the left-out ones, up to pathMaxSteps).
func pathOf(nodes []pathNode) ([]PathStep, []PathOmit) {
	var out []PathStep
	var omitted []PathOmit
	omit := func(n pathNode) {
		if len(omitted) < pathMaxSteps {
			omitted = append(omitted, PathOmit{Func: n.title, Loc: n.loc, Ref: n.step.Ref})
		}
	}
	for _, n := range nodes {
		if len(out) == pathMaxSteps {
			omit(n)
			continue
		}
		kind := "pass"
		if n.layer == "screen" {
			kind = "press"
		}
		ps := PathStep{Kind: kind, Layer: n.layer, Title: n.title, Func: n.fn, Step: n.step.ID, Loc: n.loc, Ref: n.step.Ref}
		if b := n.body; b != nil {
			ps.Code = codeAt(b.lines, n.loc.Line)
			conds := condsOf(b.lines, b.from, b.end)
			if when := enclosing(b.lines, n.loc.Line, b.from); n.layer == "screen" && when != nil {
				// the branch the screen sends the request in
				conds = append(conds, PathCond{Kind: "branch", When: when, Then: PathLine{Line: n.loc.Line, Code: ps.Code}})
			}
			ps.Conds, ps.More = conds[:min(len(conds), pathMaxConds)], max(len(conds)-pathMaxConds, 0)
			ps.Writes = writesOf(b.lines, b.from, b.end, n.tables)
			ps.Reads = readsOf(b.lines, b.from, b.end, n.tables)
			if n.layer == "function" || n.layer == "route" {
				ps.Sends = sendsOf(b.lines, b.from, b.end)
			}
		} else {
			ps.Writes = writesOf(nil, 0, -1, n.tables)
			ps.Reads = readsOf(nil, 0, -1, n.tables)
		}
		if !n.spine && len(ps.Conds) == 0 && len(ps.Writes) == 0 && len(ps.Sends) == 0 {
			omit(n)
			continue
		}
		out = append(out, ps)
	}
	return out, omitted
}

func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " \t")) }

// joined is line i and the lines continuing it (an open call or condition),
// up to limit lines, trimmed and joined by spaces.
func joined(lines []string, i, limit int, done func(string) bool) string {
	var parts []string
	for j := i; j <= min(len(lines), i+limit-1); j++ {
		t := strings.TrimSpace(lines[j-1])
		if t == "" || (j > i && lineComment.MatchString(lines[j-1])) {
			continue
		}
		parts = append(parts, t)
		if done(t) {
			break
		}
	}
	return clip(strings.Join(parts, " "), pathCodeMax)
}

// codeAt is the code line a step stands on: a line opening a call or a
// parameter list goes on to its next line (instance.patch( → '/:id',).
func codeAt(lines []string, i int) string {
	if i < 1 || i > len(lines) {
		return ""
	}
	return joined(lines, i, 3, func(t string) bool { return !strings.HasSuffix(t, "(") })
}

// condText is a branch line with the lines of its condition (if (\n a &&\n b\n) {),
// without the brace closing the branch before it.
func condText(lines []string, i int) string {
	return strings.TrimSpace(strings.TrimPrefix(joined(lines, i, 4, func(t string) bool {
		return strings.HasSuffix(t, "{") || strings.HasSuffix(t, ":") || strings.HasSuffix(t, ")") || strings.HasSuffix(t, ";")
	}), "}"))
}

// stmtText is a statement from line i to where its parentheses close (a
// throw over three lines; one guard of a list, not the list).
func stmtText(lines []string, i int) string {
	depth := 0
	return joined(lines, i, 4, func(t string) bool {
		depth += strings.Count(t, "(") + strings.Count(t, "{") - strings.Count(t, ")") - strings.Count(t, "}")
		return depth <= 0
	})
}

// enclosing is the branch a line runs under: the nearest line above it,
// indented less, that opens a branch (not past from). An else is told as
// its if, negated.
func enclosing(lines []string, i, from int) *PathLine {
	cur := indentOf(lines[i-1])
	for j := i - 1; j >= max(from, i-pathUpLines, 1); j-- {
		l := lines[j-1]
		if strings.TrimSpace(l) == "" || lineComment.MatchString(l) {
			continue
		}
		in := indentOf(l)
		if in >= cur || strings.HasPrefix(strings.TrimSpace(l), ")") {
			continue // a deeper line, or the end of a condition over several lines
		}
		if lineControl.MatchString(l) {
			return branchLine(lines, j, from)
		}
		cur = in
	}
	return nil
}

// branchLine is the branch line j as a condition: an else becomes the ifs
// of its chain above it at its indentation (the first if's line), negated.
func branchLine(lines []string, j, from int) *PathLine {
	t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[j-1]), "}"))
	if t != "else {" && t != "else" {
		return &PathLine{Line: j, Code: condText(lines, j)}
	}
	in := indentOf(lines[j-1])
	var chain []string
	first := 0
	for k := j - 1; k >= max(from, 1); k-- {
		if indentOf(lines[k-1]) != in || !ifLine.MatchString(lines[k-1]) {
			continue
		}
		chain = append([]string{condText(lines, k)}, chain...)
		first = k
		if !strings.HasPrefix(strings.TrimSpace(lines[k-1]), "}") {
			break // the if opening the chain
		}
	}
	if first == 0 {
		return &PathLine{Line: j, Code: condText(lines, j)}
	}
	return &PathLine{Line: first, Code: clip(strings.Join(chain, " / "), pathCodeMax), Not: true}
}

// messageLiteral is the message a refusal carries: under a message key
// (reason: '…'), or as the first argument of the error (new XError('…')).
var messageLiteral = regexp.MustCompile(`(?:\b(?:reason|message|msg|error|detail)\s*:\s*|\(\s*)(?:'([^'\n]{2,})'|"([^"\n]{2,})"|` + "`([^`\\n]{2,})`)")

// messageOf is the message a refusal carries, "" when it names none.
func messageOf(text string) string {
	m := messageLiteral.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	for _, g := range m[1:] {
		if g != "" {
			return g
		}
	}
	return ""
}

// condsOf are the refusals of lines from..end: throws (not rethrows),
// guard calls and error replies, each with the branch it runs under.
func condsOf(lines []string, from, end int) []PathCond {
	var out []PathCond
	end = min(end, len(lines))
	for i := max(from, 1); i <= end; i++ {
		l := lines[i-1]
		var c PathCond
		switch {
		case inlineThrow.MatchString(l):
			c = PathCond{Kind: "throw", Then: PathLine{Line: i, Code: stmtText(lines, i)}}
		case bodyThrow.MatchString(l) && !rethrow.MatchString(l):
			c = PathCond{Kind: "throw", Then: PathLine{Line: i, Code: stmtText(lines, i)}, When: enclosing(lines, i, from)}
		case guardCall.MatchString(l):
			c = PathCond{Kind: "guard", Then: PathLine{Line: i, Code: stmtText(lines, i)}, When: enclosing(lines, i, from)}
		case errorReply.MatchString(l):
			c = PathCond{Kind: "reply", Then: PathLine{Line: i, Code: stmtText(lines, i)}}
			if !ifLine.MatchString(l) {
				c.When = enclosing(lines, i, from)
			}
		default:
			continue
		}
		if c.Kind != "guard" {
			c.Message = messageOf(c.Then.Code)
		}
		out = append(out, c)
	}
	return out
}

// writesOf are the writes of lines from..end with their columns, then the
// writes the chain's tables say the step makes that its code did not show.
// A table is named as the chain names it.
func writesOf(lines []string, from, end int, tables []flow.Step) []PathWrite {
	names := map[string]string{} // code name → chain name
	for _, t := range tables {
		if _, name, ok := strings.Cut(strings.TrimPrefix(t.Ref, "t"), ":"); ok {
			names[name] = t.Label
		}
	}
	var out []PathWrite
	seen := map[string]bool{}
	add := func(w PathWrite) {
		k := w.Table + "|" + w.Op + "|" + strings.Join(w.Columns, ",")
		if !seen[k] && len(out) < pathMaxWrites {
			seen[k] = true
			out = append(out, w)
		}
	}
	shown := map[string]bool{} // table|op found in the code
	end = min(end, len(lines))
	for i := max(from, 1); i <= end; i++ {
		m := writeCall.FindStringSubmatch(lines[i-1])
		if m == nil {
			continue
		}
		name, open := m[2], valuesAt(lines, i, end)
		if name == "" {
			// a table object (drizzle): a write only with its values or set,
			// and never a delete (Map.delete(key))
			if open == 0 || m[1] == "delete" {
				continue
			}
			name = m[3][strings.LastIndex(m[3], ".")+1:]
		}
		name = strings.Fields(name)[0] // "t as alias" names t
		w := PathWrite{Table: name, Op: writeOps[m[1]], When: enclosing(lines, i, from), Line: i, Code: clip(strings.TrimSpace(lines[i-1]), pathCodeMax)}
		if chain, ok := names[name]; ok && chain != name {
			w.Table, w.Name = chain, name
		}
		if open > 0 {
			w.Columns = columnsAt(lines, open, end)
		}
		shown[w.Table+"|"+w.Op] = true
		add(w)
	}
	for _, t := range tables {
		if t.Op != "" && t.Op != "select" && !shown[t.Label+"|"+t.Op] {
			shown[t.Label+"|"+t.Op] = true
			add(PathWrite{Table: t.Label, Op: t.Op})
		}
	}
	return out
}

// readsOf are the tables lines from..end read, then the reads the chain's
// tables say the step makes that its code did not show. A table object
// (from(t)) counts only when the chain names it.
func readsOf(lines []string, from, end int, tables []flow.Step) []PathRead {
	names := map[string]string{} // code name → chain name
	for _, t := range tables {
		if _, name, ok := strings.Cut(strings.TrimPrefix(t.Ref, "t"), ":"); ok {
			names[name] = t.Label
		}
	}
	var out []PathRead
	seen := map[string]bool{}
	add := func(r PathRead) {
		if !seen[r.Table] && len(out) < pathMaxWrites {
			seen[r.Table] = true
			out = append(out, r)
		}
	}
	end = min(end, len(lines))
	for i := max(from, 1); i <= end; i++ {
		if lineComment.MatchString(lines[i-1]) {
			continue
		}
		for _, m := range readCall.FindAllStringSubmatch(lines[i-1], -1) {
			name := m[1]
			if name == "" {
				name = m[2][strings.LastIndex(m[2], ".")+1:]
				if _, ok := names[name]; !ok {
					continue
				}
			}
			name = strings.Fields(name)[0] // "t as alias" names t
			r := PathRead{Table: name, Line: i, Code: clip(strings.TrimSpace(lines[i-1]), pathCodeMax)}
			if chain, ok := names[name]; ok && chain != name {
				r.Table, r.Name = chain, name
			}
			add(r)
		}
	}
	for _, t := range tables {
		if t.Op == "select" {
			add(PathRead{Table: t.Label})
		}
	}
	return out
}

// sendsOf are the lines from..end sending something out of the process.
func sendsOf(lines []string, from, end int) []PathLine {
	var out []PathLine
	end = min(end, len(lines))
	for i := max(from, 1); i <= end && len(out) < pathMaxWrites; i++ {
		if !lineComment.MatchString(lines[i-1]) && sendCall.MatchString(lines[i-1]) {
			code := stmtText(lines, i)
			out = append(out, PathLine{Line: i, Code: code, To: sendTarget(code)})
		}
	}
	return out
}

var (
	// sentCommand is the command an SDK client sends: new XxxCommand(.
	sentCommand = regexp.MustCompile(`\bnew\s+([\p{L}_$][\p{L}\p{N}_$]*Command)\s*\(`)
	// sentVia is the receiver of a send call and its first argument when a literal:
	// queue.publish('topic', …), mailer.sendMail(…).
	sentVia = regexp.MustCompile(`([\p{L}_$][\p{L}\p{N}_$]*)\s*\.\s*(?:send|publish|emit|sendMessage|sendMessageBatch|sendMail|sendEmail|enqueue)\(\s*(?:['"\x60]([^'"\x60]+)['"\x60])?`)
	// sentTo is the literal address of an HTTP call: fetch('/x'), axios.post(`/x`).
	sentTo = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_$.])(?:fetch|axios|got)(?:\.(?:get|post|put|patch|delete|request))?\(\s*['"\x60]([^'"\x60]+)['"\x60]`)
)

// sendTarget names what a send line sends or where: the SDK command it
// sends, else the receiver of the call (with its literal first argument),
// else the literal address of an HTTP call.
func sendTarget(code string) string {
	if m := sentCommand.FindStringSubmatch(code); m != nil {
		return m[1]
	}
	if m := sentTo.FindStringSubmatch(code); m != nil {
		return m[1]
	}
	if m := sentVia.FindStringSubmatch(code); m != nil {
		if m[2] != "" {
			return m[1] + " · " + m[2]
		}
		return m[1]
	}
	return ""
}

// refusalOf is what the refusals of lines from..end answer: the first
// message, else the first error or status.
func refusalOf(lines []string, from, end int) string {
	conds := condsOf(lines, from, end)
	for _, c := range conds {
		if c.Kind != "guard" && c.Message != "" {
			return c.Message
		}
	}
	for _, c := range conds {
		if m := refusedWith.FindStringSubmatch(c.Then.Code); m != nil && c.Kind != "guard" {
			return m[1] + m[2] + m[3]
		}
	}
	return ""
}

// valuesAt is the line opening the values of the write on line i (.values({ / .set({), 0 if none within two lines.
func valuesAt(lines []string, i, end int) int {
	for j := i; j <= min(i+2, end); j++ {
		if valuesOpen.MatchString(lines[j-1]) {
			return j
		}
	}
	return 0
}

// columnsAt are the keys of the object a values or set call opens on line j:
// on that line when it closes there, else the keys of its lines at the
// first key's indentation (nested objects left out).
func columnsAt(lines []string, j, end int) []string {
	l := lines[j-1]
	open := valuesOpen.FindStringIndex(l)
	inner := l[open[1]:]
	if k := closeAt(inner); k >= 0 {
		return keysOf(splitTop(inner[:k]))
	}
	var parts []string
	in := -1
	for k := j + 1; k < blockEnd(lines, j, end); k++ {
		if strings.TrimSpace(lines[k-1]) == "" || lineComment.MatchString(lines[k-1]) {
			continue
		}
		if in < 0 {
			in = indentOf(lines[k-1])
		}
		if indentOf(lines[k-1]) == in {
			parts = append(parts, lines[k-1])
		}
	}
	return keysOf(parts)
}

// closeAt is where the object an open brace started closes in s (-1 if it does not).
func closeAt(s string) int {
	depth := 1
	var quote rune
	for i, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"' || r == '`':
			quote = r
		case r == '{' || r == '(' || r == '[':
			depth++
		case r == '}' || r == ')' || r == ']':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// splitTop splits s at its top-level commas.
func splitTop(s string) []string {
	var out []string
	depth, last := 0, 0
	var quote rune
	for i, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"' || r == '`':
			quote = r
		case r == '{' || r == '(' || r == '[':
			depth++
		case r == '}' || r == ')' || r == ']':
			depth--
		case r == ',' && depth == 0:
			out = append(out, s[last:i])
			last = i + 1
		}
	}
	return append(out, s[last:])
}

// keysOf are the object keys the parts start with, in order, once each.
func keysOf(parts []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range parts {
		m := columnKey.FindStringSubmatch(p)
		if m == nil {
			continue
		}
		k := strings.Trim(m[1], `'"`)
		if !seen[k] && len(out) < pathMaxColumns {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// subLine splits a step's Sub ("path:line", or a path and a note) into its path and line.
func subLine(sub string) (string, int) {
	sub, _, _ = strings.Cut(sub, " ")
	if i := strings.LastIndex(sub, ":"); i > 0 {
		if n, err := strconv.Atoi(sub[i+1:]); err == nil {
			return sub[:i], n
		}
	}
	return sub, 0
}

var (
	// hookBinds are the names a request hook's line binds: { mutateAsync: save },
	// const save = useX(), const { mutate } = useX().
	hookBinds = regexp.MustCompile(`(?:\b(?:mutateAsync|mutate|trigger|execute|refetch)\s*:\s*([\p{L}_$][\p{L}\p{N}_$]*))|(?:\bconst\s+([\p{L}_$][\p{L}\p{N}_$]*)\s*=)|(?:\{\s*(mutateAsync|mutate|trigger|execute)\s*[,}])`)
	// bindItem is one line of a destructuring pattern (a, a: b, a = 1, ...r, } = useX().
	bindItem = regexp.MustCompile(`^\s*(?:\.\.\.)?[\p{L}_$][\p{L}\p{N}_$]*\s*(?::\s*[\p{L}_$][\p{L}\p{N}_$]*)?\s*(?:=[^,]*)?,?\s*$`)
	// funcDecl is a named function a handler is: function save(…), const save = (…) =>,
	// async save(…) { in a class or an object.
	funcDecl = regexp.MustCompile(`^\s*(?:export\s+)?(?:(?:async\s+)?function\s*\*?\s*[\p{L}_$][\p{L}\p{N}_$]*\s*\(|(?:const|let|var)\s+[\p{L}_$][\p{L}\p{N}_$]*\s*=\s*(?:async\s*)?(?:function\b|\(|[\p{L}_$][\p{L}\p{N}_$]*\s*=>)|(?:(?:public|private|protected|static|async)\s+)*[\p{L}_$][\p{L}\p{N}_$]*\s*\([^)]*\)\s*(?::[^{]*)?\{\s*$)`)
)

// hookStatement is the lines [top, hook] of the declaration the hook line
// ends: a destructuring over many lines (const {\n a,\n b\n} = useX(), or
// a statement continued from up to three lines above.
func hookStatement(lines []string, hook int) int {
	for top := hook - 1; top >= 1 && hook-top <= 40; top-- {
		if declStart.MatchString(lines[top-1]) {
			if strings.Contains(lines[top-1], "{") && strings.HasPrefix(strings.TrimSpace(lines[hook-1]), "}") {
				return top
			}
			break
		}
		if t := strings.TrimSpace(lines[top-1]); t != "" && !lineComment.MatchString(lines[top-1]) && !bindItem.MatchString(t) {
			break
		}
	}
	top := hook
	for top > 1 && hook-top < 3 {
		t := strings.TrimSpace(lines[top-2])
		if !strings.HasSuffix(t, "=") && !strings.HasSuffix(t, "(") && !strings.HasSuffix(t, ",") && !strings.HasSuffix(t, "{") {
			break
		}
		top--
	}
	return top
}

// hookNames are the names the hook statement binds: its declaration's
// (boundNames) and a request call's renamed result ({ mutateAsync: save }).
func hookNames(stmt string) []string {
	names := boundNames(stmt)
	seen := map[string]bool{}
	for _, n := range names {
		seen[n] = true
	}
	for _, m := range hookBinds.FindAllStringSubmatch(stmt, -1) {
		for _, g := range m[1:] {
			if g != "" && !seen[g] {
				seen[g] = true
				names = append(names, g)
			}
		}
	}
	return names
}

// inHandler: line i sits in a named function (a handler people trigger), not
// at the top of the script or in an anonymous callback (watch(…, () => …)).
func inHandler(lines []string, i int) bool {
	cur := indentOf(lines[i-1])
	for j := i - 1; j >= 1; j-- {
		l := lines[j-1]
		if strings.TrimSpace(l) == "" || lineComment.MatchString(l) || indentOf(l) >= cur {
			continue
		}
		if funcDecl.MatchString(l) {
			return true
		}
		if !lineControl.MatchString(l) && !strings.HasPrefix(strings.TrimSpace(l), "try") {
			return false
		}
		cur = indentOf(l)
	}
	return false
}

// wordsOf are a code name's words (camelCase, snake_case, a change of
// script), lower-cased: Latin ones of three letters or more, others whole.
func wordsOf(name string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) >= 3 || len(cur) > 0 && !unicode.In(cur[0], unicode.Latin) {
			out = append(out, strings.TrimSuffix(strings.ToLower(string(cur)), "s"))
		}
		cur = cur[:0]
	}
	for _, r := range name {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
			continue
		case len(cur) > 0 && unicode.In(r, unicode.Latin) != unicode.In(cur[len(cur)-1], unicode.Latin),
			len(cur) > 0 && unicode.IsUpper(r) && unicode.IsLower(cur[len(cur)-1]):
			flush()
		}
		cur = append(cur, r)
	}
	flush()
	return out
}

// pressLine is where a screen sends the request: a call of a name the
// request hook on line hook binds — in a handler function first, then an
// event binding of it (@click="save", onClick={save}), then any call; at
// the same rank the name sharing most words with the chain's request
// functions, then the first in the file. When the names are bound but
// never used here (they reach the request through a dialog's event), the
// screen's event handler sharing words with the chain; else hook.
func pressLine(lines []string, hook int, chain []string) int {
	if hook < 1 || hook > len(lines) {
		return hook
	}
	top := hookStatement(lines, hook)
	names := hookNames(strings.Join(lines[top-1:hook], " "))
	want := map[string]bool{}
	for _, c := range chain {
		for _, w := range wordsOf(c) {
			want[w] = true
		}
	}
	best, bestScore, bestRank := hook, -1, 3
	for _, name := range names {
		score := 0
		for _, w := range wordsOf(name) {
			if want[w] {
				score++
			}
		}
		q := regexp.QuoteMeta(name)
		call := regexp.MustCompile(`(?:^|[^\p{L}\p{N}_$.])` + q + `(?:\.(?:mutate|mutateAsync))?\s*\(`)
		bind := regexp.MustCompile(`(?:(?:@|v-on:)[\w.:-]+\s*=\s*"(?:[^"]*[^\p{L}\p{N}_$.])?|\bon[A-Z]\w*\s*=\s*\{(?:[^}]*[^\p{L}\p{N}_$.])?)` + q + `(?:[^\p{L}\p{N}_$]|$)`)
		for i, l := range lines {
			if i+1 >= top && i+1 <= hook || lineComment.MatchString(l) {
				continue
			}
			rank := 3
			switch {
			case call.MatchString(l) && inHandler(lines, i+1):
				rank = 0
			case bind.MatchString(l):
				rank = 1
			case call.MatchString(l):
				rank = 2
			}
			if rank < bestRank || rank < 3 && rank == bestRank && score > bestScore {
				best, bestScore, bestRank = i+1, score, rank
			}
		}
	}
	if bestRank == 3 && len(names) > 0 {
		// the names reach the request through another component (a confirm
		// dialog's event): the screen's own event handler sharing the most
		// words with the request
		if l := eventHandler(lines, want); l > 0 {
			return l
		}
	}
	return best
}

var (
	// eventBound is a function a user event calls: @click="save", @click="save(x)",
	// v-on:submit="save", onClick={save}, onClick={() => save(x)}.
	eventBound = regexp.MustCompile(`(?:(?:@|v-on:)[\w.:-]+\s*=\s*"\s*|\bon[A-Z]\w*\s*=\s*\{\s*(?:\(\s*\)\s*=>\s*)?)([\p{L}_$][\p{L}\p{N}_$]*)`)
	// funcName is the name a funcDecl line declares.
	funcName = regexp.MustCompile(`^\s*(?:export\s+)?(?:(?:async\s+)?function\s*\*?\s*|(?:const|let|var)\s+|(?:(?:public|private|protected|static|async)\s+)*)([\p{L}_$][\p{L}\p{N}_$]*)`)
)

// eventHandler is the line of the function a user event of the screen calls
// whose name shares the most words with want (at least one), else 0.
func eventHandler(lines []string, want map[string]bool) int {
	decl := map[string]int{}
	for i, l := range lines {
		if funcDecl.MatchString(l) {
			if m := funcName.FindStringSubmatch(l); m != nil && decl[m[1]] == 0 {
				decl[m[1]] = i + 1
			}
		}
	}
	best, top := 0, 0
	for _, l := range lines {
		for _, m := range eventBound.FindAllStringSubmatch(l, -1) {
			at := decl[m[1]]
			if at == 0 {
				continue
			}
			score := 0
			for _, w := range wordsOf(m[1]) {
				if want[w] {
					score++
				}
			}
			if score > top {
				best, top = at, score
			}
		}
	}
	return best
}

// childEv is a hook's function wired to a child component's event on a
// screen: <Tag @event="name"> (or onEvent={name}) on line.
type childEv struct {
	tag, event string
	line       int
}

var (
	// eventAttr is an event binding of a template or JSX: @x="…", v-on:x="…", onX={…}.
	eventAttr = regexp.MustCompile(`(?:@|v-on:)([\w.:-]+)\s*=\s*"\s*([\p{L}_$][\p{L}\p{N}_$]*)|\b(on[A-Z]\w*)\s*=\s*\{\s*([\p{L}_$][\p{L}\p{N}_$]*)\s*\}`)
	// componentTag opens a component element: <AppDialog or <app-dialog (a dash), not <div.
	componentTag = regexp.MustCompile(`<([\p{Lu}][\p{L}\p{N}_]*|[a-z][a-z0-9]*(?:-[a-z0-9]+)+)\b`)
)

// childEvent is the hook's function (a name the hook on line hook binds)
// the screen wires to a child component's event — the one sharing most
// words with the chain, then the first.
func childEvent(lines []string, hook int, chain []string) (childEv, bool) {
	if hook < 1 || hook > len(lines) {
		return childEv{}, false
	}
	top := hookStatement(lines, hook)
	bound := map[string]bool{}
	for _, n := range hookNames(strings.Join(lines[top-1:hook], " ")) {
		bound[n] = true
	}
	want := map[string]bool{}
	for _, c := range chain {
		for _, w := range wordsOf(c) {
			want[w] = true
		}
	}
	var best childEv
	top0 := -1
	for i, l := range lines {
		for _, m := range eventAttr.FindAllStringSubmatch(l, -1) {
			event, name := m[1]+m[3], m[2]+m[4]
			if !bound[name] {
				continue
			}
			tag := ""
			for j := i; j >= 0 && i-j < 20 && tag == ""; j-- { // the element the attribute is on
				if k := strings.LastIndex(lines[j], "<"); k >= 0 && (j < i || k < strings.Index(l, m[0])) {
					if t := componentTag.FindStringSubmatch(lines[j][k:]); t != nil {
						tag = t[1]
					} else {
						break
					}
				}
			}
			if tag == "" {
				continue
			}
			score := 0
			for _, w := range wordsOf(name) {
				if want[w] {
					score++
				}
			}
			if score > top0 {
				best, top0 = childEv{tag: tag, event: event, line: i + 1}, score
			}
		}
	}
	return best, top0 >= 0
}

// emitLine is where a component sends event: emit('event'…) / $emit, in a
// handler first (Vue: the name as bound, kebab or camel), or a call of its
// prop (onEvent(…), props.onEvent(…)); 0 if none.
func emitLine(lines []string, event string) int {
	camel := kebabToCamel(event)
	emits := []string{regexp.QuoteMeta(event), regexp.QuoteMeta(camel)}
	prop := camel // a callback prop: onX
	if !strings.HasPrefix(camel, "on") || len(camel) < 3 || !unicode.IsUpper([]rune(camel)[2]) {
		prop = "on" + strings.ToUpper(camel[:1]) + camel[1:]
		emits = append(emits, regexp.QuoteMeta(prop))
	}
	re := regexp.MustCompile(`\$?emit\(\s*['"](?:` + strings.Join(emits, "|") + `)['"]|(?:^|[^\p{L}\p{N}_$.]|props\.)` + regexp.QuoteMeta(prop) + `\s*(?:\?\.)?\(`)
	first := 0
	for i, l := range lines {
		if lineComment.MatchString(l) || !re.MatchString(l) || strings.Contains(l, "defineEmits") {
			continue
		}
		if m := funcName.FindStringSubmatch(l); m != nil && funcDecl.MatchString(l) && m[1] == prop {
			continue // the callback's own declaration
		}
		if inHandler(lines, i+1) {
			return i + 1
		}
		if first == 0 {
			first = i + 1
		}
	}
	return first
}

func kebabToCamel(s string) string {
	parts := strings.Split(s, "-")
	for i := 1; i < len(parts); i++ {
		if parts[i] != "" {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	return strings.Join(parts, "")
}

// importOf is the module a screen imports a component from: import Tag from '…'.
func importOf(lines []string, tag string) string {
	name := tag
	if strings.Contains(tag, "-") {
		c := kebabToCamel(tag)
		name = strings.ToUpper(c[:1]) + c[1:]
	}
	re := regexp.MustCompile(`^\s*import\s+` + regexp.QuoteMeta(name) + `\s+from\s+['"]([^'"]+)['"]`)
	for _, l := range lines {
		if m := re.FindStringSubmatch(l); m != nil {
			return m[1]
		}
	}
	return ""
}

// componentFile is the file of the component a screen (path, its lines)
// renders as tag, found by its import in the snapshot ("" if none).
func (s searcher) componentFile(ctx context.Context, snap, path string, lines []string, tag string) (string, error) {
	spec := importOf(lines, tag)
	if spec == "" || snap == "" {
		return "", nil
	}
	base := spec[strings.LastIndex(spec, "/")+1:]
	var pats []string
	if isComponent.MatchString(base) {
		pats = []string{"%/" + base}
	} else {
		pats = []string{"%/" + base + ".vue", "%/" + base + ".tsx", "%/" + base + ".jsx", "%/" + base + "/index.vue", "%/" + base + "/index.tsx"}
	}
	// the import's path past its alias or dots: @/views/x/Dialog.vue → views/x/Dialog
	tail := spec
	for _, p := range []string{"@/", "~/", "#/", "./", "../"} {
		for strings.HasPrefix(tail, p) {
			tail = tail[len(p):]
		}
	}
	tail = strings.TrimSuffix(tail, ".vue")
	dir := path[:strings.LastIndex(path, "/")+1]
	best, bestScore := "", -1
	for _, pat := range pats {
		rows, err := s.db.QueryContext(ctx, `SELECT path FROM files WHERE snapshot_id = ? AND path LIKE ? AND excluded_reason IS NULL`, snap, pat)
		if err != nil {
			return "", err
		}
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				_ = rows.Close()
				return "", err
			}
			score := 0
			if strings.Contains(p, tail) {
				score += 2
			}
			if strings.HasPrefix(p, dir) {
				score++
			}
			if score > bestScore {
				best, bestScore = p, score
			}
		}
		if err := rows.Close(); err != nil {
			return "", err
		}
	}
	return best, nil
}

// guardCallee is the function a guard line calls: requireX in await this.requireX(…).
var guardCallee = regexp.MustCompile(`^\s*(?:await\s+)?(?:[\p{L}_$][\p{L}\p{N}_$]*\.)?([\p{L}_$][\p{L}\p{N}_$]*)\s*\(`)

// objectKey opens a key of an object literal: name: … (a route's config: { required: … }).
var objectKey = regexp.MustCompile(`^\s*([\p{L}_$][\p{L}\p{N}_$]*)\s*:`)

// enclosingKey is the object key line i sits under (its value, or an
// argument of a call that is its value), "" if none within ten levels.
func enclosingKey(lines []string, i int) string {
	if i < 1 || i > len(lines) {
		return ""
	}
	cur := indentOf(lines[i-1])
	for j, levels := i-1, 0; j >= 1 && levels < 10; j-- {
		l := lines[j-1]
		if strings.TrimSpace(l) == "" || lineComment.MatchString(l) || indentOf(l) >= cur {
			continue
		}
		if m := objectKey.FindStringSubmatch(l); m != nil {
			return m[1]
		}
		cur, levels = indentOf(l), levels+1
	}
	return ""
}

// guardResults give each guard of the path what refuses for it: its
// callee's first refusal (found by name in the step's snapshot), else —
// a guard declared as an object's value (config: { required: guard(…) }),
// checked by code reading that key elsewhere — the first refusal after
// where the snapshot's code reads the key (.required).
func (s searcher) guardResults(ctx context.Context, snaps map[string]string, path []PathStep) error {
	seen := map[string]string{}
	for i := range path {
		snap := snaps[path[i].Loc.Source]
		var stepLines []string
		for k := range path[i].Conds {
			c := &path[i].Conds[k]
			m := guardCallee.FindStringSubmatch(c.Then.Code)
			if c.Kind != "guard" || c.Message != "" || m == nil || snap == "" {
				continue
			}
			key := snap + "|" + m[1]
			msg, ok := seen[key]
			if !ok {
				var err error
				if msg, err = s.calleeRefusal(ctx, snap, m[1]); err != nil {
					return err
				}
				seen[key] = msg
			}
			if msg == "" {
				if stepLines == nil {
					text, err := evidence.FileContent(ctx, s.db, snap, path[i].Loc.Path)
					if err != nil && !errors.Is(err, evidence.ErrNotFound) {
						return err
					}
					stepLines = strings.Split(text, "\n")
				}
				if name := enclosingKey(stepLines, c.Then.Line); name != "" {
					key := snap + "|." + name
					if msg, ok = seen[key]; !ok {
						var err error
						if msg, err = s.readerRefusal(ctx, snap, name); err != nil {
							return err
						}
						seen[key] = msg
					}
				}
			}
			c.Message = msg
		}
	}
	return nil
}

// calleeRefusal is the first refusal of the function named name in the snapshot.
func (s searcher) calleeRefusal(ctx context.Context, snap, name string) (string, error) {
	var file string
	var from, end int
	err := s.db.QueryRowContext(ctx, `SELECT f.path, COALESCE(y.start_line,0), COALESCE(y.end_line,0) FROM symbols y JOIN files f ON f.id = y.file_id
		WHERE f.snapshot_id = ? AND y.name = ? AND f.excluded_reason IS NULL ORDER BY y.exported DESC, y.id LIMIT 1`, snap, name).Scan(&file, &from, &end)
	if errors.Is(err, sql.ErrNoRows) || err == nil && from == 0 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	text, err := evidence.FileContent(ctx, s.db, snap, file)
	if err != nil && !errors.Is(err, evidence.ErrNotFound) {
		return "", err
	}
	return refusalOf(strings.Split(text, "\n"), from, end), nil
}

// readerRefusal is the first refusal after where the snapshot's code reads
// the property name (.name / ?.name) — the check a declared guard runs —
// within the function reading it, at most pathUpLines lines on.
func (s searcher) readerRefusal(ctx context.Context, snap, name string) (string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.path, b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.snapshot_id = ? AND f.excluded_reason IS NULL AND (b.content LIKE ? OR b.content LIKE ?) ORDER BY f.path LIMIT 20`, snap, "%."+name+"%", "%?."+name+"%")
	if err != nil {
		return "", err
	}
	type file struct{ path, text string }
	var files []file
	for rows.Next() {
		var f file
		if err := rows.Scan(&f.path, &f.text); err != nil {
			_ = rows.Close()
			return "", err
		}
		files = append(files, f)
	}
	if err := rows.Close(); err != nil {
		return "", err
	}
	read := regexp.MustCompile(`\??\.` + regexp.QuoteMeta(name) + `\b`)
	for _, f := range files {
		lines := strings.Split(f.text, "\n")
		for i, l := range lines {
			if lineComment.MatchString(l) || !read.MatchString(l) {
				continue
			}
			end := min(len(lines), i+pathUpLines)
			if sym, err := evidence.SymbolAt(ctx, s.db, snap, f.path, i+1); err == nil {
				end = min(end, sym.EndLine)
			} else if !errors.Is(err, evidence.ErrNotFound) {
				return "", err
			}
			if msg := refusalOf(lines, i+1, end); msg != "" {
				return msg, nil
			}
		}
	}
	return "", nil
}

// isComponent: a screen component's file (what people see), not a request module.
var isComponent = regexp.MustCompile(`\.(?:vue|tsx|jsx|svelte)$`)

// pressRoot is the screen sending the chain's request when pickScreen kept
// none (it keeps a screen whose form the answer quotes): of the screens
// reached from the chain's first caller, the best by the same score.
func (s searcher) pressRoot(ctx context.Context, snaps map[string]string, callers []flow.Step) (*screen, error) {
	if len(callers) == 0 {
		return nil, nil
	}
	roots, err := s.screenRoots(ctx, snaps, callers[:1])
	if err != nil {
		return nil, err
	}
	var best *screen
	top := 0
	for _, r := range roots {
		if score, _ := s.screenScore(r, nil); best == nil || score > top {
			best, top = r, score
		}
	}
	return best, nil
}

// flowPath reads the code of the chain's steps and builds the path: the
// screen (press, when the chain has none of its own) and the request
// function (callers), the API at its registration (its handler folded in),
// the functions below it.
func (s searcher) flowPath(ctx context.Context, snaps map[string]string, pf *PackFlow, steps []flow.Step, spans map[string]flow.StepSpan, press *screen) ([]PathStep, error) {
	files := map[string][]string{}
	read := func(source, path string) ([]string, error) {
		snap := snaps[source]
		if snap == "" || path == "" {
			return nil, nil
		}
		k := snap + ":" + path
		if l, ok := files[k]; ok {
			return l, nil
		}
		text, err := evidence.FileContent(ctx, s.db, snap, path)
		if errors.Is(err, evidence.ErrNotFound) {
			err = nil
		}
		if err != nil {
			return nil, err
		}
		var l []string
		if text != "" {
			l = strings.Split(text, "\n")
		}
		files[k] = l
		return l, nil
	}
	// body is the symbol holding line (or the line alone) in the file.
	body := func(source, path string, line int) (*pathBody, string, error) {
		lines, err := read(source, path)
		if err != nil || len(lines) == 0 || line < 1 || line > len(lines) {
			return nil, "", err
		}
		sym, err := evidence.SymbolAt(ctx, s.db, snaps[source], path, line)
		if errors.Is(err, evidence.ErrNotFound) {
			return &pathBody{lines: lines, from: line, end: line}, "", nil
		}
		if err != nil {
			return nil, "", err
		}
		return &pathBody{lines: lines, from: sym.StartLine, end: min(sym.EndLine, len(lines))}, sym.SymbolPath, nil
	}
	tables := map[string][]flow.Step{}
	for _, st := range steps {
		if st.Kind == "table" {
			tables[st.Parent] = append(tables[st.Parent], st)
		}
	}
	kinds := map[string]string{}
	for _, fs := range pf.Steps {
		kinds[fs.ID] = fs.Kind
	}
	mainScreen := false
	for _, sc := range pf.Screens {
		mainScreen = mainScreen || sc.Main
	}
	var chainNames []string // the chain's names (not a screen's file): what the screen should reach
	for _, fs := range pf.Steps {
		if path, _ := subLine(fs.Sub); fs.Kind != "table" && !isComponent.MatchString(path) {
			chainNames = append(chainNames, fs.Label)
		}
	}
	// screenNodes are where people press on a screen whose request hook (or
	// call) is on line hook — the line, its code (from the lines just before
	// it: a component may run a thousand lines) and the handler it is in —
	// then, when the hook's function is wired to a child component's event
	// (a confirm dialog), where that component sends the event.
	screenNodes := func(n pathNode, hook int) ([]pathNode, error) {
		source, path := n.loc.Source, n.loc.Path
		lines, err := read(source, path)
		if err != nil {
			return nil, err
		}
		at := func(n pathNode, line, hook int) (pathNode, error) {
			b, sym, err := body(n.loc.Source, n.loc.Path, line)
			if err != nil {
				return n, err
			}
			if b != nil {
				b.from, b.end = max(b.from, line-pathPressLines), line
			}
			file := n.loc.Path[strings.LastIndex(n.loc.Path, "/")+1:]
			n.layer, n.loc.Line, n.body, n.spine = "screen", line, b, true
			if _, name, ok := strings.Cut(sym, "#"); ok && line != hook && !strings.HasPrefix(file, name+".") {
				n.fn = name
			}
			return n, nil
		}
		line := pressLine(lines, hook, chainNames)
		first, err := at(n, line, hook)
		if err != nil {
			return nil, err
		}
		out := []pathNode{first}
		ev, ok := childEvent(lines, hook, chainNames)
		if !ok {
			return out, nil
		}
		child, err := s.componentFile(ctx, snaps[source], path, lines, ev.tag)
		if err != nil || child == "" {
			return out, err
		}
		clines, err := read(source, child)
		if err != nil || len(clines) == 0 {
			return out, err
		}
		if l := emitLine(clines, ev.event); l > 0 {
			c, err := at(pathNode{title: child[strings.LastIndex(child, "/")+1:], loc: PathLoc{Source: source, Path: child}}, l, 0)
			if err != nil {
				return nil, err
			}
			out = append(out, c)
		}
		return out, nil
	}
	var nodes []pathNode
	if press != nil && !mainScreen {
		source := sourceOf(snaps, press.snap)
		file := press.path[strings.LastIndex(press.path, "/")+1:]
		ns, err := screenNodes(pathNode{title: file, loc: PathLoc{Source: source, Path: press.path}}, press.hook)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, ns...)
	}
	routeAt := map[string]int{} // route step id → its node
	for i, fs := range pf.Steps {
		switch {
		case fs.Kind == "table" || fs.Kind == "http":
			continue
		case fs.Caller:
			path, line := subLine(fs.Sub)
			n := pathNode{step: fs, layer: "client", title: fs.Label, loc: PathLoc{Source: fs.Source, Path: path, Line: line}, spine: true}
			if isComponent.MatchString(path) {
				// a screen calling the request: where people press on it, as for press
				ns, err := screenNodes(n, line)
				if err != nil {
					return nil, err
				}
				nodes = append(nodes, ns...)
				continue
			}
			if i == 0 && mainScreen {
				n.layer = "screen"
			}
			b, sym, err := body(fs.Source, path, line)
			if err != nil {
				return nil, err
			}
			n.body = b
			if _, name, ok := strings.Cut(sym, "#"); ok && n.layer == "client" {
				n.title = name
			}
			nodes = append(nodes, n)
		case fs.Kind == "route":
			n := pathNode{step: fs, layer: "route", title: fs.Label, loc: PathLoc{Source: fs.Source, Path: fs.Sub}, spine: true, tables: tables[fs.ID]}
			site, ok, err := flow.RouteSite(ctx, s.db, fs.Source+":"+fs.Label)
			if err != nil {
				return nil, err
			}
			if ok {
				lines, err := read(site.Source, site.Path)
				if err != nil {
					return nil, err
				}
				if len(lines) > 0 {
					end := min(len(lines), site.Start+pathRouteLines-1)
					if site.End > 0 {
						end = min(end, site.End)
					}
					n.loc = PathLoc{Source: site.Source, Path: site.Path, Line: site.Start}
					n.body = &pathBody{lines: lines, from: site.Start, end: end}
				}
			}
			routeAt[fs.ID] = len(nodes)
			nodes = append(nodes, n)
		case fs.Kind == "handler":
			path, line := subLine(fs.Sub)
			k, folded := routeAt[fs.Parent]
			if folded && nodes[k].body != nil {
				nodes[k].tables = append(nodes[k].tables, tables[fs.ID]...)
				continue
			}
			b, _, err := body(fs.Source, path, line)
			if err != nil {
				return nil, err
			}
			if folded {
				// the registration was not found: the API stands at its handler
				nodes[k].loc, nodes[k].body = PathLoc{Source: fs.Source, Path: path, Line: line}, b
				nodes[k].tables = append(nodes[k].tables, tables[fs.ID]...)
				continue
			}
			nodes = append(nodes, pathNode{step: fs, layer: "function", title: fs.Label, loc: PathLoc{Source: fs.Source, Path: path, Line: line}, body: b, tables: tables[fs.ID], spine: true})
		case fs.Kind == "function":
			path, line := subLine(fs.Sub)
			if sp, ok := spans[fs.ID]; ok {
				path, line = sp.Path, sp.Start
			}
			b, _, err := body(fs.Source, path, line)
			if err != nil {
				return nil, err
			}
			parent := kinds[fs.Parent]
			nodes = append(nodes, pathNode{step: fs, layer: "function", title: fs.Label, loc: PathLoc{Source: fs.Source, Path: path, Line: line},
				body: b, tables: tables[fs.ID], spine: parent == "route" || parent == "handler"})
		}
	}
	out, omitted := pathOf(nodes)
	if len(nodes) > len(out) {
		pf.PathTotal, pf.PathOmitted = len(nodes), omitted
	}
	return out, s.guardResults(ctx, snaps, out)
}

// linkPath gives the path's steps, conditions and writes the pack item
// holding their line (the step's own item when none does).
func linkPath(path []PathStep, omitted []PathOmit, steps []FlowStep, items []Item) {
	stepRef := map[string]string{}
	for _, st := range steps {
		stepRef[st.ID] = st.Ref
	}
	for i := range omitted {
		if r := refAt(items, omitted[i].Loc.Source, omitted[i].Loc.Path, omitted[i].Loc.Line); r != "" {
			omitted[i].Ref = r
		}
	}
	for i := range path {
		p := &path[i]
		own := stepRef[p.Step]
		at := func(line int) string {
			if r := refAt(items, p.Loc.Source, p.Loc.Path, line); r != "" {
				return r
			}
			return own
		}
		p.Ref = at(p.Loc.Line)
		for k := range p.Conds {
			p.Conds[k].Ref = at(p.Conds[k].Then.Line)
		}
		for k := range p.Writes {
			if p.Writes[k].Line > 0 {
				p.Writes[k].Ref = at(p.Writes[k].Line)
			}
		}
		for k := range p.Reads {
			if p.Reads[k].Line > 0 {
				p.Reads[k].Ref = at(p.Reads[k].Line)
			}
		}
	}
}

// refAt is the pack item quoting line of path in source: a lines item
// listing it, else the narrowest window holding it.
func refAt(items []Item, source, path string, line int) string {
	if line < 1 {
		return ""
	}
	best, width, listed := "", 0, false
	prefix := strconv.Itoa(line) + ": "
	for _, it := range items {
		l := it.Evidence.Locator
		if it.Ref == "" || l.Repo != source || l.Path != path || line < l.StartLine || line > l.EndLine {
			continue
		}
		q := it.Evidence.Quote
		lines := strings.HasPrefix(q, strconv.Itoa(l.StartLine)+": ")
		has := strings.HasPrefix(q, prefix) || strings.Contains(q, "\n"+prefix)
		switch {
		case lines && !has:
			continue // a lines item without this line
		case listed && !lines:
			continue
		}
		if w := l.EndLine - l.StartLine; best == "" || lines && !listed || w < width {
			best, width, listed = it.Ref, w, lines
		}
	}
	return best
}
