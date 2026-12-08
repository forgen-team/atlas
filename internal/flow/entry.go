package flow

import (
	"context"
	"database/sql"
	"fmt"
)

// entryHops is how far the calls of an entry are followed for its rules.
const entryHops = 3

// EntryInfo is a feature entry point (기능 시작점, atlas.md §2-3 `entry`):
// a screen file or an API route, with where it lives and the policy cards
// on the code it reaches.
type EntryInfo struct {
	Kind      string   `json:"kind"`  // file | route
	Key       string   `json:"key"`   // trace key ("<source>:<path>" | "<source>:<METHOD> <path>")
	Label     string   `json:"label"` // file name | "METHOD path"
	Source    string   `json:"source"`
	File      string   `json:"file"`    // path of the file (route: the file that registers it)
	FileKey   string   `json:"fileKey"` // file target / impact input "<source>:<path>"
	Handler   string   `json:"handler,omitempty"`
	Screen    bool     `json:"screen,omitempty"`
	Calls     int      `json:"calls"` // http calls the file makes (file) · callers of the route (route)
	Component *ItemRef `json:"component"`
	Area      *ItemRef `json:"area"`
	// CardIDs are the policy cards on the entry's symbols and on what they
	// reach within entryHops calls (a screen through its http calls), sorted.
	CardIDs []string `json:"-"`
}

// ItemRef names a component or an area.
type ItemRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Entry reads one entry point; exactly one of fileKey and routeKey is given.
func Entry(ctx context.Context, db *sql.DB, fileKey, routeKey string) (EntryInfo, error) {
	if (fileKey == "") == (routeKey == "") {
		return EntryInfo{}, ErrBadInput
	}
	ix, err := load(ctx, db)
	if err != nil {
		return EntryInfo{}, err
	}
	pol, err := loadPolicies(ctx, db)
	if err != nil {
		return EntryInfo{}, err
	}
	var e EntryInfo
	var starts []int64
	if fileKey != "" {
		f := ix.findFile(fileKey)
		if f == nil {
			return EntryInfo{}, fmt.Errorf("file %s: %w", fileKey, ErrNotFound)
		}
		e = ix.entryOf(f)
		e.Kind, e.Key, e.Label = "file", ix.fileKey(f), fileName(f.path)
		e.Screen, e.Calls = ix.isScreen(f.id) && ix.role(f.sourceID) == "fe", len(ix.httpByFile[f.id])
		starts = ix.fileSyms[f.id]
	} else {
		r := ix.findRoute(routeKey)
		if r == nil {
			return EntryInfo{}, fmt.Errorf("route %s: %w", routeKey, ErrNotFound)
		}
		e = ix.entryOf(ix.files[r.fileID])
		e.Kind, e.Key, e.Label, e.Calls = "route", ix.routeKey(r), routeLabel(r), r.callers
		if s := ix.symbols[r.handler]; s != nil {
			e.Handler, starts = symLabel(s), []int64{r.handler}
		}
	}
	set := cardSet{}
	for _, s := range ix.reach(starts, entryHops) {
		ix.symCards(pol, set, s)
	}
	e.CardIDs = sortedKeys(set)
	return e, nil
}

// entryOf fills where a file lives: source, path, component and area.
func (ix *index) entryOf(f *file) EntryInfo {
	e := EntryInfo{Source: ix.sourceName(f.sourceID), File: f.path, FileKey: ix.fileKey(f)}
	if c := ix.comps[f.comp]; c != nil {
		e.Component = &ItemRef{ID: c.id, Name: c.name}
		if a := ix.areas[c.areaID]; a != nil {
			e.Area = &ItemRef{ID: a.id, Name: a.name}
		}
	}
	return e
}

// reach returns the start symbols and what they reach within hops: calls,
// and http calls through to the handler of the route they call.
func (ix *index) reach(starts []int64, hops int) []int64 {
	seen := map[int64]bool{}
	var out []int64
	frontier := starts
	for hop := 0; hop <= hops && len(frontier) > 0 && len(seen) < reachCap; hop++ {
		var next []int64
		for _, s := range frontier {
			if seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
			next = append(next, ix.calls[s]...)
			for _, h := range ix.httpBySym[s] {
				if r := ix.routes[h.route]; r != nil && r.handler != 0 {
					next = append(next, r.handler)
				}
			}
		}
		frontier = next
	}
	return out
}
