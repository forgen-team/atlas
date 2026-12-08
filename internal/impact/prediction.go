package impact

import (
	"path"
	"regexp"
	"strings"
)

// PredictionDiff compares the user's guess with the result (DESIGN §2 step 7).
type PredictionDiff struct {
	// Hits are guesses that name a reached node (path, file or symbol name, component).
	Hits []PredictionHit `json:"hits"`
	// Extra are guesses the analysis did not reach ("과다").
	Extra []string `json:"extra"`
	// Missed are directly affected files (depth 1) no guess named ("빠뜨림").
	Missed []string `json:"missed"`
}

// PredictionHit is one guess and the nodes it named.
type PredictionHit struct {
	Text  string   `json:"text"`
	Nodes []string `json:"nodes"`
}

// missedLimit bounds the listed misses.
const missedLimit = 20

var predictionSplit = regexp.MustCompile(`[,\n;·、]+`)

// ComparePrediction splits the guess into items (comma, line, semicolon) and
// matches each, case-insensitively, as a substring of a reached node's
// path, symbol or component.
func ComparePrediction(prediction string, g Graph) *PredictionDiff {
	d := &PredictionDiff{Hits: []PredictionHit{}, Extra: []string{}, Missed: []string{}}
	named := map[int64]bool{}
	for _, item := range predictionSplit.Split(prediction, -1) {
		item = strings.TrimSpace(item)
		if len([]rune(item)) < 2 {
			continue
		}
		hit := PredictionHit{Text: item}
		for _, n := range g.Nodes {
			if nodeMatches(n, strings.ToLower(item)) {
				hit.Nodes = append(hit.Nodes, n.ID)
				named[n.FileID] = true
			}
		}
		if len(hit.Nodes) == 0 {
			d.Extra = append(d.Extra, item)
			continue
		}
		d.Hits = append(d.Hits, hit)
	}
	seen := map[int64]bool{}
	for _, n := range g.Nodes {
		if n.Depth != 1 || n.Test || named[n.FileID] || seen[n.FileID] || len(d.Missed) >= missedLimit {
			continue
		}
		seen[n.FileID] = true
		d.Missed = append(d.Missed, n.Source+"/"+n.Path)
	}
	return d
}

func nodeMatches(n Node, item string) bool {
	for _, s := range []string{n.Path, n.Symbol, n.Component, n.Source + "/" + n.Path} {
		if s != "" && strings.Contains(strings.ToLower(s), item) {
			return true
		}
	}
	base := strings.TrimSuffix(path.Base(n.Path), path.Ext(n.Path))
	return strings.EqualFold(base, item)
}
