package graph

import (
	"slices"
	"strings"
	"unicode"
)

// Area candidate thresholds.
const (
	// AreaHTTPShare: a component without a name token joins the area that
	// gets (or sends) at least this share of its http edges …
	AreaHTTPShare = 0.5
	// AreaHTTPMin: … when there are at least this many of them …
	AreaHTTPMin = 2
	// AreaViaMin: … or, when none is a direct call (all go through API
	// module files the component imports), at least this many files.
	AreaViaMin = 3
	// AreaRouteShare: a back-end component's route token is the first path
	// word (after /v1, /api, params …) of at least this share of its routes …
	AreaRouteShare = 0.5
	// AreaRouteMin: … and of at least this many routes …
	AreaRouteMin = 2
	// AreaRouteFiles: … when at least this share of its files register routes
	// (a lib folder with a few routes is not an API component).
	AreaRouteFiles = 0.1
)

// stopTokens are path words that name a code layer, not a business area.
var stopTokens = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`src app lib libs util utility common shared share core base component view feature page
		module service api route controller handler model type store query composable hook helper constant config spec test mock
		fixture index main new old temp tmp misc etc private public internal layout modal list item detail table form button popup
		dialog card tab info manager management upstream erp integration submodule asset style script tool storybook
		story e2e unit plugin router data default global ui widget element atom molecule organism template provider context
		schema dto entity repository repo middleware guard interceptor decorator client server worker job task cron scheduler
		migration seed util wrapper container section part sub category group section filter search select input field
		setup init support verify async web front frontend back backend react vue next nuxt non side multi all auto simple quick custom apis`) {
		stopTokens[w] = true
	}
}

// pathTokens splits path segments into area tokens: words of kebab/snake/
// camel case and Hangul runs, lower-cased and singular, without stop words.
func pathTokens(segments []string) []string {
	var out []string
	for _, seg := range segments {
		for _, w := range words(seg) {
			lw := strings.ToLower(w)
			t := singular(lw)
			if stopTokens[t] || stopTokens[lw] || !longEnough(t) || slices.Contains(out, t) {
				continue
			}
			out = append(out, t)
		}
	}
	return out
}

// words splits on non-letters/digits, camel-case humps and script changes.
func words(s string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, string(cur))
			cur = cur[:0]
		}
	}
	prev := rune(0)
	for _, r := range s {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
		case unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev)), isHangul(r) != isHangul(prev) && prev != 0:
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
		prev = r
	}
	flush()
	return out
}

func isHangul(r rune) bool { return unicode.Is(unicode.Hangul, r) }

func longEnough(t string) bool {
	rs := []rune(t)
	if len(rs) > 0 && isHangul(rs[0]) {
		return len(rs) >= 2
	}
	return len(t) >= 3 && strings.Trim(t, "0123456789") != ""
}

func singular(t string) string {
	switch {
	case strings.HasSuffix(t, "ies") && len(t) > 4:
		return t[:len(t)-3] + "y"
	case strings.HasSuffix(t, "sses"), strings.HasSuffix(t, "xes"):
		return t[:len(t)-2]
	case strings.HasSuffix(t, "s") && len(t) > 3 && !strings.ContainsRune("saiou", rune(t[len(t)-2])):
		return t[:len(t)-1] // payments → payment; keeps canvas, status, analysis
	}
	return t
}

// areaTokens are the tokens of the component's own folder words: the path
// after its last container folder (route components start with the prefix).
func areaTokens(c *Component) []string {
	if c.Kind == KindRest {
		return nil
	}
	var segs []string
	if c.Kind == KindRoute {
		segs = append(segs, strings.TrimPrefix(c.routePrefix, "/"))
	}
	parts := strings.Split(c.Paths[0], "/")
	start := 0
	for i, p := range parts {
		if containers[p] {
			start = i + 1
		}
	}
	return pathTokens(append(segs, parts[min(start, len(parts)):]...))
}

// routeSkip are path words before the business word of a route
// (/v1/private-api/admin/customers → customer).
var routeSkip = map[string]bool{"admin": true, "health": true, "ready": true, "ping": true, "swagger": true, "json": true,
	"openapi": true, "docs": true, "metric": true, "status": true}

// routeWord is the first business word of a route path: path params,
// versions (v1) and segments of layer words only are skipped; a first
// business segment too short to be a token (/bi/…) gives "" rather than
// the word after it.
func routeWord(path string) string {
	for _, seg := range strings.Split(path, "/") {
		if seg == "" || strings.ContainsAny(seg[:1], ":{*") || isVersion(seg) || layerOnly(seg) {
			continue
		}
		for _, t := range pathTokens([]string{seg}) {
			if !routeSkip[t] {
				return t
			}
		}
		return ""
	}
	return ""
}

// layerOnly: every word of the segment is a layer word (private-api, admin).
func layerOnly(seg string) bool {
	for _, w := range words(seg) {
		if lw := strings.ToLower(w); !stopTokens[lw] && !stopTokens[singular(lw)] && !routeSkip[singular(lw)] {
			return false
		}
	}
	return true
}

// routeToken is the word most server routes of an API component start with
// (≥ AreaRouteShare of them and ≥ AreaRouteMin), "" when there is none or
// when too few of its files register routes.
func routeToken(c *Component) string {
	if c.Kind == KindRest || c.Files == 0 || float64(c.routeFiles) < AreaRouteFiles*float64(c.Files) {
		return ""
	}
	counts, n := map[string]int{}, 0
	for _, r := range c.Detail.Routes {
		if serverFrameworks(r.Framework) {
			n++
			if w := routeWord(r.Path); w != "" {
				counts[w]++
			}
		}
	}
	best, bn := "", 0
	for _, w := range sortedKeys(counts) {
		if counts[w] > bn {
			best, bn = w, counts[w]
		}
	}
	if bn < AreaRouteMin || float64(bn) < AreaRouteShare*float64(n) {
		return ""
	}
	return best
}

// repoToken is the one business word of a repository name
// (internal-insurance-backend → insurance), "" when there is none or more.
func repoToken(name string) string {
	if ts := pathTokens([]string{name}); len(ts) == 1 {
		return ts[0]
	}
	return ""
}
