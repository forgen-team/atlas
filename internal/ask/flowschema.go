package ask

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/flow"
)

// maxSchemaLines bounds the request schema taken into the pack: a create
// API's body with its comments ("결제목록 … 공제금액") runs longer than a
// function the chain quotes, and it is the answer to "what does it take".
const maxSchemaLines = 60

// schemaLine is a route option naming its request schema:
// "schema: receiptsSchemas.createReceiptsV2," or "body: CreateOrderBody,".
var schemaLine = regexp.MustCompile(`^\s*(?:schema|body|querystring|params)\s*:\s*([\p{L}_$][\p{L}\p{N}_$]*)(?:\.([\p{L}_$][\p{L}\p{N}_$]*))?\s*,?\s*$`)

// schemaItems adds the request schemas the chain's route code names (often in
// a shared package another repository pins: utilities' receiptsSchemas). The
// call chain does not reach them, they are values the framework validates
// the request with, yet they are what the API takes.
func (s searcher) schemaItems(ctx context.Context, items *[]Item, byPlace map[string]int, snaps map[string]string, spans map[string]flow.StepSpan, steps []flow.Step, maxItems int, matched []string) error {
	for _, st := range steps {
		sp, ok := spans[st.ID]
		if !ok || snaps[sp.Source] == "" {
			continue
		}
		snap := snaps[sp.Source]
		lines, err := s.stepLines(ctx, snap, sp)
		if err != nil {
			return err
		}
		if st.Kind == "route" {
			// a route step reads from its handler plugin; its own options
			// (schema: …) sit under its registration further down the file
			opts, err := s.routeOptions(ctx, snap, st.Source+":"+st.Label)
			if err != nil {
				return err
			}
			lines = append(opts, lines...)
		}
		for _, line := range lines {
			m := schemaLine.FindStringSubmatch(line)
			if m == nil || len(*items) >= maxItems {
				continue
			}
			sym, err := s.importedSymbol(ctx, snap, sp.Path, m[1])
			if errors.Is(err, evidence.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			if err := s.schemaItem(ctx, items, byPlace, snap, sym, m[2], matched); err != nil {
				return err
			}
		}
	}
	return nil
}

// requestTypeItems are the request types the chain's handler takes
// (`update(@Body() dto: UpdateDto)`): the fields the request sends and the
// checks they get, up to maxItems in all.
func (s searcher) requestTypeItems(ctx context.Context, items *[]Item, byPlace map[string]int, snaps map[string]string, steps []flow.Step, maxItems int, matched []string) error {
	types, err := flow.StepRequestTypes(ctx, s.db, steps, flowTypeItems)
	if err != nil {
		return err
	}
	for _, t := range types {
		snap := snaps[t.Source]
		if snap == "" || len(*items) >= maxItems {
			continue
		}
		sym, err := evidence.FindSymbol(ctx, s.db, snap, t.Symbol)
		if errors.Is(err, evidence.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if err := s.schemaItem(ctx, items, byPlace, snap, sym, "", matched); err != nil {
			return err
		}
	}
	return nil
}

// maxOptionLines bounds the lines read after a route's registration for its
// options: a permission block and the schema come before the handler.
const maxOptionLines = 40

// routeOptions are the lines of a route's registration (`instance.post(path,
// { config…, schema: … }, async (request…`) up to where its handler starts.
func (s searcher) routeOptions(ctx context.Context, snap, key string) ([]string, error) {
	sp, ok, err := flow.RouteSpan(ctx, s.db, key)
	if err != nil || !ok {
		return nil, err
	}
	content, err := evidence.FileContent(ctx, s.db, snap, sp.Path)
	if errors.Is(err, evidence.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	lines := strings.Split(content, "\n")
	var out []string
	for i := max(sp.Start, 1); i <= min(sp.Start+maxOptionLines, len(lines)); i++ {
		l := lines[i-1]
		if i > sp.Start && handlerStart.MatchString(l) {
			break
		}
		out = append(out, l)
	}
	return out, nil
}

// handlerStart is the line a route's handler function begins on.
var handlerStart = regexp.MustCompile(`^\s*(?:async\s*)?(?:function\b|\([^)]*\)\s*(?::[^=]*)?=>)`)

// stepLines is the code of a step as the pack quotes it: its span, or the
// whole function holding it when that is short (the route's options sit
// below the lines the trace points at).
func (s searcher) stepLines(ctx context.Context, snap string, sp flow.StepSpan) ([]string, error) {
	content, err := evidence.FileContent(ctx, s.db, snap, sp.Path)
	if errors.Is(err, evidence.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	start, end := sp.Start, sp.End
	sym, err := evidence.SymbolAt(ctx, s.db, snap, sp.Path, sp.Start)
	switch {
	case err == nil && sym.EndLine-sym.StartLine < maxSpanLines && sym.StartLine >= sp.Start-2:
		start, end = sym.StartLine, sym.EndLine
	case err != nil && !errors.Is(err, evidence.ErrNotFound):
		return nil, err
	}
	lines := strings.Split(content, "\n")
	start, end = max(start, 1), min(end, len(lines))
	if start > end {
		return nil, nil
	}
	return lines[start-1 : end], nil
}

// importedSymbol finds the symbol name stands for in path: one of its own, or
// one a static import of the file brings in.
func (s searcher) importedSymbol(ctx context.Context, snap, path, name string) (evidence.Symbol, error) {
	sym, err := evidence.FindSymbol(ctx, s.db, snap, path+"#"+name)
	if !errors.Is(err, evidence.ErrNotFound) {
		return sym, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT COALESCE(e.detail_json, '') FROM edges e JOIN files f ON f.id = e.from_file
		WHERE f.snapshot_id = ? AND f.path = ? AND e.kind = 'import' ORDER BY e.id`, snap, path)
	if err != nil {
		return evidence.Symbol{}, err
	}
	var symbols []string
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return evidence.Symbol{}, err
		}
		var d struct {
			Symbols []string `json:"symbols"`
		}
		if json.Unmarshal([]byte(raw), &d) == nil {
			symbols = append(symbols, d.Symbols...)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return evidence.Symbol{}, err
	}
	for _, sp := range symbols {
		if strings.HasSuffix(sp, "#"+name) {
			return evidence.FindSymbol(ctx, s.db, snap, sp)
		}
	}
	return evidence.Symbol{}, evidence.ErrNotFound
}

// schemaItem adds sym (or its property prop: createReceiptsV2 of receiptsSchemas).
func (s searcher) schemaItem(ctx context.Context, items *[]Item, byPlace map[string]int, snap string, sym evidence.Symbol, prop string, matched []string) error {
	start, end := sym.StartLine, sym.EndLine
	if prop != "" {
		content, err := evidence.FileContent(ctx, s.db, snap, sym.Path)
		if errors.Is(err, evidence.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		ps, pe, ok := propertySpan(strings.Split(content, "\n"), sym.StartLine, sym.EndLine, prop)
		if !ok {
			return nil
		}
		start, end = ps, pe
	}
	end = min(end, start+maxSchemaLines-1)
	place := snap + ":" + sym.Path + ":" + strconv.Itoa(start)
	if _, ok := byPlace[place]; ok {
		return nil
	}
	ev, ok, err := s.codeSpan(ctx, snap, sym.Path, start, end, sym.SymbolPath)
	if err != nil || !ok {
		return err
	}
	byPlace[place] = len(*items)
	*items = append(*items, Item{Source: SourceFlow, Score: flowScore - len(*items), Matched: matched, Evidence: ev})
	return nil
}

// propertySpan finds "prop: …" among the lines start..end (1-based) of an
// object literal: from its line to the line before the next key at its
// indentation, or before the object closes.
func propertySpan(lines []string, start, end int, prop string) (int, int, bool) {
	key := regexp.MustCompile(`^(\s*)['"]?` + regexp.QuoteMeta(prop) + `['"]?\s*[:(]`)
	end = min(end, len(lines))
	for i := max(start, 1); i <= end; i++ {
		m := key.FindStringSubmatch(lines[i-1])
		if m == nil {
			continue
		}
		indent := len(m[1])
		for j := i + 1; j <= end; j++ {
			l := lines[j-1]
			t := strings.TrimSpace(l)
			if t == "" {
				continue
			}
			in := len(l) - len(strings.TrimLeft(l, " \t"))
			if in < indent || (in == indent && !strings.HasPrefix(t, "}") && !strings.HasPrefix(t, ")") && !strings.HasPrefix(t, "]")) {
				return i, lastFilled(lines, i, j-1), true
			}
		}
		return i, end, true
	}
	return 0, 0, false
}

// lastFilled steps back over blank lines ending a span.
func lastFilled(lines []string, start, end int) int {
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return end
}
