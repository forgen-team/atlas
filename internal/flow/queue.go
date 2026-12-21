package flow

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// A message hand-off breaks the call graph: a route puts a message on a
// queue and a function the platform runs for that queue picks it up, with
// no call between them. Two facts tie them back together without naming any
// queue: the consumer is declared as a handler in a deploy file (a yaml
// `handler: path/to/file.fn` line), and it imports the message's type, only
// the type, from the module the producer calls to send it. The functions of
// that module with callers are the senders; they stand in as the callers of
// the consumer.

// handlerLine is a deploy file naming a handler: `handler: './src/x/y.handler'`
// (serverless functions, SAM / CloudFormation Handler properties).
var handlerLine = regexp.MustCompile(`(?mi)^\s*-?\s*handler\s*:\s*['"]?\.?/?([\w@./-]+?)\.(\w+)['"]?\s*$`)

// declaredHandlers are the files a deploy file of their repository names as
// a handler (cached on the index).
func (ix *index) declaredHandlers(ctx context.Context, db *sql.DB) (map[int64]bool, error) {
	ix.handlersOnce.Do(func() {
		ix.handlers, ix.handlersErr = ix.readHandlers(ctx, db)
	})
	return ix.handlers, ix.handlersErr
}

// stemFiles are the files by path without its extension, per repository.
func (ix *index) stemFiles() map[string]int64 {
	// A declaration file can share the stem of the code it names
	// (callback.yml beside callback.ts): the file declaring functions wins,
	// then the lowest id, so the choice never depends on map order.
	byStem := map[string]int64{}
	for id, f := range ix.files {
		i := strings.LastIndex(f.path, ".")
		if i <= strings.LastIndex(f.path, "/") {
			continue
		}
		k := pathKey(f.sourceID, f.path[:i])
		if old, ok := byStem[k]; ok {
			oldCode, code := len(ix.fileSyms[old]) > 0, len(ix.fileSyms[id]) > 0
			if oldCode != code {
				if oldCode {
					continue
				}
			} else if old < id {
				continue
			}
		}
		byStem[k] = id
	}
	return byStem
}

func (ix *index) readHandlers(ctx context.Context, db *sql.DB) (map[int64]bool, error) {
	byStem := ix.stemFiles()
	rows, err := db.QueryContext(ctx, `SELECT s.source_id, b.content FROM files f JOIN snapshots s ON s.id = f.snapshot_id
		JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND f.lang = 'yaml' AND b.content LIKE '%handler%'`)
	if err != nil {
		return nil, fmt.Errorf("flow handler declarations: %w", err)
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var src, text string
		if err := rows.Scan(&src, &text); err != nil {
			return nil, err
		}
		for _, m := range handlerLine.FindAllStringSubmatch(text, -1) {
			if id, ok := byStem[pathKey(src, m[1])]; ok {
				out[id] = true
			}
		}
	}
	return out, rows.Err()
}

