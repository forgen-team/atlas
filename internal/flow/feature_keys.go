package flow

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
)

// actionSeg are path parts that say what is done, not what it is done to
// (/files/copy, /auth/register): under a grouping part they stay in its
// feature instead of becoming a feature of one API each.
var actionSeg = map[string]bool{"copy": true, "cut": true, "move": true, "paste": true, "delete": true, "remove": true, "del": true,
	"rename": true, "mkdir": true, "mark": true, "unmark": true, "download": true, "upload": true, "login": true, "logout": true,
	"signin": true, "signout": true, "signup": true, "register": true, "send": true, "kick": true, "update": true, "create": true,
	"add": true, "edit": true, "save": true, "start": true, "stop": true, "once": true, "run": true, "execute": true, "refresh": true,
	"reset": true, "verify": true, "confirm": true, "cancel": true, "approve": true, "reject": true, "enable": true, "disable": true,
	"sync": true, "publish": true, "unpublish": true, "archive": true, "restore": true, "lock": true, "unlock": true, "share": true}

// featureGroup is one resource word in one repository.
type featureGroup struct{ res, src string }

// featureKeys gives each server route its feature id, and the repository
// named after the id when one resource word has features in several
// repositories. The same word in two code bases that do not call each other
// is not one feature; a repository calling another's APIs of that resource
// (a gateway in front of its back end) is.
func (ix *index) featureKeys() (keys map[int64]string, repo map[string]string) {
	prefixes := ix.routePrefixes()
	of := map[int64]featureGroup{}
	size := map[featureGroup]int{}
	for _, id := range sortedIDs(ix.routes) {
		r := ix.routes[id]
		f := ix.files[r.fileID]
		if !r.server || f == nil {
			continue
		}
		res := resourceOf(r.path, prefixes)
		if res == "" && len(pathWords(r.path)) == 0 {
			// DELETE /:rid of the record router: no word of its own, the
			// resource is the one its callers mount it under (/record)
			if m := ix.mount(id); m != "" {
				res = resourceOf(m+r.path, prefixes)
			}
		}
		if res == "" {
			continue
		}
		g := featureGroup{res, f.sourceID}
		of[id] = g
		size[g]++
	}
	parent := map[featureGroup]featureGroup{}
	find := func(g featureGroup) featureGroup {
		for {
			p, ok := parent[g]
			if !ok {
				return g
			}
			g = p
		}
	}
	for _, id := range sortedIDs(ix.routes) {
		g, ok := of[id]
		if !ok {
			continue
		}
		for _, e := range ix.httpByRt[id] {
			ff := ix.files[e.fromFile]
			if ff == nil || ff.sourceID == g.src {
				continue
			}
			other := featureGroup{g.res, ff.sourceID}
			if size[other] == 0 {
				continue
			}
			a, b := find(g), find(other)
			switch {
			case a == b:
			case a.src < b.src:
				parent[b] = a
			default:
				parent[a] = b
			}
		}
	}
	// per resource, the biggest group keeps the plain id; the others are named after their repository
	total := map[featureGroup]int{}
	for g, n := range size {
		total[find(g)] += n
	}
	roots := slices.Collect(func(yield func(featureGroup) bool) {
		for g := range total {
			if !yield(g) {
				return
			}
		}
	})
	slices.SortFunc(roots, func(a, b featureGroup) int {
		return cmp.Or(cmp.Compare(a.res, b.res), cmp.Compare(total[b], total[a]), cmp.Compare(ix.sourceName(a.src), ix.sourceName(b.src)))
	})
	idOf := map[featureGroup]string{}
	repo = map[string]string{}
	for i, g := range roots {
		if i > 0 && roots[i-1].res == g.res {
			name := ix.sourceName(g.src)
			idOf[g] = g.res + "~" + idSafe(name)
			repo[idOf[g]] = name
			continue
		}
		idOf[g] = g.res
	}
	keys = make(map[int64]string, len(of))
	for id, g := range of {
		keys[id] = idOf[find(g)]
	}
	return keys, repo
}

