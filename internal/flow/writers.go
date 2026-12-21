package flow

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strings"
	"unicode/utf8"
)

// A question about a business thing ("견적 입력할 때") often names it by a
// word no table has whole: the tables are kinds of it (수리견적, 도장견적,
// 약속견적 …), and the API paths say it in English words several features
// share. The kind the code reads and writes most stands for the thing, and
// the API storing it is the one whose chain writes that table, the one most
// screens call first.

// Subject table limits [실측 — F4·I4 정답 대조로 정함, 2026-12-14: 수리견적 262
// files, 도장견적 62].
const (
	// subjectLead: the kind used by this many times the files of the next.
	subjectLead = 2
	// subjectMinFiles: and by this many files at least.
	subjectMinFiles = 5
	// writerHops: calls climbed from a function writing the table to the
	// functions an API calls.
	writerHops = 4
)

// SubjectTable is the table standing for one of words when no table has a
// word's whole name: of the tables whose name ends with a word (수리견적 for
// "견적" — a Korean compound names a kind of its last part), the one read
// or written by the most files, when it leads the next one clearly, and
// the word it stands for. "" when a table has a word's whole name (the
// names say which) or none leads.
func SubjectTable(ctx context.Context, db *sql.DB, words []string) (table, word string, err error) {
	ix, err := load(ctx, db)
	if err != nil {
		return "", "", err
	}
	table, word = ix.subjectTable(words)
	return table, word, nil
}

func (ix *index) subjectTable(words []string) (string, string) {
	var kinds []string
	seen := map[string]bool{}
	wordOf := map[string]string{}
	for _, key := range sortedKeys(ix.tables) {
		_, name, _ := strings.Cut(key, "\x00")
		n := strings.ToLower(name)
		for _, w := range words {
			w = strings.ToLower(w)
			if utf8.RuneCountInString(w) < 2 {
				continue
			}
			if n == w {
				return "", ""
			}
			if strings.HasSuffix(n, w) && !seen[name] {
				seen[name] = true
				kinds = append(kinds, name)
				wordOf[name] = w
			}
		}
	}
	if len(kinds) == 0 {
		return "", ""
	}
	files := ix.tableFileCounts()
	slices.SortStableFunc(kinds, func(a, b string) int { return cmp.Compare(files[b], files[a]) })
	top := files[kinds[0]]
	if top < subjectMinFiles || len(kinds) > 1 && top < subjectLead*files[kinds[1]] {
		return "", ""
	}
	return kinds[0], wordOf[kinds[0]]
}

// tableFileCounts is, per table name, the files reading or writing it.
func (ix *index) tableFileCounts() map[string]int {
	out := map[string]int{}
	for _, list := range ix.dbByFile {
		seen := map[string]bool{}
		for _, d := range list {
			if !seen[d.table] {
				seen[d.table] = true
				out[d.table]++
			}
		}
	}
	return out
}

type tableWriter struct {
	r   *route
	key string
}

// orderWriters: the most called first, then by key — DELETE routes last:
// they mark or remove the rows, they are not how the rows get stored.
func orderWriters(list []tableWriter) {
	del := func(w tableWriter) int {
		if strings.EqualFold(w.r.method, "DELETE") {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(list, func(a, b tableWriter) int {
		return cmp.Or(cmp.Compare(del(a), del(b)), cmp.Compare(b.r.callers, a.r.callers), cmp.Compare(a.key, b.key))
	})
}

// TableWriters are the server APIs whose handler, or a function it calls
// within writerHops calls, inserts or updates rows of table: the ways the
// table's rows get stored, the most called (http callers) first, then by key.
func TableWriters(ctx context.Context, db *sql.DB, table string) ([]Seed, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	// the functions reaching a write of table, climbing from the writers
	reach := map[int64]bool{}
	var frontier []int64
	for sym, list := range ix.dbBySym {
		for _, d := range list {
			if d.table == table && (d.op == "insert" || d.op == "update" || d.op == "merge") {
				reach[sym] = true
				frontier = append(frontier, sym)
				break
			}
		}
	}
	up := ix.reverseCalls()
	for hop := 0; hop < writerHops && len(frontier) > 0; hop++ {
		var next []int64
		for _, s := range frontier {
			for _, c := range up[s] {
				if !reach[c] {
					reach[c] = true
					next = append(next, c)
				}
			}
		}
		frontier = next
	}
	var list []tableWriter
	for _, id := range sortedIDs(ix.routes) {
		r := ix.routes[id]
		f := ix.files[r.fileID]
		if !r.server || f == nil || r.handler == 0 || !reach[r.handler] {
			continue
		}
		calls, whole, err := ix.routeCalls(ctx, db, r)
		if err != nil {
			return nil, err
		}
		writes := false
		if whole {
			for _, d := range ix.dbBySym[r.handler] {
				writes = writes || d.table == table && (d.op == "insert" || d.op == "update" || d.op == "merge")
			}
		}
		for _, c := range calls {
			writes = writes || reach[c.sym]
		}
		if writes {
			list = append(list, tableWriter{r: r, key: ix.routeKey(r)})
		}
	}
	orderWriters(list)
	out := make([]Seed, 0, len(list))
	for _, w := range list {
		f := ix.files[w.r.fileID]
		target := ix.fileKey(f)
		if h := ix.symbols[w.r.handler]; h != nil && h.fileID == w.r.fileID {
			target = ix.sourceName(f.sourceID) + ":" + h.path
		}
		out = append(out, Seed{Kind: SeedAPI, Target: target, FileID: w.r.fileID, Label: routeLabel(w.r), Via: ViaWord, Matched: []string{table}})
	}
	return out, nil
}
