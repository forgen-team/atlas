package ask

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
)

// Per-source limits: how many rows a query may return before scoring, and
// how many scored candidates a source offers to the round-robin.
const (
	ftsRowsPerQuery = 40
	likeRows        = 5000
	offerPerSource  = 15
	maxSpanLines    = 40
)

type searcher struct {
	db        *sql.DB
	ws        string
	concepts  []Concept
	snapshots []string
	question  string
	impact    bool           // an impact question (IntentImpact)
	llm       *egress.Client // picks the flow's start point; nil keeps the scored order
}

func (s searcher) search(ctx context.Context, source string) ([]Item, error) {
	switch source {
	case SourceCard:
		return s.cards(ctx)
	case SourceSymbol:
		return s.structure(ctx)
	case SourceCode:
		return s.code(ctx)
	case SourceMeaning:
		return s.meaning(ctx)
	case SourceItem:
		return s.items(ctx)
	}
	return nil, errors.New("unknown source " + source)
}

// allTerms lists every term of every concept.
func (s searcher) allTerms() []string {
	var out []string
	for _, c := range s.concepts {
		out = append(out, c.Terms...)
	}
	return uniqueSorted(out)
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func likeArg(t string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(t) + "%"
}

// likeAny builds "(col LIKE ? OR …)" over terms for each column.
func likeAny(cols []string, terms []string) (string, []any) {
	var parts []string
	var args []any
	for _, t := range terms {
		for _, c := range cols {
			parts = append(parts, c+` LIKE ? ESCAPE '\'`)
			args = append(args, likeArg(t))
		}
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

func (s searcher) inSnapshots() (string, []any) {
	args := make([]any, len(s.snapshots))
	for i, id := range s.snapshots {
		args[i] = id
	}
	return "f.snapshot_id IN (" + placeholders(len(args)) + ")", args
}

// top keeps the best n items by score (then place).
func top(list []Item, n int) []Item {
	sortItems(list)
	if len(list) > n {
		return list[:n]
	}
	return list
}

// codeSpan builds code evidence, or reports ok=false when the range is not in the file.
func (s searcher) codeSpan(ctx context.Context, snapshotID, path string, start, end int, symbolPath string) (evidence.Evidence, bool, error) {
	content, err := evidence.FileContent(ctx, s.db, snapshotID, path)
	if errors.Is(err, evidence.ErrNotFound) {
		return evidence.Evidence{}, false, nil
	}
	if err != nil {
		return evidence.Evidence{}, false, err
	}
	n := lineCount(content)
	if start < 1 || start > n {
		return evidence.Evidence{}, false, nil
	}
	end = min(max(end, start), n)
	ev, err := evidence.CodeSpan(ctx, s.db, s.ws, snapshotID, path, start, end, symbolPath)
	if errors.Is(err, evidence.ErrNotFound) {
		return evidence.Evidence{}, false, nil
	}
	return ev, err == nil, err
}

// lineCount counts lines the way evidence.Lines does.
func lineCount(content string) int {
	return strings.Count(strings.TrimSuffix(content, "\n"), "\n") + 1
}