// idSafe keeps a repository name to what a URL path part carries as is
// (the page and API address a feature by its id).
func idSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '-'
	}, s)
}

// wordFix spells out code abbreviations of path words.
var wordFix = map[string]string{"auth": "authentication", "dept": "department", "org": "organization", "msg": "message",
	"pwd": "password", "mkdir": "new folder", "signup": "sign up", "signin": "sign in", "signout": "sign out"}

// wordAlias are other words people search for the same thing.
var wordAlias = map[string][]string{"register": {"sign up"}, "signup": {"register"}, "login": {"sign in"}, "signin": {"log in", "login"},
	"logout": {"sign out"}, "signout": {"log out", "logout"}, "auth": {"sign in", "login"}}

// humanize is a path word in plain words ("dict-item" → "Dict item"), or
// false when it is not made of words (digits, one letter, other scripts).
func humanize(s string) (string, bool) {
	parts := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ' ' })
	if len(parts) == 0 {
		return "", false
	}
	for i, p := range parts {
		if len(p) < 2 || strings.IndexFunc(p, func(r rune) bool { return r < 'a' || r > 'z' }) >= 0 {
			return "", false
		}
		if w, ok := wordFix[p]; ok {
			parts[i] = w
		}
	}
	out := []rune(strings.Join(parts, " "))
	out[0] = unicode.ToUpper(out[0])
	return string(out), true
}

// nameByPath: features neither tables nor screens named get their path word
// in plain words (NameBy "path", still not people's word: Named stays false),
// and every feature gets the words of its paths people search for (Aliases).
func nameByPath(list []Feature) {
	for i := range list {
		ft := &list[i]
		res, _, _ := strings.Cut(ft.ID, "~")
		ft.Aliases = featureAliases(ft, res)
		if ft.Named {
			continue
		}
		name, ok := humanize(res)
		if !ok {
			continue
		}
		if ft.repo != "" {
			name += " (" + ft.repo + ")"
		}
		ft.Name, ft.NameBy = name, "path"
	}
}

const featureAliasMax = 8

// searchedActions are the path actions people look a feature up by ("where
// is sign up"); the other actions (send, update, start…) are done in most
// features and would only make a search match them all.
var searchedActions = map[string]bool{"login": true, "logout": true, "signin": true, "signout": true, "signup": true,
	"register": true, "download": true, "upload": true}

// codeAbbrev are short code spellings no one searches for ("img", "desc").
var codeAbbrev = map[string]bool{"img": true, "desc": true, "stat": true, "stats": true, "num": true, "cnt": true, "tmp": true,
	"src": true, "cfg": true, "conf": true, "param": true, "params": true, "opt": true, "opts": true, "attr": true, "attrs": true,
	"val": true, "obj": true, "str": true, "btn": true, "ctx": true, "req": true, "res": true, "resp": true, "util": true, "utils": true}

// aliasWord: a path word people search a feature by.
func aliasWord(w string) bool {
	return !genericSeg[w] && !codeAbbrev[w] && (!actionSeg[w] || searchedActions[w])
}

// featureAliases are the other words of its API paths ("POST /auth/register"
// → "Register", "Sign up"), the resource word's own aliases first.
func featureAliases(ft *Feature, res string) []string {
	out := []string{}
	add := func(w string) {
		h, ok := humanize(w)
		if ok && len(out) < featureAliasMax && !slices.ContainsFunc(out, func(x string) bool { return strings.EqualFold(x, h) }) {
			out = append(out, h)
		}
	}
	for _, a := range wordAlias[res] {
		add(a)
	}
	for _, r := range ft.Routes {
		_, p, _ := strings.Cut(r.Label, " ")
		for _, w := range pathWords(p) {
			if !aliasWord(w) || singular(w) == res {
				continue
			}
			add(w)
			for _, a := range wordAlias[w] {
				add(a)
			}
		}
	}
	return out
}
