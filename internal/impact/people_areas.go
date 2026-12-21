package impact

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/history"
)

// AreaPeople are the people who worked on one area the change reaches
// (another repository, or another component of the same one): the owners
// of the reached files there, so "who on the receiving side" is answered
// per area, not mixed into the changed code's owners.
type AreaPeople struct {
	Area   string      `json:"area"`   // component name, or the top folders of the path
	Source string      `json:"source"` // repository
	Files  int         `json:"files"`  // reached files in the area
	People []AskPerson `json:"people"`
}

// DeclaredOwner is an owner a CODEOWNERS file names for a changed file.
type DeclaredOwner struct {
	Owner   string `json:"owner"`   // "@team/payments", "someone@example.com"
	Source  string `json:"source"`  // repository of the CODEOWNERS file
	Pattern string `json:"pattern"` // the rule that matched
	Path    string `json:"path"`    // the changed file
}

const (
	maxAreas      = 4
	maxAreaPeople = 2
)

// changePeople are the owners of the changed (seed) files; when those files
// have no history of their own, the owners on record of their components
// (the same fallback the feature page uses), marked OnRecord.
func changePeople(ctx context.Context, db *sql.DB, g Graph) ([]AskPerson, error) {
	people, err := ownersOf(ctx, db, subjectsOf(g.Seeds), maxPeople)
	if err != nil || len(people) > 0 {
		return people, err
	}
	return componentOwners(ctx, db, g.Seeds, maxPeople)
}

// componentOwners are the people of the seeds' components (components.detail_json
// people: the most added lines over the component's files in history.IslandWindow),
// heaviest first.
func componentOwners(ctx context.Context, db *sql.DB, seeds []Node, limit int) ([]AskPerson, error) {
	seen := map[string]bool{}
	byID := map[string]*AskPerson{}
	var order []string
	for _, s := range seeds {
		k := s.SourceID + "\x00" + s.Component
		if s.Component == "" || seen[k] {
			continue
		}
		seen[k] = true
		var raw string
		err := db.QueryRowContext(ctx, `SELECT COALESCE(json_extract(detail_json, '$.people'), '[]') FROM components WHERE source_id = ? AND name = ? LIMIT 1`,
			s.SourceID, s.Component).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("owners of %s: %w", s.Component, err)
		}
		var list []struct {
			IdentityID  string  `json:"identityId"`
			DisplayName string  `json:"displayName"`
			Share       float64 `json:"share"`
		}
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			return nil, fmt.Errorf("owners of %s: %w", s.Component, err)
		}
		for _, p := range list {
			id := cmp.Or(p.IdentityID, p.DisplayName)
			if id == "" {
				continue
			}
			if byID[id] == nil {
				byID[id] = &AskPerson{IdentityID: id, DisplayName: cmp.Or(p.DisplayName, id), Window: history.IslandWindow, OnRecord: true}
				order = append(order, id)
			}
			byID[id].Share += p.Share
		}
	}
	out := make([]AskPerson, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Share > out[j].Share })
	return out[:min(limit, len(out))], nil
}

// areaPeople groups the reached files outside the changed code's areas and
// finds each area's owners, the areas with the most reached files first.
func areaPeople(ctx context.Context, db *sql.DB, g Graph) ([]AreaPeople, error) {
	// coarse areas first; when everything sits in the changed code's own area
	// (one service folder), fall back to the files' own folders
	for _, depth := range []int{2, 0} {
		out, err := areaPeopleAt(ctx, db, g, depth)
		if err != nil || len(out) > 0 {
			return out, err
		}
	}
	return []AreaPeople{}, nil
}

func areaPeopleAt(ctx context.Context, db *sql.DB, g Graph, depth int) ([]AreaPeople, error) {
	areaOf := func(n Node) string { return areaAt(n, depth) }
	own, ownSource := map[string]bool{}, map[string]bool{}
	for _, s := range g.Seeds {
		own[s.SourceID+"\x00"+areaOf(s)] = true
		ownSource[s.SourceID] = true
	}
	type group struct {
		area, source, sourceID string
		nodes                  []Node
	}
	byKey := map[string]*group{}
	var keys []string
	for _, n := range g.Nodes {
		if n.Test {
			continue
		}
		k := n.SourceID + "\x00" + areaOf(n)
		if own[k] {
			continue
		}
		gr, ok := byKey[k]
		if !ok {
			gr = &group{area: areaOf(n), source: n.Source, sourceID: n.SourceID}
			byKey[k] = gr
			keys = append(keys, k)
		}
		gr.nodes = append(gr.nodes, n)
	}
	// other repositories first (another team's code), then the bigger areas
	sort.SliceStable(keys, func(i, j int) bool {
		a, b := byKey[keys[i]], byKey[keys[j]]
		if oa, ob := !ownSource[a.sourceID], !ownSource[b.sourceID]; oa != ob {
			return oa
		}
		if na, nb := len(subjectsOf(a.nodes)), len(subjectsOf(b.nodes)); na != nb {
			return na > nb
		}
		return keys[i] < keys[j]
	})
	out := []AreaPeople{}
	for _, k := range keys {
		if len(out) >= maxAreas {
			break
		}
		gr := byKey[k]
		people, err := ownersOf(ctx, db, subjectsOf(gr.nodes), maxAreaPeople)
		if err != nil {
			return nil, err
		}
		if len(people) == 0 {
			continue
		}
		out = append(out, AreaPeople{Area: gr.area, Source: gr.source, Files: len(subjectsOf(gr.nodes)), People: people})
	}
	return out, nil
}

