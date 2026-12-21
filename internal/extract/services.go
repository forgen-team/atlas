package extract

import (
	"path"
	"slices"
	"strings"
	"unicode"
)

// serviceTokens: for each source that serves routes, the words of its name
// that no other such source has ("internal-auth-backend" → auth when every
// backend is "internal-…-backend"). A call that names one of them — in the
// env variable of its address, its file or its function, or as the first
// segment of its path behind a gateway — talks to that service.
func serviceTokens(routes []wsRoute) map[string][]string {
	names := map[string]string{}
	for _, r := range routes {
		names[r.source] = r.sourceName
	}
	count := map[string]int{}
	words := map[string][]string{}
	for src, name := range names {
		ws := slices.Compact(slices.Sorted(slices.Values(splitWords(name))))
		words[src] = ws
		for _, w := range ws {
			count[w]++
		}
	}
	out := map[string][]string{} // every source that serves routes has an entry
	for src, ws := range words {
		out[src] = []string{}
		for _, w := range ws {
			if count[w] == 1 && len(w) >= 3 {
				out[src] = append(out[src], w)
			}
		}
	}
	return out
}

// splitWords splits identifiers, paths and env names into lower-case words
// (camelCase, snake_case, kebab-case, dots and slashes).
func splitWords(s string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	rs := []rune(s)
	for k, r := range rs {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
		case unicode.IsUpper(r) && k > 0 && unicode.IsLower(rs[k-1]):
			flush()
			cur = append(cur, r)
		default:
			cur = append(cur, r)
		}
	}
	flush()
	return out
}

// namedServices returns the sources (sorted) whose distinctive words appear in words.
func namedServices(words []string, tokens map[string][]string) []string {
	set := map[string]bool{}
	for _, w := range words {
		set[w] = true
	}
	var out []string
	for src, ts := range tokens {
		for _, t := range ts {
			if set[t] {
				out = append(out, src)
				break
			}
		}
	}
	slices.Sort(out)
	return out
}

// callService: the one service a call to another host names — first by the
// env variable or config key of its address, then by its file and function
// names. "" when none or several are named.
// gatewayService: the one service the leading literal segments of a path name.
func gatewayService(segs []string, tokens map[string][]string) string {
	for k := 1; k <= 2 && k < len(segs); k++ {
		if slices.Contains(segs[:k], ":") {
			break
		}
		if named := namedServices(segs[:k], tokens); len(named) == 1 {
			return named[0]
		}
	}
	return ""
}

func callService(c wsCall, tokens map[string][]string) string {
	hint, _ := strings.CutPrefix(c.client, basePrefix)
	file := path.Base(path.Dir(c.path)) + "/" + strings.TrimSuffix(path.Base(c.path), path.Ext(c.path))
	sym := c.symPath
	if _, after, ok := strings.Cut(sym, "#"); ok {
		sym = after
	}
	for _, words := range [][]string{splitWords(hint), append(splitWords(file), splitWords(sym)...)} {
		if named := namedServices(words, tokens); len(named) == 1 {
			return named[0]
		} else if len(named) > 1 {
			return ""
		}
	}
	return ""
}

// matchCall finds the routes of one HTTP call:
//
//   - a relative call (no env/config address) from a repository that serves
//     routes reaches only its own routes — the same origin;
//   - a URL without a literal segment (`${base}${token}`) matches nothing;
//   - an absolute URL to a concrete outside host reaches only the one
//     service its host names (externalHost), else nothing;
//   - a call whose address is read from env/config (client "base:…") goes to
//     another host. From a back end it reaches a route only of the one
//     service it names (env/config name, file, function, or a gateway prefix
//     in the path) other than itself — an outside API (a vendor, an SSO
//     server) names no service and is left unmatched, however much its paths
//     look like some service's. From a front end it may reach any service
//     (its own API often sits behind a neutral env name), the named one when
//     there is one; an address nothing names (client "base:" alone) reaches
//     only its own repository's routes;
//   - with no match, leading literal segments naming a service are taken as
//     a gateway prefix (`/crm/private/x` → crm's `/private/x`); gateway is true then.
func matchCall(c wsCall, routes []wsRoute, bySegs map[int][]int, tokens map[string][]string) (m []int, gateway bool) {
	segs := urlSegments(c.url)
	if !slices.ContainsFunc(segs, func(s string) bool { return s != ":" }) {
		return nil, false
	}
	if externalHost(c.url) {
		// A concrete outside host (https://slack.com/api/…) is not a
		// repository of the workspace unless the host names one.
		svc := hostService(c.url, tokens)
		if svc == "" || svc == c.source {
			return nil, false
		}
		return matchRoutes(segs, c.method, routes, bySegs, func(r wsRoute) bool { return r.source == svc }), false
	}
	allow := func(wsRoute) bool { return true }
	if _, served := tokens[c.source]; served && !strings.HasPrefix(c.client, basePrefix) && !isAbsURL(c.url) {
		// A relative call from a repository that serves routes goes to its
		// own origin: only its own routes (then /api + path, matchAPIPrefix).
		// A path that merely equals another repository's route says nothing
		// about that repository.
		allow = func(r wsRoute) bool { return r.source == c.source }
	}
	if strings.HasPrefix(c.client, basePrefix) {
		if strings.HasPrefix(c.url, ":param") {
			return nil, false // `${BASE}fonts/x`: a path relative to an unknown address
		}
		svc := callService(c, tokens)
		if _, backend := tokens[c.source]; backend {
			if svc == "" {
				svc = gatewayService(segs, tokens)
			}
			if svc == "" && c.client == basePrefix {
				// an address nothing names (a page script's own host,
				// `${host}/api/send`): the repository's own API, when it
				// serves the path
				svc = c.source
			} else if svc == "" || svc == c.source {
				return nil, false
			}
		}
		if svc != "" {
			allow = func(r wsRoute) bool { return r.source == svc }
		}
	}
	if m := matchRoutes(segs, c.method, routes, bySegs, allow); len(m) > 0 {
		return m, false
	}
	for k := 1; k <= 2 && k < len(segs); k++ {
		if slices.Contains(segs[:k], ":") {
			break
		}
		named := namedServices(segs[:k], tokens)
		if len(named) != 1 {
			continue
		}
		svc := named[0]
		if m := matchRoutes(segs[k:], c.method, routes, bySegs, func(r wsRoute) bool { return r.source == svc && allow(r) }); len(m) > 0 {
			return m, true
		}
	}
	return nil, false
}
