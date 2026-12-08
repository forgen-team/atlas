package extract

import (
	"slices"
	"strings"
)

// Weak cross-repository HTTP matches. A call that reaches another
// repository's route on the path alone (nothing in the call names that
// repository) is only a string match; in a workspace of unrelated
// repositories common paths (/api/auth/login, /:id, a vendor's /api/x)
// line up by chance. The rules below keep such matches out of the links:
//
//   - a call to a concrete outside host (https://slack.com/…) reaches only
//     the repository its host names (externalHost, see matchCall);
//   - a cross-repository match needs at least one equal literal segment: a
//     route made only of parameters (/:id, /:param/:path) matches any path
//     (crossLiteral);
//   - path-only matches of one calling repository are kept only for the
//     repositories that carry a real part of them: a target is dropped when it
//     has less than 1/WeakShareDivisor of the distinct routes of the caller's
//     best target and fewer than WeakMinRoutes distinct routes itself that
//     match literally — no literal segment of the call taken by a route
//     parameter, /posts/drafts on /posts/:postId does not count
//     (dropMinorTargets, literalShape). A front end talks to each of its back ends over
//     several routes — an auth service next to the main API may hold far less
//     than half of them — while
//     a stray /api/auth/login in an unrelated app is one or two routes.

// WeakShareDivisor: a path-only target needs at least 1/WeakShareDivisor of
// the distinct routes the caller reaches in its main target [추정 기본값].
const WeakShareDivisor = 2

// WeakMinRoutes: a path-only target reached over at least this many
// distinct routes is kept whatever its share [추정 기본값: 3; the unrelated
// public repositories had 1–2, a real second back end dozens].
const WeakMinRoutes = 3

// externalHost: the call's URL names a concrete host other than this
// machine (an outside API or another deployment).
func externalHost(u string) bool {
	if !isAbsURL(u) {
		return false
	}
	h := urlHostOf(u)
	if h == "" || strings.Contains(h, ":param") {
		return false // a placeholder host: its address is unknown
	}
	name, _, _ := strings.Cut(h, ":")
	switch {
	case name == "localhost", name == "0.0.0.0", strings.HasPrefix(name, "127."), name == "[::1]":
		return false
	}
	return true
}

// urlHostOf returns the host[:port] of an absolute URL.
func urlHostOf(u string) string {
	for _, s := range []string{"https://", "http://", "//"} {
		if rest, ok := strings.CutPrefix(u, s); ok {
			if j := strings.IndexAny(rest, "/?#"); j >= 0 {
				rest = rest[:j]
			}
			return strings.ToLower(rest)
		}
	}
	return ""
}

// hostService: the one service a concrete host names ("" when none or several).
func hostService(u string, tokens map[string][]string) string {
	if named := namedServices(splitWords(urlHostOf(u)), tokens); len(named) == 1 {
		return named[0]
	}
	return ""
}

// crossLiteral: the route shares a literal segment with the call (both
// aligned at their ends, as a gateway or global prefix sits in front).
func crossLiteral(call, route []string) bool {
	if len(call) < len(route) {
		return false
	}
	tail := call[len(call)-len(route):]
	for k, s := range route {
		if s != ":" && s == tail[k] {
			return true
		}
	}
	return false
}

// literalShape: every literal segment of the call meets a literal segment
// of the route (aligned at their ends, as crossLiteral); a route parameter
// only takes the call's parameters.
func literalShape(call, route []string) bool {
	if len(call) < len(route) {
		return false
	}
	tail := call[len(call)-len(route):]
	for k, s := range route {
		if s == ":" && tail[k] != ":" {
			return false
		}
	}
	return true
}

// keepLiteralCross drops a call's matches in other repositories that share no literal segment with it.
func keepLiteralCross(c wsCall, routes []wsRoute, m []int) []int {
	segs := urlSegments(c.url)
	return slices.DeleteFunc(m, func(ri int) bool {
		return routes[ri].source != c.source && !crossLiteral(segs, routes[ri].segs)
	})
}

// dropMinorTargets applies the share rule to the path-only (unnamed)
// cross-repository matches and returns, per calling source, the targets
// kept. A call left without matches is reported in emptied.
func dropMinorTargets(calls []wsCall, routes []wsRoute, matches [][]int, tokens map[string][]string) (kept map[string]map[string]bool, emptied []int) {
	reach := map[string]map[string]map[int]bool{} // caller → target → routes
	exact := map[string]map[string]map[int]bool{} // … of which matched literally (literalShape)
	unnamed := func(c wsCall, ri int) bool {
		return routes[ri].source != c.source && !namesService(c, routes[ri].source, tokens)
	}
	for i, c := range calls {
		for _, ri := range matches[i] {
			if !unnamed(c, ri) {
				continue
			}
			if reach[c.source] == nil {
				reach[c.source] = map[string]map[int]bool{}
			}
			t := routes[ri].source
			if reach[c.source][t] == nil {
				reach[c.source][t] = map[int]bool{}
			}
			reach[c.source][t][ri] = true
			if literalShape(urlSegments(c.url), routes[ri].segs) {
				if exact[c.source] == nil {
					exact[c.source] = map[string]map[int]bool{}
				}
				if exact[c.source][t] == nil {
					exact[c.source][t] = map[int]bool{}
				}
				exact[c.source][t][ri] = true
			}
		}
	}
	kept = map[string]map[string]bool{}
	for caller, targets := range reach {
		best := 0
		for _, rs := range targets {
			best = max(best, len(rs))
		}
		kept[caller] = map[string]bool{}
		for t, rs := range targets {
			if len(rs)*WeakShareDivisor >= best || len(exact[caller][t]) >= WeakMinRoutes {
				kept[caller][t] = true
			}
		}
	}
	for i, c := range calls {
		if len(matches[i]) == 0 {
			continue
		}
		matches[i] = slices.DeleteFunc(matches[i], func(ri int) bool {
			return unnamed(c, ri) && !kept[c.source][routes[ri].source]
		})
		if len(matches[i]) == 0 {
			emptied = append(emptied, i)
		}
	}
	return kept, emptied
}