// areaOf is a node's area: its component, else its first two folders.
func areaOf(n Node) string { return areaAt(n, 2) }

// areaAt is a node's component, else its first depth folders (0 = its whole folder).
func areaAt(n Node, depth int) string {
	if n.Component != "" && depth > 0 {
		return n.Component
	}
	dir := path.Dir(n.Path)
	if dir == "." {
		return "/"
	}
	parts := strings.Split(dir, "/")
	if depth <= 0 || depth > len(parts) {
		return dir
	}
	return strings.Join(parts[:depth], "/")
}

func subjectsOf(nodes []Node) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range nodes {
		k := n.SourceID + ":" + n.Path
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// ownersOf: the owners of the subjects in the first window that has any
// (recent first), with their last commit and commit count there.
func ownersOf(ctx context.Context, db *sql.DB, subjects []string, limit int) ([]AskPerson, error) {
	if len(subjects) == 0 {
		return []AskPerson{}, nil
	}
	for _, window := range peopleWindows {
		people, err := ownersIn(ctx, db, subjects, window)
		if err != nil {
			return nil, err
		}
		if len(people) > 0 {
			people = people[:min(limit, len(people))]
			return people, lastTouch(ctx, db, subjects, people)
		}
	}
	return []AskPerson{}, nil
}

// codeownersPaths are where GitHub and Bitbucket look for CODEOWNERS.
var codeownersPaths = []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS", ".bitbucket/CODEOWNERS"}

// declaredOwners reads the CODEOWNERS file of each changed file's snapshot
// and returns the owners of the last rule matching it (CODEOWNERS order).
func declaredOwners(ctx context.Context, db *sql.DB, seeds []Node) ([]DeclaredOwner, error) {
	rules := map[string][]ownerRule{} // snapshot → rules
	out := []DeclaredOwner{}
	seen := map[string]bool{}
	for _, s := range seeds {
		rs, ok := rules[s.SnapshotID]
		if !ok {
			var err error
			if rs, err = readCodeowners(ctx, db, s.SnapshotID); err != nil {
				return nil, err
			}
			rules[s.SnapshotID] = rs
		}
		r, ok := matchOwners(rs, s.Path)
		if !ok {
			continue
		}
		for _, o := range r.owners {
			if k := s.Source + "\x00" + o; !seen[k] {
				seen[k] = true
				out = append(out, DeclaredOwner{Owner: o, Source: s.Source, Pattern: r.pattern, Path: s.Path})
			}
		}
	}
	return out, nil
}

type ownerRule struct {
	pattern string
	owners  []string
}

func readCodeowners(ctx context.Context, db *sql.DB, snapshot string) ([]ownerRule, error) {
	for _, p := range codeownersPaths {
		var content string
		err := db.QueryRowContext(ctx, `SELECT b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
			WHERE f.snapshot_id = ? AND f.path = ?`, snapshot, p).Scan(&content)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", p, err)
		}
		return parseCodeowners(content), nil
	}
	return nil, nil
}

func parseCodeowners(content string) []ownerRule {
	var out []ownerRule
	for _, line := range strings.Split(content, "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		if len(f) < 2 || strings.HasPrefix(f[0], "[") {
			continue
		}
		out = append(out, ownerRule{pattern: f[0], owners: f[1:]})
	}
	return out
}

// matchOwners: the last matching rule wins (GitHub's CODEOWNERS order).
func matchOwners(rules []ownerRule, p string) (ownerRule, bool) {
	for i := len(rules) - 1; i >= 0; i-- {
		if codeownersMatch(rules[i].pattern, p) {
			return rules[i], true
		}
	}
	return ownerRule{}, false
}

// codeownersMatch covers the common gitignore-style forms: "*", "*.ts",
// "/src/pay/", "src/pay/", "docs/*", "/src/pay/service.ts", "**/api/".
func codeownersMatch(pattern, p string) bool {
	if pattern == "*" || pattern == "**" {
		return true
	}
	anchored := strings.HasPrefix(pattern, "/")
	pat := strings.TrimPrefix(strings.TrimPrefix(pattern, "/"), "**/")
	if strings.HasSuffix(pat, "/") || strings.HasSuffix(pat, "/**") {
		dir := strings.TrimSuffix(strings.TrimSuffix(pat, "**"), "/") + "/"
		if anchored || strings.Contains(strings.TrimSuffix(dir, "/"), "/") {
			return strings.HasPrefix(p, dir)
		}
		return strings.HasPrefix(p, dir) || strings.Contains(p, "/"+dir)
	}
	if !strings.Contains(pat, "/") {
		if ok, _ := path.Match(pat, path.Base(p)); ok {
			return true
		}
		return !anchored && strings.Contains("/"+p+"/", "/"+pat+"/")
	}
	if ok, _ := path.Match(pat, p); ok {
		return true
	}
	return strings.HasPrefix(p, strings.TrimSuffix(pat, "/")+"/")
}

// OwnersOf are the owners of the subjects ("<source id>:<path>") in the
// first ownership window that has any, at most limit (and maxPeople), with
// their last commit there: whom to talk to about one piece of the answer.
func OwnersOf(ctx context.Context, db *sql.DB, subjects []string, limit int) ([]AskPerson, error) {
	return ownersOf(ctx, db, subjects, limit)
}
