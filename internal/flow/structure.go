package flow

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/forgen-team/atlas/internal/i18n"
)

// The structure map (구조 지도, 2026-12-18 owner: the top step of the feature
// map) is the system flow seen as one picture: who uses the system (user
// types), its apps (front ends, back ends, libraries), their tables and the
// outside services they call, joined by http, db and event/queue lines.
// Double-clicking an app on the screen goes into that app's features.
//
// On top of SystemFlow it adds:
//   - outside services ("ext:<key>"): the outside addresses the code calls
//     (external_targets, one key however the code holds the address) that no
//     call to reaches a route of the workspace — those are drawn as http
//     lines between apps already;
//   - event/queue lines ("event"): a declared handler's messages or events
//     come from the functions messageSenders finds; the line runs from the
//     repository calling those senders to the handler's;
//   - user types ("user:…", lines "use" to the front ends they use): guessed
//     from the front-end apps (their name words and the admin, tablet …
//     sections of their client routes); people rename, re-link, turn off or
//     add them in settings (KeyStructureUsers), and what they set wins.

// KeyStructureUsers is the settings key of people's edits to the user types.
const KeyStructureUsers = "structure.users"

// Structure is the structure map.
type Structure struct {
	System
	Users []UserType `json:"users"`
}

// UserType is one user type box: guessed (Auto), edited, or added by people.
type UserType struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Apps []string `json:"apps"` // source ids of the front ends it uses
	Off  bool     `json:"off"`
	Auto bool     `json:"auto"` // guessed from the code (else added by people)
	// Edited: people changed the guess (name, apps or off).
	Edited bool `json:"edited"`
	// Guess is the guessed name and apps (Auto only) — what "back to the guess" restores.
	GuessName string   `json:"guessName,omitempty"`
	GuessApps []string `json:"guessApps,omitempty"`
	// Evidence says what the guess was made from (app names, client route sections).
	Evidence []string `json:"evidence"`
}

// UserEdit is people's setting for one user type: a guessed one's id with
// what they changed, or one they added (Added, its own id).
type UserEdit struct {
	ID    string   `json:"id"`
	Name  string   `json:"name,omitempty"`
	Apps  []string `json:"apps,omitempty"`
	Off   bool     `json:"off,omitempty"`
	Added bool     `json:"added,omitempty"`
}

// ErrBadUsers: a user type edit the store does not take.
var ErrBadUsers = errors.New("bad user types")

// StructureMap builds the structure map of the workspace's latest snapshots.
func StructureMap(ctx context.Context, db *sql.DB) (Structure, error) {
	sys, err := SystemFlow(ctx, db)
	if err != nil {
		return Structure{}, err
	}
	ix, err := load(ctx, db)
	if err != nil {
		return Structure{}, err
	}
	ext, err := ix.outsideServices(ctx, db)
	if err != nil {
		return Structure{}, err
	}
	for _, s := range ext {
		if s.node.ID != "" {
			sys.Nodes = append(sys.Nodes, s.node)
		}
		sys.Edges = append(sys.Edges, s.edges...)
	}
	events, err := ix.eventEdges(ctx, db)
	if err != nil {
		return Structure{}, err
	}
	sys.Edges = append(sys.Edges, events...)
	edits, err := LoadUserEdits(ctx, db)
	if err != nil {
		return Structure{}, err
	}
	users := MergeUsers(ix.guessUsers(), edits)
	fe := map[string]bool{}
	for _, n := range sys.Nodes {
		if n.Kind != "db" && n.Kind != "ext" {
			fe[n.SourceID] = true
		}
	}
	for i := range users {
		users[i].Apps = slices.DeleteFunc(users[i].Apps, func(a string) bool { return !fe[a] })
		u := users[i]
		if u.Off {
			continue
		}
		sys.Nodes = append(sys.Nodes, SysNode{ID: u.ID, Kind: "user", Name: u.Name, Owners: []string{}, Items: []Item{}, Areas: []AreaRef{}})
		for _, a := range u.Apps {
			sys.Edges = append(sys.Edges, SysEdge{ID: u.ID + ">" + srcNode(a) + ":use", From: u.ID, To: srcNode(a), Kind: "use", Count: 1, Distinct: 1})
		}
	}
	return Structure{System: sys, Users: users}, nil
}

