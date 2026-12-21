package flow

import (
	"context"
	"database/sql"
	"strings"
)

// commonRouteShare is the share of a workspace's server routes a concept's
// word must sit in to say little of which API a question is about: "patient"
// in an ERP, "user" in most services.
const commonRouteShare = 0.08

// CommonRouteWords are the keys of the concepts whose ASCII words are whole
// words of at least commonRouteShare of the server route paths (a plural
// counts as the word).
func CommonRouteWords(ctx context.Context, db *sql.DB, terms []SeedTerm) (map[string]bool, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	total := 0
	hits := make([]int, len(terms))
	for _, r := range ix.routes {
		if !r.server {
			continue
		}
		total++
		words := routeWordSet(r.path)
		for i, t := range terms {
			for _, w := range t.Terms {
				if w != strings.ToLower(w) || !isASCII(w) || len(w) < 3 {
					continue
				}
				if words[w] || words[w+"s"] || words[w+"es"] {
					hits[i]++
					break
				}
			}
		}
	}
	out := map[string]bool{}
	if total == 0 {
		return out, nil
	}
	for i, t := range terms {
		if float64(hits[i]) >= commonRouteShare*float64(total) {
			out[t.Key] = true
		}
	}
	return out, nil
}

// routeWordSet is the lowercased literal words of a route path
// ("/patients/:id/car-waiting" → patients, car, waiting).
func routeWordSet(path string) map[string]bool {
	out := map[string]bool{}
	for _, sg := range strings.Split(path, "/") {
		if strings.HasPrefix(sg, ":") || strings.HasPrefix(sg, "{") {
			continue
		}
		for _, w := range strings.FieldsFunc(strings.ToLower(sg), func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
		}) {
			out[w] = true
		}
	}
	return out
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
