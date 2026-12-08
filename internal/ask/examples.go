package ask

import (
	"context"
	"database/sql"
	"path"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/history"
)

// Examples are what a first-time user can try with one click, picked from
// the workspace's own code (not generic samples): APIs the screens call the
// most ("how is POST /auth/login handled?") and files whose change matters
// (changed often lately, or holding the most rules).
type Examples struct {
	Asks    []ExampleAsk    `json:"asks"`
	Changes []ExampleChange `json:"changes"`
}

// ExampleAsk is an API to ask about; the screen words the question.
type ExampleAsk struct {
	Start   string `json:"start"` // route key
	Label   string `json:"label"` // "POST /auth/login"
	Callers int    `json:"callers"`
}

// ExampleChange is a file to see the impact of, and why it was picked.
type ExampleChange struct {
	Target string `json:"target"` // "<source>:<path>"
	Label  string `json:"label"`  // file name
	Churn  int    `json:"churn,omitempty"`
	Rules  int    `json:"rules,omitempty"`
	Window string `json:"window,omitempty"` // of Churn
}

const (
	examplesN   = 3
	minHotChurn = 3 // a file changed once is not "often"
)

// ExamplesFor picks the examples of the current snapshots.
func ExamplesFor(ctx context.Context, db *sql.DB) (Examples, error) {
	out := Examples{Asks: []ExampleAsk{}, Changes: []ExampleChange{}}
	routes, err := exampleRoutes(ctx, db)
	if err != nil {
		return out, err
	}
	seen := map[string]bool{}
	for _, h := range routes {
		res := resource(h.Label)
		if seen[res] || len(out.Asks) >= examplesN {
			continue
		}
		seen[res] = true
		out.Asks = append(out.Asks, ExampleAsk{Start: h.Key, Label: h.Label, Callers: h.Count})
	}
	hot, err := history.Hotspots(ctx, db, "90d", 50)
	if err != nil {
		return out, err
	}
	taken := map[string]bool{}
	for _, h := range hot {
		if len(out.Changes) >= examplesN {
			break
		}
		if h.Churn < minHotChurn || filerole.Of(h.Path) != filerole.Code {
			continue
		}
		t := h.Source + ":" + h.Path
		taken[t] = true
		out.Changes = append(out.Changes, ExampleChange{Target: t, Label: path.Base(h.Path), Churn: h.Churn, Window: "90d"})
	}
	if len(out.Changes) >= examplesN {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT src.name, json_extract(e.locator_json, '$.path') AS p, COUNT(DISTINCT c.id) AS n
		FROM cards c JOIN claims cl ON cl.card_id = c.id JOIN claim_evidence ce ON ce.claim_id = cl.id
		JOIN evidence e ON e.id = ce.evidence_id JOIN sources src ON src.id = e.source_id
		WHERE c.kind = 'policy' AND c.archived_at IS NULL AND c.status != 'rejected' AND e.kind = 'code_span' AND e.state = 'live'
		GROUP BY src.name, p ORDER BY n DESC, src.name, p LIMIT 20`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var source, p string
		var n int
		if err := rows.Scan(&source, &p, &n); err != nil {
			return out, err
		}
		t := source + ":" + p
		if taken[t] || len(out.Changes) >= examplesN || filerole.Of(p) != filerole.Code {
			continue
		}
		taken[t] = true
		out.Changes = append(out.Changes, ExampleChange{Target: t, Label: path.Base(p), Rules: n})
	}
	return out, rows.Err()
}

// exampleRoutes ranks the server APIs by how many user journeys (screens,
// buttons) call them — the ones a newcomer meets first — actions before
// reads; without journeys, by direct callers (flow.Search order).
func exampleRoutes(ctx context.Context, db *sql.DB) ([]flow.Hit, error) {
	hits, err := flow.Search(ctx, db, "")
	if err != nil {
		return nil, err
	}
	journeys, err := flow.Journeys(ctx, db, flow.JourneyFilter{})
	if err != nil {
		return nil, err
	}
	used := map[string]int{}
	for _, j := range journeys {
		for _, r := range j.Routes {
			used[r]++
		}
	}
	byKey := map[string]flow.Hit{}
	for _, h := range hits {
		if h.Kind == "route" {
			byKey[h.Key] = h
		}
	}
	for key, n := range used {
		h, ok := byKey[key]
		if !ok {
			source, label, _ := strings.Cut(key, ":")
			h = flow.Hit{Kind: "route", Key: key, Label: label, Source: source}
		}
		h.Count = n
		byKey[key] = h
	}
	list := make([]flow.Hit, 0, len(byKey))
	for _, h := range byKey {
		list = append(list, h)
	}
	read := func(h flow.Hit) int {
		if strings.HasPrefix(h.Label, "GET ") {
			return 1
		}
		return 0
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if read(a) != read(b) {
			return read(a) < read(b)
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Key < b.Key
	})
	return list, nil
}

// resource is the first segment of a route path ("POST /auth/login" → "auth").
func resource(label string) string {
	_, p, _ := strings.Cut(label, " ")
	p = strings.TrimPrefix(p, "/")
	first, _, _ := strings.Cut(p, "/")
	return first
}
