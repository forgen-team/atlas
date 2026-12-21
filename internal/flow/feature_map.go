package flow

import (
	"path"
	"slices"
	"sort"
	"strings"
)

// FeatureMap is the map of business groups and how the code ties them: only
// ties the code shows, each with what shows it.
//
//   - table: a feature writes a table a feature of another place reads
//     without writing it (the hand-off the work order also uses).
//   - screen: a screen calls the APIs of features of other groups. The
//     screen belongs where most of its calls go.
//   - event: a function publishes an event a deploy file runs a handler on.
//     A handler is no feature; it belongs where the features of its folder
//     are.
//
// Tables read in many groups (the patient, the clinic) tie everything to
// everything: they are listed apart (Shared), not drawn.
type FeatureMap struct {
	Groups []MapGroup    `json:"groups"`
	Links  []MapLink     `json:"links"`
	Shared []SharedTable `json:"shared"`
}

// MapGroup is a business group on the map.
type MapGroup struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"` // its features
}

// MapLink is one tie the code shows. From and To are feature ids; an event's
// end may be no feature ("": a handler, a service of no API) — its file
// names it then.
type MapLink struct {
	Kind      string `json:"kind"` // table | screen | event
	From      string `json:"from"`
	To        string `json:"to,omitempty"`
	FromGroup string `json:"fromGroup"`
	ToGroup   string `json:"toGroup"`
	Via       string `json:"via"`                // the table, the screen file key, the event's detail type
	ViaName   string `json:"viaName,omitempty"`  // the screen's name
	FromFile  string `json:"fromFile,omitempty"` // event: the publishing file key
	ToFile    string `json:"toFile,omitempty"`   // event: the handler file key
}

// SharedTable is a table read across many groups, left off the lines.
type SharedTable struct {
	Name   string `json:"name"`
	Groups int    `json:"groups"`
}

// sharedTableShare: a table read by features of more than this share of the
// groups is shared.
const sharedTableShare = 0.5