// --- outside services ---

type outside struct {
	node  SysNode
	edges []SysEdge
}

// outsideServices are the outside addresses no call of which reaches a
// route of the workspace, one node each, with an http line from every
// repository calling it. A deployment name (name:…) that starts with a
// repository's name is that repository: its line goes there instead.
func (ix *index) outsideServices(ctx context.Context, db *sql.DB) ([]outside, error) {
	rows, err := db.QueryContext(ctx, `SELECT file_id, COALESCE(line, 0), key, via FROM external_targets`)
	if err != nil {
		return nil, fmt.Errorf("outside targets: %w", err)
	}
	defer rows.Close()
	matched := map[[2]int64]bool{} // file, line of calls that reach a route
	for fid, list := range ix.httpByFile {
		for _, h := range list {
			matched[[2]int64{fid, int64(h.line)}] = true
		}
	}
	type use struct {
		calls    int
		files    map[int64]bool
		reached  bool
		via      string
		bySource map[string]int
	}
	keys := map[string]*use{}
	for rows.Next() {
		var fid, line int64
		var key, via string
		if err := rows.Scan(&fid, &line, &key, &via); err != nil {
			return nil, err
		}
		f := ix.files[fid]
		if f == nil {
			continue // an older snapshot, or noise
		}
		u := keys[key]
		if u == nil {
			u = &use{files: map[int64]bool{}, via: via, bySource: map[string]int{}}
			keys[key] = u
		}
		u.calls++
		u.files[fid] = true
		u.bySource[f.sourceID]++
		if matched[[2]int64{fid, line}] {
			u.reached = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	type service struct {
		files    map[int64]bool
		bySource map[string]int
	}
	services := map[string]*service{}
	var out []outside
	for _, key := range sortedKeys(keys) {
		u := keys[key]
		if u.reached {
			continue
		}
		label := serviceLabel(key)
		if label == "" {
			continue
		}
		if repo := ix.deployedRepo(key); repo != "" {
			// a deployment of a workspace repository: an http line to it
			for _, from := range sortedKeys(u.bySource) {
				if from == repo {
					continue
				}
				out = append(out, outside{edges: []SysEdge{{ID: srcNode(from) + ">" + srcNode(repo) + ":http:" + key, From: srcNode(from), To: srcNode(repo), Kind: "http",
					Count: u.bySource[from], Distinct: 1}}})
			}
			continue
		}
		svc := services[label]
		if svc == nil {
			svc = &service{files: map[int64]bool{}, bySource: map[string]int{}}
			services[label] = svc
		}
		for fid := range u.files {
			svc.files[fid] = true
		}
		for src, n := range u.bySource {
			svc.bySource[src] += n
		}
	}
	for _, label := range sortedKeys(services) {
		svc := services[label]
		id := "ext:" + label
		o := outside{node: SysNode{ID: id, Kind: "ext", Name: label, Files: len(svc.files), Owners: []string{}, Areas: []AreaRef{}, Items: []Item{}}}
		for _, fid := range sortedIDs(svc.files) {
			f := ix.files[fid]
			o.node.Items = append(o.node.Items, Item{Label: fileName(f.path), Sub: ix.fileKey(f), Count: 1, Trace: "file=" + ix.fileKey(f)})
		}
		o.node.Items, o.node.More = cut(o.node.Items)
		for _, from := range sortedKeys(svc.bySource) {
			o.edges = append(o.edges, SysEdge{ID: srcNode(from) + ">" + id + ":http", From: srcNode(from), To: id, Kind: "http", Count: svc.bySource[from], Distinct: 1})
		}
		out = append(out, o)
	}
	var nodes, lines []outside
	for _, o := range out {
		if o.node.ID == "" {
			lines = append(lines, o)
		} else {
			nodes = append(nodes, o)
		}
	}
	return append(nodes, mergeLines(lines)...), nil
}

// genericWords name no service: an env/config address of these words only
// (VALUE_URL, PRIVATE_API_URL, SPACE_KEY) is a setting, not an outside service.
var genericWords = map[string]bool{"value": true, "user": true, "users": true, "override": true, "private": true, "public": true,
	"admin": true, "sync": true, "internal": true, "key": true, "space": true, "default": true, "local": true, "test": true,
	"dev": true, "prod": true, "stage": true, "staging": true, "main": true, "service": true, "backend": true, "external": true,
	"target": true, "remote": true, "upload": true, "download": true, "callback": true, "redirect": true, "webhook": true}

// serviceLabel is how an outside target key reads as a service: the address
// words (addr:rocket-chat → rocket-chat), a deployment name up to its
// variable part (name:messages-backend-*-post → messages-backend). "" when
// it names no service: generic words only, or words that are not an address
// (a setting named in Korean).
func serviceLabel(key string) string {
	kind, label, _ := strings.Cut(key, ":")
	if kind == "name" {
		if i := strings.Index(label, "-*"); i > 0 {
			label = label[:i]
		}
		return label
	}
	generic := true
	for _, w := range strings.Split(label, "-") {
		for _, r := range w {
			if r > 0x7f {
				return ""
			}
		}
		if !genericWords[w] {
			generic = false
		}
	}
	if generic {
		return ""
	}
	return label
}

// mergeLines folds the lines to deployments of workspace repositories into
// one per pair of repositories (no node of their own).
func mergeLines(lines []outside) []outside {
	by := map[string]*SysEdge{}
	for _, o := range lines {
		for _, e := range o.edges {
			id := e.From + ">" + e.To + ":http:deploy"
			if cur := by[id]; cur != nil {
				cur.Count += e.Count
				cur.Distinct++
				continue
			}
			e.ID = id
			by[id] = &e
		}
	}
	var out []outside
	for _, id := range sortedKeys(by) {
		out = append(out, outside{edges: []SysEdge{*by[id]}})
	}
	return out
}

// deployedRepo: the repository a deployment name (name:<repo>-…) names, "" else.
func (ix *index) deployedRepo(key string) string {
	name, ok := strings.CutPrefix(key, "name:")
	if !ok {
		return ""
	}
	best := ""
	for _, s := range ix.sources {
		if strings.HasPrefix(name, strings.ToLower(s.name)+"-") && len(s.name) > len(ix.sourceName(best)) {
			best = s.id
		}
	}
	return best
}

// --- event / queue lines ---

// eventEdges join the repository handing a message or event on (calling
// the senders messageSenders finds) to the repository of the declared
// handler receiving it, when the two differ.
func (ix *index) eventEdges(ctx context.Context, db *sql.DB) ([]SysEdge, error) {
	handlers, err := ix.declaredHandlers(ctx, db)
	if err != nil {
		return nil, err
	}
	up := ix.reverseCalls()
	type edge struct {
		count    int
		handlers map[int64]bool
	}
	edges := map[[2]string]*edge{}
	for _, h := range sortedIDs(handlers) {
		hf := ix.files[h]
		if hf == nil {
			continue
		}
		for _, sym := range ix.fileSyms[h] {
			s := ix.symbols[sym]
			if s == nil || len(up[sym]) > 0 || s.kind != "function" && s.kind != "variable" && s.kind != "const" && s.kind != "method" {
				continue
			}
			senders, err := ix.messageSenders(ctx, db, sym, up)
			if err != nil {
				return nil, err
			}
			from := map[string]bool{}
			for _, snd := range senders {
				callers := up[snd]
				if len(callers) == 0 {
					if ss := ix.symbols[snd]; ss != nil && ix.files[ss.fileID] != nil {
						from[ix.files[ss.fileID].sourceID] = true
					}
				}
				for _, c := range callers {
					if cs := ix.symbols[c]; cs != nil && ix.files[cs.fileID] != nil && cs.fileID != h {
						from[ix.files[cs.fileID].sourceID] = true
					}
				}
			}
			for src := range from {
				if src == hf.sourceID {
					continue
				}
				k := [2]string{src, hf.sourceID}
				e := edges[k]
				if e == nil {
					e = &edge{handlers: map[int64]bool{}}
					edges[k] = e
				}
				e.count++
				e.handlers[h] = true
			}
		}
	}
	out := []SysEdge{}
	for k, e := range edges {
		out = append(out, SysEdge{ID: srcNode(k[0]) + ">" + srcNode(k[1]) + ":event", From: srcNode(k[0]), To: srcNode(k[1]), Kind: "event", Count: e.count, Distinct: len(e.handlers)})
	}
	slices.SortFunc(out, func(a, b SysEdge) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// --- user types ---

// nameStop are the words of a front-end repository name that say nothing
// about who uses it.
var nameStop = map[string]bool{"upstream": true, "frontend": true, "front": true, "fe": true, "web": true, "app": true, "client": true,
	"gh": true, "react": true, "vue": true, "next": true, "ui": true, "spa": true, "www": true, "site": true}

// sectionWords are the client route sections that are a user type of
// their own inside an app (/admin/…, /tablet/…), with their name keys.
var sectionWords = map[string]string{"admin": "srv.flow.user.admin", "tablet": "srv.flow.user.tablet", "kiosk": "srv.flow.user.kiosk",
	"partner": "srv.flow.user.partner", "mobile": "srv.flow.user.mobile"}

// guessUsers guesses the user types: one per front-end app name (apps whose
// names differ only by stop words — erp-frontend, erp-frontend-react — are
// one type), and one per user-type section of an app's client routes.
func (ix *index) guessUsers() []UserType {
	byWords := map[string]*UserType{}
	sections := map[string]*UserType{}
	routeSections := ix.clientSections()
	for _, s := range ix.sources {
		if s.role != "fe" {
			continue
		}
		var words []string
		for _, w := range strings.FieldsFunc(strings.ToLower(s.name), func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ' ' }) {
			if !nameStop[w] {
				words = append(words, w)
			}
		}
		if len(words) == 0 {
			words = []string{strings.ToLower(s.name)}
		}
		key := strings.Join(words, "-")
		u := byWords[key]
		if u == nil {
			u = &UserType{ID: "user:" + key, Name: i18n.T("srv.flow.user", upperShort(words)), Auto: true}
			byWords[key] = u
		}
		u.Apps = append(u.Apps, s.id)
		u.Evidence = append(u.Evidence, i18n.T("srv.flow.user.ev_app", s.name))
		for _, sec := range sortedKeys(routeSections[s.id]) {
			sid := "user:" + key + ":" + sec
			su := sections[sid]
			if su == nil {
				su = &UserType{ID: sid, Name: upperShort(words) + " " + i18n.T(sectionWords[sec]), Auto: true}
				sections[sid] = su
			}
			su.Apps = append(su.Apps, s.id)
			su.Evidence = append(su.Evidence, i18n.T("srv.flow.user.ev_routes", s.name, "/"+sec, routeSections[s.id][sec]))
		}
	}
	var out []UserType
	for _, k := range sortedKeys(byWords) {
		out = append(out, *byWords[k])
	}
	for _, k := range sortedKeys(sections) {
		out = append(out, *sections[k])
	}
	for i := range out {
		out[i].GuessName, out[i].GuessApps = out[i].Name, slices.Clone(out[i].Apps)
	}
	return out
}

// clientSections counts, per front-end source, the client routes whose
// first part is a user-type section word.
func (ix *index) clientSections() map[string]map[string]int {
	out := map[string]map[string]int{}
	for _, r := range ix.routes {
		if r.server {
			continue
		}
		f := ix.files[r.fileID]
		if f == nil {
			continue
		}
		first, _, _ := strings.Cut(strings.TrimPrefix(r.path, "/"), "/")
		first = strings.ToLower(first)
		if _, ok := sectionWords[first]; !ok {
			continue
		}
		if out[f.sourceID] == nil {
			out[f.sourceID] = map[string]int{}
		}
		out[f.sourceID][first]++
	}
	return out
}

// upperShort writes short name words (erp, bi) in capitals: "ERP", "BI desktop".
func upperShort(words []string) string {
	out := make([]string, len(words))
	for i, w := range words {
		if len(w) <= 3 {
			w = strings.ToUpper(w)
		}
		out[i] = w
	}
	return strings.Join(out, " ")
}

// MergeUsers lays people's edits over the guessed user types: an edit of a
// guessed type changes it (name, apps, off), an added one joins the list.
// An edit naming a type no longer guessed is dropped.
func MergeUsers(guessed []UserType, edits []UserEdit) []UserType {
	out := slices.Clone(guessed)
	at := map[string]int{}
	for i, u := range out {
		at[u.ID] = i
		if u.Evidence == nil {
			out[i].Evidence = []string{}
		}
	}
	for _, e := range edits {
		if e.Added {
			if _, dup := at[e.ID]; dup || strings.TrimSpace(e.Name) == "" {
				continue
			}
			at[e.ID] = len(out)
			out = append(out, UserType{ID: e.ID, Name: strings.TrimSpace(e.Name), Apps: nonNil(e.Apps), Off: e.Off, Evidence: []string{}})
			continue
		}
		i, ok := at[e.ID]
		if !ok {
			continue
		}
		u := &out[i]
		if n := strings.TrimSpace(e.Name); n != "" && n != u.Name {
			u.Name, u.Edited = n, true
		}
		if e.Apps != nil && !sameSet(e.Apps, u.Apps) {
			u.Apps, u.Edited = slices.Clone(e.Apps), true
		}
		if e.Off {
			u.Off, u.Edited = true, true
		}
	}
	for i := range out {
		out[i].Apps = nonNil(out[i].Apps)
	}
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return slices.Clone(s)
}

func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(slices.Compact(x), slices.Compact(y))
}

// maxUserTypes bounds the user types people keep (guessed and added).
const maxUserTypes = 40

// LoadUserEdits reads people's user type edits ([] when none).
func LoadUserEdits(ctx context.Context, db *sql.DB) ([]UserEdit, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, KeyStructureUsers).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return []UserEdit{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("user types: %w", err)
	}
	var out []UserEdit
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []UserEdit{}, nil // a broken value reads as none: the guesses stand
	}
	return out, nil
}

// SaveUserEdits stores people's user type edits, replacing the last ones.
// An edit needs an id starting "user:"; an added one a name.
func SaveUserEdits(ctx context.Context, db *sql.DB, edits []UserEdit) error {
	if len(edits) > maxUserTypes {
		return fmt.Errorf("%w: at most %d", ErrBadUsers, maxUserTypes)
	}
	seen := map[string]bool{}
	for i, e := range edits {
		if !strings.HasPrefix(e.ID, "user:") || seen[e.ID] {
			return fmt.Errorf("%w: id %q", ErrBadUsers, e.ID)
		}
		seen[e.ID] = true
		edits[i].Name = strings.TrimSpace(e.Name)
		if e.Added && edits[i].Name == "" {
			return fmt.Errorf("%w: %q needs a name", ErrBadUsers, e.ID)
		}
		if len([]rune(edits[i].Name)) > 40 {
			return fmt.Errorf("%w: name too long", ErrBadUsers)
		}
	}
	if edits == nil {
		edits = []UserEdit{}
	}
	raw, err := json.Marshal(edits)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, KeyStructureUsers, string(raw))
	return err
}
