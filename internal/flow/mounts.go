package flow

import (
	"context"
	"database/sql"
	"sort"
	"strings"
)

// RouteMounts are the path prefixes the screens put before server routes
// mounted under a router: the 청구 module's handler says POST /before/generate,
// its callers POST /chunggu/before/generate. Keyed by the route key
// ("<source>:<METHOD> <path>"), the prefix most callers use ("/chunggu");
// routes called by their own path have none. Only the name a route is known
// by to people changes — its key stays the handler's path.
func RouteMounts(ctx context.Context, db *sql.DB) (map[string]string, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for id, r := range ix.routes {
		f := ix.files[r.fileID]
		if !r.server || f == nil {
			continue
		}
		if m := ix.mount(id); m != "" {
			out[ix.sourceName(f.sourceID)+":"+routeLabel(r)] = m
		}
	}
	return out, nil
}

// mount is the prefix most callers of the route put before its path.
func (ix *index) mount(id int64) string {
	r := ix.routes[id]
	if r == nil {
		return ""
	}
	count := map[string]int{}
	for _, h := range ix.httpByRt[id] {
		if m := mountOf(h.url, r.path); m != "" {
			count[m]++
		}
	}
	best := ""
	for _, m := range sortedMounts(count) {
		if best == "" || count[m] > count[best] {
			best = m
		}
	}
	return best
}

// mountOf is the literal prefix url adds before a route path it ends with
// ("/chunggu/before/:param", "/before/:id" → "/chunggu"); "" when it does
// not end with it or adds nothing.
func mountOf(url, path string) string {
	url, _, _ = strings.Cut(url, "?")
	us := strings.Split(strings.Trim(url, "/"), "/")
	ps := strings.Split(strings.Trim(path, "/"), "/")
	if len(us) <= len(ps) || len(ps) == 0 || ps[0] == "" {
		return ""
	}
	off := len(us) - len(ps)
	for i, p := range ps {
		u := us[off+i]
		if param(p) || param(u) {
			continue
		}
		if !strings.EqualFold(u, p) {
			return ""
		}
	}
	for _, u := range us[:off] {
		if param(u) || u == "" {
			return "" // a base URL variable or an id: not a fixed mount
		}
	}
	return "/" + strings.Join(us[:off], "/")
}

func param(seg string) bool {
	return strings.HasPrefix(seg, ":") || strings.HasPrefix(seg, "{") || strings.HasPrefix(seg, "$") || strings.HasPrefix(seg, "*")
}

func sortedMounts(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
