package flow

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

// spanLines caps the lines of a step's code span (evidence chips show a
// short excerpt, not the function).
const spanLines = 12

// StepSpan is the stored code a trace step stands on: the lines as kept in
// the snapshot (masked at collection, internal/redact), so a copy received
// from the Mac shows the same.
type StepSpan struct {
	Node   string // trace step id
	Source string // source name
	Path   string
	Start  int
	End    int
	Commit string // snapshot commit (7 characters, "" = unknown)
	Text   string
}

// StepSpans reads the code span of each of the trace steps ids (tables and
// steps without stored code are left out).
func StepSpans(ctx context.Context, db *sql.DB, tr Trace, ids []string) (map[string]StepSpan, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	byID := map[string]Step{}
	for _, s := range tr.Steps {
		byID[s.ID] = s
	}
	out := map[string]StepSpan{}
	for _, id := range ids {
		s, ok := byID[id]
		if !ok {
			continue
		}
		sp, ok, err := ix.stepSpan(ctx, db, s)
		if err != nil {
			return nil, err
		}
		if ok {
			out[id] = sp
		}
	}
	return out, nil
}

// stepSpan: a function or handler from its first line, a screen or file
// from the top, a route at its handler (or its registration), an http
// call around its line.
func (ix *index) stepSpan(ctx context.Context, db *sql.DB, s Step) (StepSpan, bool, error) {
	fileID, start, err := ix.stepStart(ctx, db, s.Ref)
	f := ix.files[fileID]
	if err != nil || f == nil {
		return StepSpan{}, false, err
	}
	if strings.HasPrefix(s.Ref, "f") {
		start = ix.callStart(fileID, s.Sub, start)
	}
	text, err := ix.content(ctx, db, fileID)
	if err != nil || text == "" {
		return StepSpan{}, false, err
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	start = min(max(start, 1), len(lines))
	end := min(start+spanLines-1, len(lines))
	commit, err := ix.commit(ctx, db, f.sourceID)
	if err != nil {
		return StepSpan{}, false, err
	}
	return StepSpan{Node: s.ID, Source: ix.sourceName(f.sourceID), Path: f.path, Start: start, End: end, Commit: commit,
		Text: strings.Join(lines[start-1:end], "\n")}, true, nil
}

// callStart: a screen or file step whose Sub names the line it calls from
// ("apps/erp/src/apis/desk.ts:413") reads from the function holding that line
// (postReceiptV2), not the file's imports.
func (ix *index) callStart(fileID int64, sub string, start int) int {
	i := strings.LastIndex(sub, ":")
	if i < 0 {
		return start
	}
	line, err := strconv.Atoi(sub[i+1:])
	if err != nil || line < 1 {
		return start
	}
	best := 0
	for _, id := range ix.fileSyms[fileID] {
		if sym := ix.symbols[id]; sym != nil && sym.line <= line && sym.line > best {
			best = sym.line
		}
	}
	if best == 0 || line-best >= spanLines {
		return max(line-3, 1)
	}
	return best
}

// stepStart is the file and first line of a step's span (file 0 = none).
func (ix *index) stepStart(ctx context.Context, db *sql.DB, ref string) (int64, int, error) {
	switch {
	case strings.HasPrefix(ref, "s"):
		if sym := ix.symbols[atoi(ref[1:])]; sym != nil {
			return sym.fileID, sym.line, nil
		}
	case strings.HasPrefix(ref, "f"):
		if f := ix.files[atoi(ref[1:])]; f != nil {
			return f.id, 1, nil
		}
	case strings.HasPrefix(ref, "r"):
		return ix.routeStart(ctx, db, atoi(ref[1:]))
	case strings.HasPrefix(ref, "h"):
		// h<file>:<line>:<route>: a few lines above the call.
		parts := strings.Split(ref[1:], ":")
		line, _ := strconv.Atoi(parts[min(1, len(parts)-1)]) // a malformed ref reads from the top
		if f := ix.files[atoi(parts[0])]; f != nil {
			return f.id, line - 3, nil
		}
	}
	return 0, 0, nil
}

func (ix *index) routeStart(ctx context.Context, db *sql.DB, id int64) (int64, int, error) {
	r := ix.routes[id]
	if r == nil {
		return 0, 0, nil
	}
	if sym := ix.symbols[r.handler]; sym != nil {
		return sym.fileID, sym.line, nil
	}
	if ix.files[r.fileID] == nil {
		return 0, 0, nil
	}
	text, err := ix.content(ctx, db, r.fileID)
	if err != nil {
		return 0, 0, fmt.Errorf("route span %d: %w", id, err)
	}
	if sp, ok := ix.matchSpans(r.fileID, text)[id]; ok {
		return r.fileID, sp.start, nil
	}
	return r.fileID, 1, nil
}

// RouteSpan reads a route's registration lines (`instance.patch('/:id', …)`)
// by its key "<source>:<METHOD> <path>": where it is told apart from the other
// routes its handler plugin registers. ok is false when the route or its
// registration is not found.
func RouteSpan(ctx context.Context, db *sql.DB, key string) (StepSpan, bool, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return StepSpan{}, false, err
	}
	r := ix.findRoute(key)
	if r == nil || ix.files[r.fileID] == nil {
		return StepSpan{}, false, nil
	}
	f := ix.files[r.fileID]
	text, err := ix.content(ctx, db, r.fileID)
	if err != nil || text == "" {
		return StepSpan{}, false, err
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	sp, ok := ix.matchSpans(r.fileID, text)[r.id]
	if h := ix.symbols[r.handler]; !ok && h != nil && h.fileID == r.fileID && h.line > 0 {
		// a route the file's path makes (Next.js route.ts exporting POST)
		// has no registration literal: its handler is where it starts
		sp, ok = span{start: h.line, end: ix.nextSymLine(r.fileID, h.line)}, true
	}
	if !ok {
		return StepSpan{}, false, nil
	}
	start := min(max(sp.start, 1), len(lines))
	end := min(start+spanLines-1, len(lines))
	if sp.end > start {
		end = min(end, sp.end-1)
	}
	commit, err := ix.commit(ctx, db, f.sourceID)
	if err != nil {
		return StepSpan{}, false, err
	}
	return StepSpan{Source: ix.sourceName(f.sourceID), Path: f.path, Start: start, End: end, Commit: commit,
		Text: strings.Join(lines[start-1:end], "\n")}, true, nil
}

// nextSymLine is the start line of the file's first symbol after line (0
// when none): where the function starting at line ends at the latest.
func (ix *index) nextSymLine(fileID int64, line int) int {
	next := 0
	for _, sym := range ix.fileSyms[fileID] {
		if l := ix.symbols[sym].line; l > line && (next == 0 || l < next) {
			next = l
		}
	}
	return next
}

// RouteSite is where a route is registered in its file ("<source>:<METHOD>
// <path>"): its first line to the line before the next registration (End 0
// = to the end of the file). ok is false when the registration is not found
// in the text (dynamic paths, decorators). Text is left empty.
func RouteSite(ctx context.Context, db *sql.DB, routeKey string) (StepSpan, bool, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return StepSpan{}, false, err
	}
	r := ix.findRoute(routeKey)
	if r == nil || ix.files[r.fileID] == nil {
		return StepSpan{}, false, nil
	}
	sp, ok, err := ix.routeSpan(ctx, db, r)
	if err != nil || !ok {
		return StepSpan{}, false, err
	}
	f := ix.files[r.fileID]
	end := 0
	if sp.end > 0 {
		end = sp.end - 1
	}
	return StepSpan{Source: ix.sourceName(f.sourceID), Path: f.path, Start: sp.start, End: end}, true, nil
}