// BuildFeatureMap builds the map from the feature list, its groups and the
// event hand-offs.
func BuildFeatureMap(list []Feature, groups []FeatureGroup, events []EventLink) FeatureMap {
	m := FeatureMap{Groups: []MapGroup{}, Links: []MapLink{}, Shared: []SharedTable{}}
	groupOf := map[string]string{}
	for _, g := range groups {
		n := 0
		for _, s := range g.Steps {
			groupOf[s.ID] = g.ID
			n++
		}
		for _, id := range g.Other {
			groupOf[id] = g.ID
			n++
		}
		m.Groups = append(m.Groups, MapGroup{ID: g.ID, Name: g.Name, Count: n})
	}
	byID := map[string]*Feature{}
	for i := range list {
		if groupOf[list[i].ID] != "" {
			byID[list[i].ID] = &list[i]
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	seen := map[MapLink]bool{}
	add := func(l MapLink) {
		if !seen[l] {
			seen[l] = true
			m.Links = append(m.Links, l)
		}
	}

	// tables
	readers := map[string][]string{} // table key → features reading it
	tableGroups := map[string]map[string]bool{}
	for _, id := range ids {
		for _, t := range nearTables(*byID[id]) {
			k := t.Source + ":" + t.Name
			if !slices.Contains(readers[k], id) {
				readers[k] = append(readers[k], id)
			}
			if tableGroups[k] == nil {
				tableGroups[k] = map[string]bool{}
			}
			tableGroups[k][groupOf[id]] = true
		}
	}
	shared := map[string]bool{}
	for k, gs := range tableGroups {
		if len(groups) > 2 && float64(len(gs)) > sharedTableShare*float64(len(groups)) {
			shared[k] = true
			m.Shared = append(m.Shared, SharedTable{Name: k[strings.Index(k, ":")+1:], Groups: len(gs)})
		}
	}
	sort.Slice(m.Shared, func(i, j int) bool {
		if m.Shared[i].Groups != m.Shared[j].Groups {
			return m.Shared[i].Groups > m.Shared[j].Groups
		}
		return m.Shared[i].Name < m.Shared[j].Name
	})
	for _, a := range ids {
		for _, t := range nearTables(*byID[a]) {
			k := t.Source + ":" + t.Name
			if !t.Write || shared[k] {
				continue
			}
			for _, b := range readers[k] {
				if b == a || writes(*byID[b], t.Name) {
					continue
				}
				add(MapLink{Kind: "table", From: a, To: b, FromGroup: groupOf[a], ToGroup: groupOf[b], Via: t.Name})
			}
		}
	}

	// screens: who each screen calls, and the screen's own group
	type screen struct {
		name  string
		calls map[string]int // feature → journeys of the screen calling it
	}
	screens := map[string]*screen{}
	var files []string
	for _, id := range ids {
		for _, j := range byID[id].Journeys {
			if j.File == "" {
				continue
			}
			s := screens[j.File]
			if s == nil {
				s = &screen{name: j.Screen, calls: map[string]int{}}
				screens[j.File] = s
				files = append(files, j.File)
			}
			if s.name == "" {
				s.name = j.Screen
			}
			s.calls[id]++
		}
	}
	sort.Strings(files)
	for _, f := range files {
		s := screens[f]
		perGroup := map[string]int{}
		for id, n := range s.calls {
			perGroup[groupOf[id]] += n
		}
		home := topKey(perGroup)
		// the screen's main feature: its most called one in its own group
		main := ""
		for _, id := range sortedKeys(s.calls) {
			if groupOf[id] == home && (main == "" || s.calls[id] > s.calls[main]) {
				main = id
			}
		}
		for _, id := range sortedKeys(s.calls) {
			if id == main {
				continue
			}
			add(MapLink{Kind: "screen", From: main, To: id, FromGroup: home, ToGroup: groupOf[id], Via: f, ViaName: s.name})
		}
	}

	// events: each end goes where the APIs declared in its folder go
	dirGroups := map[string]map[string]int{} // folder → group → API files of its features under it
	for _, id := range ids {
		for _, f := range byID[id].routeFiles {
			for d := path.Dir(f); strings.Contains(d, "/"); d = path.Dir(d) {
				if dirGroups[d] == nil {
					dirGroups[d] = map[string]int{}
				}
				dirGroups[d][groupOf[id]]++
			}
		}
	}
	groupByFolder := func(f string) string {
		for d := path.Dir(f); strings.Contains(d, "/"); d = path.Dir(d) {
			if g := topKey(dirGroups[d]); g != "" {
				return g
			}
		}
		return ""
	}
	// featureIn: the feature of group g holding file f, the most particular (fewest files) one
	featureIn := func(f, g string) string {
		best := ""
		for _, id := range ids {
			if groupOf[id] == g && slices.Contains(byID[id].Files, f) && (best == "" || len(byID[id].Files) < len(byID[best].Files)) {
				best = id
			}
		}
		return best
	}
	for _, e := range events {
		fromGroup, toGroup := groupByFolder(e.From), groupByFolder(e.To)
		if fromGroup == "" || toGroup == "" {
			continue
		}
		add(MapLink{Kind: "event", From: featureIn(e.From, fromGroup), To: featureIn(e.To, toGroup), FromGroup: fromGroup, ToGroup: toGroup,
			Via: e.Type, FromFile: e.From, ToFile: e.To})
	}
	return m
}

// nearTables are the tables the feature's APIs use themselves or in what
// they call: the farther ones are every feature's.
func nearTables(f Feature) []FeatureTable {
	var out []FeatureTable
	for i, t := range f.Tables {
		if i < len(f.tableUses) && f.tableUses[i] > 0 {
			out = append(out, t)
		}
	}
	return out
}

// topKey is the key with the highest count, the smallest key on a tie; ""
// when m is empty.
func topKey(m map[string]int) string {
	best := ""
	for _, k := range sortedKeys(m) {
		if best == "" || m[k] > m[best] {
			best = k
		}
	}
	return best
}
