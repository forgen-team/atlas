package changes

import "sort"

// Renamed is a feature that only changed its id or name between two rows:
// the same files under another name, not one added and one removed.
type Renamed struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	PrevID   string `json:"prevId"`
	PrevName string `json:"prevName"`
}

// sameFeature is how much of the smaller file set two features must share
// to be one feature under two ids.
const sameFeature = 0.5

// pairRenames turns an added and a removed feature that share most of their
// files into one feature: renamed when its name changed, and changed when
// the commits touched its files (before or now) — else it is the same
// feature as before and leaves the diff. Each feature pairs at most once,
// the best overlap first.
func pairRenames(d Diff, before, now []Feature, touched map[string]bool) Diff {
	d = d.nonNil()
	files := func(list []Feature) map[string][]string {
		out := map[string][]string{}
		for _, f := range list {
			out[f.ID] = f.Files
		}
		return out
	}
	was, is := files(before), files(now)
	type pair struct {
		a, r  int
		score float64
	}
	var pairs []pair
	for i, a := range d.Added {
		for j, r := range d.Removed {
			if s := overlap(is[a.ID], was[r.ID]); s >= sameFeature {
				pairs = append(pairs, pair{i, j, s})
			}
		}
	}
	if len(pairs) == 0 {
		return d
	}
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].score > pairs[j].score })
	usedA, usedR := map[int]bool{}, map[int]bool{}
	changed := map[string]bool{}
	for _, f := range d.Changed {
		changed[f.ID] = true
	}
	for _, p := range pairs {
		if usedA[p.a] || usedR[p.r] {
			continue
		}
		usedA[p.a], usedR[p.r] = true, true
		a, r := d.Added[p.a], d.Removed[p.r]
		if a.Name != r.Name {
			d.Renamed = append(d.Renamed, Renamed{ID: a.ID, Name: a.Name, PrevID: r.ID, PrevName: r.Name})
		}
		var hit []string
		seen := map[string]bool{}
		for _, k := range append(append([]string{}, is[a.ID]...), was[r.ID]...) {
			if touched[k] && !seen[k] {
				seen[k] = true
				hit = append(hit, k)
			}
		}
		if len(hit) > 0 && !changed[a.ID] {
			sort.Strings(hit)
			d.Changed = append(d.Changed, Feature{ID: a.ID, Name: a.Name, Files: hit})
		}
	}
	keep := func(list []Feature, used map[int]bool) []Feature {
		out := []Feature{}
		for i, f := range list {
			if !used[i] {
				out = append(out, f)
			}
		}
		return out
	}
	d.Added, d.Removed = keep(d.Added, usedA), keep(d.Removed, usedR)
	sort.SliceStable(d.Changed, func(i, j int) bool { return d.Changed[i].ID < d.Changed[j].ID })
	return d
}