// typeOnlyImports are the files one file imports only types from.
func typeOnlyImports(ctx context.Context, db *sql.DB, fileID int64) ([]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT to_file, COALESCE(detail_json, '') FROM edges WHERE from_file = ? AND kind = 'import' AND to_file IS NOT NULL ORDER BY to_file`, fileID)
	if err != nil {
		return nil, fmt.Errorf("flow type imports: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var to int64
		var detail string
		if err := rows.Scan(&to, &detail); err != nil {
			return nil, err
		}
		var d struct {
			TypeOnly bool `json:"typeOnly"`
		}
		if json.Unmarshal([]byte(detail), &d) == nil && d.TypeOnly {
			out = append(out, to)
		}
	}
	return out, rows.Err()
}

// messageModules are the modules a declared handler file receives its
// messages from (see above): the ones it imports only types from and calls
// nothing of. None when it hands its messages on to another declared handler
// (a dead-letter reprocessor: the messages are that one's).
func (ix *index) messageModules(ctx context.Context, db *sql.DB, handlers map[int64]bool, fileID int64) ([]int64, error) {
	if !handlers[fileID] {
		return nil, nil
	}
	for other := range handlers {
		if other != fileID && ix.callsFile(fileID, other) {
			return nil, nil
		}
	}
	mods, err := typeOnlyImports(ctx, db, fileID)
	if err != nil {
		return nil, err
	}
	out := mods[:0]
	for _, mod := range mods {
		if mod != fileID && ix.files[mod] != nil && !ix.callsFile(fileID, mod) {
			out = append(out, mod)
		}
	}
	return out, nil
}

// messageSenders are the functions handing a declared handler its messages:
// the functions of its message modules other files call. Nil unless sym is
// a function nobody calls.
func (ix *index) messageSenders(ctx context.Context, db *sql.DB, sym int64, up map[int64][]int64) ([]int64, error) {
	s := ix.symbols[sym]
	if s == nil || len(up[sym]) > 0 {
		return nil, nil
	}
	ev, err := ix.eventHandoffs(ctx, db)
	if err != nil {
		return nil, err
	}
	if out := ev.eventSenders(ix, s.fileID); len(out) > 0 {
		return out, nil
	}
	handlers, err := ix.declaredHandlers(ctx, db)
	if err != nil {
		return nil, err
	}
	mods, err := ix.messageModules(ctx, db, handlers, s.fileID)
	if err != nil {
		return nil, err
	}
	var out []int64
	for _, mod := range mods {
		for _, id := range ix.fileSyms[mod] {
			f := ix.symbols[id]
			if f.kind != "function" && f.kind != "method" || len(up[id]) > ruleFanIn {
				continue // shared plumbing (a schema helper everyone calls) sends nothing
			}
			for _, c := range up[id] {
				if cs := ix.symbols[c]; cs != nil && cs.fileID != s.fileID {
					out = append(out, id)
					break
				}
			}
		}
	}
	if len(out) > 0 {
		return out, nil
	}
	if len(mods) == 0 {
		mods = ix.typeModules(s.fileID)
	}
	return ix.typeSenders(handlers, s.fileID, mods, up), nil
}

// typeModules are the files of a handler's own module (its top two folders)
// it imports that declare types only: where its message's type lives when
// the import does not say it is a type.
func (ix *index) typeModules(fileID int64) []int64 {
	own := moduleDir(ix.files[fileID].path)
	var out []int64
	for _, to := range ix.fileImports[fileID] {
		f := ix.files[to]
		if f == nil || to == fileID || own == "" || moduleDir(f.path) != own || len(ix.fileSyms[to]) == 0 {
			continue
		}
		types := true
		for _, id := range ix.fileSyms[to] {
			if k := ix.symbols[id].kind; k != "type" && k != "interface" {
				types = false
				break
			}
		}
		if types {
			out = append(out, to)
		}
	}
	return out
}

// moduleDir is a path's top two folders ("src/billing/services/x.ts" →
// "src/billing"), "" when it has fewer.
func moduleDir(p string) string {
	parts := strings.Split(p, "/")
	if len(parts) < 3 {
		return ""
	}
	return parts[0] + "/" + parts[1]
}

// typeSenders stand in for the senders when the message modules hold only
// the message's type (no function to call): the other declared handlers of
// the consumer's own module (its top two folders) importing it (a scheduler
// putting the payload on the queue its consumer reads), by their entries
// (the functions and constants nobody calls). A type more than
// typeSenderMax other handlers import is a shared model, not one message.
func (ix *index) typeSenders(handlers map[int64]bool, consumer int64, mods []int64, up map[int64][]int64) []int64 {
	own := moduleDir(ix.files[consumer].path)
	var out []int64
	for _, mod := range mods {
		var producers []int64
		shared := false
		for h := range handlers {
			if h == consumer || !slices.Contains(ix.fileImports[h], mod) {
				continue
			}
			if moduleDir(ix.files[h].path) != own || len(producers) >= typeSenderMax {
				shared = true
				break
			}
			producers = append(producers, h)
		}
		if shared || own == "" {
			continue
		}
		for _, h := range producers {
			for _, id := range ix.fileSyms[h] {
				f := ix.symbols[id]
				if len(up[id]) == 0 && (f.kind == "function" || f.kind == "method" || f.kind == "const") {
					out = append(out, id)
				}
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// typeSenderMax is how many other declared handlers may import a message's
// type for them to be taken as its senders.
const typeSenderMax = 2

// consumerFiles is how many files a consumer place lists its calls passing into.
const consumerFiles = 4

// Consumers are the declared handlers receiving the messages a chain sends
// (the other way round from messageSenders): the chain's functions, or the
// functions they call, are in a handler's message module. One place per
// handler, its entry (a function or a wrapped constant nobody calls) with
// the files of other modules it calls, limit at most.
func Consumers(ctx context.Context, db *sql.DB, tr Trace, limit int) ([]Place, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	_, onChain := chainMain(tr)
	up := ix.reverseCalls()
	sends := map[int64]string{} // files the chain calls into → the function called there
	chainFiles := map[int64]bool{}
	for sym := range onChain {
		s := ix.symbols[sym]
		if s == nil {
			continue
		}
		chainFiles[s.fileID] = true
		for _, c := range append([]int64{sym}, ix.calls[sym]...) {
			if cs := ix.symbols[c]; cs != nil && sends[cs.fileID] == "" && len(up[c]) <= ruleFanIn {
				sends[cs.fileID] = symLabel(cs)
			}
		}
	}
	if len(sends) == 0 {
		return nil, nil
	}
	handlers, err := ix.declaredHandlers(ctx, db)
	if err != nil {
		return nil, err
	}
	ev, err := ix.eventHandoffs(ctx, db)
	if err != nil {
		return nil, err
	}
	published := map[int64]string{} // handler file → a detail type the chain publishes to it
	for sym := range onChain {
		// the chain's functions, those they call, and those a helper of
		// theirs few call calls (sendRecordUpdateEvents → sendRecordHistoryEvent
		// → publishRecordHistoryEvent)
		callees := append([]int64{sym}, ix.calls[sym]...)
		for _, c := range ix.calls[sym] {
			if len(up[c]) <= ruleFanIn {
				callees = append(callees, ix.calls[c]...)
			}
		}
		for _, c := range callees {
			for _, t := range ev.sends[c] {
				for _, h := range ev.receivers[t] {
					if published[h] == "" || t < published[h] {
						published[h] = t
					}
				}
			}
		}
	}
	files := make([]int64, 0, len(handlers))
	for id := range handlers {
		if !chainFiles[id] {
			files = append(files, id)
		}
	}
	for id := range published {
		if !handlers[id] && !chainFiles[id] {
			files = append(files, id)
		}
	}
	chainSources := map[string]bool{}
	for id := range chainFiles {
		if f := ix.files[id]; f != nil {
			chainSources[f.sourceID] = true
		}
	}
	// the chain's own repository's consumers first (what the system does
	// next with it), then the others', each by path
	slices.SortFunc(files, func(a, b int64) int {
		fa, fb := ix.files[a], ix.files[b]
		return cmp.Or(cmpBool(chainSources[fb.sourceID], chainSources[fa.sourceID]), strings.Compare(fa.path, fb.path))
	})
	var out []Place
	for _, h := range files {
		if len(out) >= limit {
			break
		}
		via := published[h]
		mods, err := ix.messageModules(ctx, db, handlers, h)
		if err != nil {
			return nil, err
		}
		for _, mod := range mods {
			if via != "" {
				break
			}
			if sends[mod] != "" {
				via = sends[mod]
				break
			}
		}
		if via == "" {
			continue
		}
		var entry *symbol
		var through []Hop
		for _, id := range ix.fileSyms[h] {
			s := ix.symbols[id]
			switch {
			case len(up[id]) > 0:
			case s.kind == "function" || s.kind == "method":
				if entry == nil || entry.kind == "const" {
					entry = s
				}
			case s.kind == "const" && entry == nil:
				entry = s
			}
			for _, c := range ix.calls[id] {
				cs := ix.symbols[c]
				if cs == nil || cs.fileID == h || len(up[c]) > ruleFanIn || len(through) >= consumerFiles {
					continue
				}
				if p := ix.files[cs.fileID].path; !slices.ContainsFunc(through, func(h Hop) bool { return h.Path == p }) {
					through = append(through, Hop{Path: p, Label: symLabel(cs), Line: cs.line})
				}
			}
		}
		f := ix.files[h]
		pl := Place{Label: fileName(f.path), Source: ix.sourceName(f.sourceID), Path: f.path, Via: via, Through: through}
		if entry != nil {
			pl.Label, pl.Line = symLabel(entry), entry.line
		}
		out = append(out, pl)
	}
	return out, nil
}

// cmpBool orders false before true.
func cmpBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

// callsFile reports whether a function of one file calls a function of another.
func (ix *index) callsFile(from, to int64) bool {
	for _, id := range ix.fileSyms[from] {
		for _, c := range ix.calls[id] {
			if cs := ix.symbols[c]; cs != nil && cs.fileID == to {
				return true
			}
		}
	}
	return false
}
