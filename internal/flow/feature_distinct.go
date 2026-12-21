package flow

import (
	"strconv"
	"strings"
)

// DistinctNames leaves no two features with one name: of the features
// sharing a name the first in list order (the most used — journeys, then
// APIs) keeps it and the others get their path word after it ("청구 (Retry)").
// A table every one of them writes (수금상세 of twenty document APIs) named
// them all the same; the name then says nothing of which one it is.
func DistinctNames(list []Feature) {
	taken := map[string]bool{}
	for i := range list {
		taken[list[i].Name] = true
	}
	seen := map[string]bool{}
	for i := range list {
		ft := &list[i]
		if !seen[ft.Name] {
			seen[ft.Name] = true
			continue
		}
		res, repo, _ := strings.Cut(ft.ID, "~")
		word, ok := humanize(res)
		if !ok {
			word = res
		}
		name := ft.Name + " (" + word + ")"
		if taken[name] && repo != "" {
			name = ft.Name + " (" + word + " · " + ft.repoName(repo) + ")"
		}
		for n := 2; taken[name]; n++ {
			name = ft.Name + " (" + word + " " + strconv.Itoa(n) + ")"
		}
		taken[name], seen[name] = true, true
		ft.Name = name
	}
}

func (ft *Feature) repoName(repo string) string {
	if ft.repo != "" {
		return ft.repo
	}
	return repo
}
