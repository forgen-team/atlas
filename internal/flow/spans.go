package flow

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// span is the lines of one route registration in its file: [start, end),
// end 0 = to the end of the file.
type span struct{ start, end int }

func (s span) has(line int) bool { return line >= s.start && (s.end == 0 || line < s.end) }

// regSite matches a router registration with a literal path, such as
// `instance.post('/token', …)` or `app.get(\n  '/items/:id',` (the literal
// may be on the next line).
var regSite = regexp.MustCompile(`\.(get|post|put|patch|delete|head|options|all)\s*\(\s*['"` + "`" + `]([^'"` + "`" + `\n]*)['"` + "`" + `]`)

// memberCall matches `x.name(` — a method call the extractor does not
// resolve (instance members such as service.postToken()).
var memberCall = regexp.MustCompile(`\b[A-Za-z_$][\w$]*\.([A-Za-z_$][\w$]*)\s*\(`)

type site struct {
	method, lit string
	line        int
}

// routeSpan returns the registration lines of a route, read from its file
// (cached per file). ok is false when the route was not found in the text
// (dynamic paths, decorators): callers then fall back to the whole handler.
func (ix *index) routeSpan(ctx context.Context, db *sql.DB, r *route) (span, bool, error) {
	ix.spanMu.Lock()
	defer ix.spanMu.Unlock()
	spans, ok := ix.spans[r.fileID]
	if !ok {
		text, err := ix.content(ctx, db, r.fileID)
		if err != nil {
			return span{}, false, err
		}
		spans = ix.matchSpans(r.fileID, text)
		ix.spans[r.fileID] = spans
	}
	s, ok := spans[r.id]
	return s, ok, nil
}

func (ix *index) content(ctx context.Context, db *sql.DB, fileID int64) (string, error) {
	var text string
	err := db.QueryRowContext(ctx, `SELECT content FROM file_blobs WHERE content_hash = ?`, ix.files[fileID].hash).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("flow file text %d: %w", fileID, err)
	}
	return text, nil
}

// matchSpans pairs the file's routes (in id order = extraction order =
// source order) with its registration sites: the next site with the same
// method whose literal ends the route path. A span runs to the next site.
func (ix *index) matchSpans(fileID int64, text string) map[int64]span {
	var sites []site
	for _, m := range regSite.FindAllStringSubmatchIndex(text, -1) {
		sites = append(sites, site{method: strings.ToUpper(text[m[2]:m[3]]), lit: text[m[4]:m[5]], line: 1 + strings.Count(text[:m[0]], "\n")})
	}
	out := map[int64]span{}
	next := 0
	for _, id := range ix.fileRoutes[fileID] {
		r := ix.routes[id]
		for i := next; i < len(sites); i++ {
			s := sites[i]
			if (s.method == r.method || s.method == "ALL") && pathEndsWith(r.path, s.lit) {
				end := 0
				if i+1 < len(sites) {
					end = sites[i+1].line
				}
				out[id] = span{s.line, end}
				next = i + 1
				break
			}
		}
	}
	return out
}

// pathEndsWith reports whether a route path ends with a registration
// literal ("/" and "" match any path).
func pathEndsWith(p, lit string) bool {
	lit = strings.TrimSuffix(lit, "/")
	return lit == "" || strings.HasSuffix(strings.TrimSuffix(p, "/"), lit)
}

// spanCall is one function a route reaches directly.
type spanCall struct {
	sym    int64
	byName bool // matched by method name in the route's text, not by the extractor
}

// routeCalls returns the functions a route's handler calls. With a span:
// the resolved calls made on its lines plus member calls in its text matched
// by name to methods of the files the route file imports. Without one: every
// call of the handler symbol (whole = true).
func (ix *index) routeCalls(ctx context.Context, db *sql.DB, r *route) (calls []spanCall, whole bool, err error) {
	sp, ok, err := ix.routeSpan(ctx, db, r)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		for _, to := range ix.calls[r.handler] {
			calls = append(calls, spanCall{sym: to})
		}
		return calls, r.handler != 0, nil
	}
	seen := map[int64]bool{}
	for _, sym := range ix.fileSyms[r.fileID] {
		for _, cs := range ix.callSites[sym] {
			if sp.has(cs.line) && !seen[cs.to] {
				seen[cs.to] = true
				calls = append(calls, spanCall{sym: cs.to})
			}
		}
	}
	text, err := ix.content(ctx, db, r.fileID)
	if err != nil {
		return nil, false, err
	}
	lines := strings.Split(text, "\n")
	end := len(lines)
	if sp.end > 0 {
		end = min(end, sp.end-1)
	}
	body := strings.Join(lines[min(sp.start-1, end):end], "\n")
	targets := ix.importTargets(r.fileID)
	for _, m := range memberCall.FindAllStringSubmatch(body, -1) {
		for _, to := range ix.methodsNamed(targets, m[1]) {
			if !seen[to] {
				seen[to] = true
				calls = append(calls, spanCall{sym: to, byName: true})
			}
		}
	}
	slices.SortStableFunc(calls, func(a, b spanCall) int { return cmp.Compare(a.sym, b.sym) })
	return calls, false, nil
}

// importTargets are the files a file imports plus the files of the
// functions it calls (a class it constructs), sorted.
func (ix *index) importTargets(fileID int64) []int64 {
	set := map[int64]bool{}
	for _, to := range ix.fileImports[fileID] {
		set[to] = true
	}
	for _, sym := range ix.fileSyms[fileID] {
		for _, to := range ix.calls[sym] {
			set[ix.symbols[to].fileID] = true
		}
	}
	out := make([]int64, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// methodsNamed returns the methods (kind method) named name in the files.
func (ix *index) methodsNamed(files []int64, name string) []int64 {
	var out []int64
	for _, f := range files {
		for _, id := range ix.methods[f][name] {
			if ix.symbols[id].kind == "method" {
				out = append(out, id)
			}
		}
	}
	return out
}
