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
