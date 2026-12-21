package flow

import (
	"context"
	"database/sql"
	"hash/fnv"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// 주의할 점(규칙 카드)이 기능에 붙는 범위(결정 23). 기능에 붙지 않는 규칙은 따로 보이지
// 않으므로, 오연결 없이 붙는 길을 넓힌다:
//  1. API 가 거치는 함수 — 표를 모으는 사슬보다 한 단계 더(featureRuleHops)
//  2. API 함수가 받는 요청 타입(파라미터에 이름이 나오는 클래스)과 그 타입이 가리키는
//     타입 — 입력 검증 규칙이 여기 있다. 기능 ruleShareMax 개보다 많이 받는 공용
//     타입(페이지 요청 따위)은 어느 기능의 규칙도 아니라서 뺀다.
//  3. 1 의 함수가 든 파일의 다른 함수 — 아직 어느 기능에도 붙지 않은 카드만, 같은 상한.
// 같은 파일 전체·화면 파일·컴포넌트 단위로는 붙이지 않는다(다른 API 의 규칙이 섞인다).

const (
	featureRuleHops = featureTableHops + 1
	ruleShareMax    = 3 // a request type or file card reached by more features is shared, not theirs
	typeRefDepth    = 2 // request type → the types it names (base, nested) → theirs
	paramLookAhead  = 40
)

// typeKinds are the symbol kinds a request type can be.
var typeKinds = map[string]bool{"class": true, "interface": true, "type": true, "struct": true, "record": true, "enum": true}

var identRe = regexp.MustCompile(`[A-Za-z_$][\w$]*`)

// ruleReach is the functions and types whose cards a feature shows, nearest
// first, with the first route (key) reaching each.
type ruleReach struct {
	syms []int64
	rt   map[int64]string
}

func (r *ruleReach) add(s int64, rk string) bool {
	if _, ok := r.rt[s]; ok {
		return false
	}
	r.syms = append(r.syms, s)
	r.rt[s] = rk
	return true
}

var ruleCache = struct {
	sync.Mutex
	key string
	by  map[string]ruleReach
}{}

// featureChecks are the rule cards of list[at] with where each sits.
func featureChecks(ctx context.Context, db *sql.DB, ix *index, pol policies, list []Feature, at int) ([]FeatureCheck, error) {
	by, err := ix.ruleReaches(ctx, db, pol, list)
	if err != nil {
		return nil, err
	}
	r := by[list[at].ID]
	return checksOf(ix, pol, r.syms, r.rt, screenNames(list[at])), nil
}

// ruleReaches is the rule reach of every feature of list (by id), cached
// per index and feature list.
func (ix *index) ruleReaches(ctx context.Context, db *sql.DB, pol policies, list []Feature) (map[string]ruleReach, error) {
	key := ix.key + "|" + featureListKey(list) + "|" + pol.key()
	ruleCache.Lock()
	defer ruleCache.Unlock()
	if ruleCache.key == key {
		return ruleCache.by, nil
	}
	byKey := ix.routesByKey()
	texts := map[int64]string{}
	text := func(fid int64) (string, error) {
		if t, ok := texts[fid]; ok {
			return t, nil
		}
		t, err := ix.content(ctx, db, fid)
		texts[fid] = t
		return t, err
	}
	types := ix.typesByName()
	out := make(map[string]ruleReach, len(list))
	chainLen := map[string]int{}
	type took struct {
		sym int64
		rk  string
	}
	params := map[string][]took{}
	typeFeats := map[int64]map[string]bool{}
	for _, f := range list {
		rr := ruleReach{rt: map[int64]string{}}
		for _, r := range ix.featureRoutes(f, byKey, 0) {
			rk := ix.routeKey(r)
			syms, err := ix.routeSymsHops(ctx, db, r, featureRuleHops)
			if err != nil {
				return nil, err
			}
			for _, s := range syms {
				rr.add(s, rk)
			}
			ts, err := ix.requestTypes(ctx, db, r, text, types)
			if err != nil {
				return nil, err
			}
			for _, t := range ts {
				params[f.ID] = append(params[f.ID], took{t, rk})
				if typeFeats[t] == nil {
					typeFeats[t] = map[string]bool{}
				}
				typeFeats[t][f.ID] = true
			}
		}
		chainLen[f.ID] = len(rr.syms)
		out[f.ID] = rr
	}
	for _, f := range list {
		rr := out[f.ID]
		for _, p := range params[f.ID] {
			if len(typeFeats[p.sym]) <= ruleShareMax {
				rr.add(p.sym, p.rk)
			}
		}
		out[f.ID] = rr
	}
	ix.addFileCards(pol, list, out, chainLen)
	ruleCache.key, ruleCache.by = key, out
	return out, nil
}

// addFileCards adds the other functions of the chain files whose cards no
// feature shows yet, when at most ruleShareMax features reach that file.
func (ix *index) addFileCards(pol policies, list []Feature, out map[string]ruleReach, chainLen map[string]int) {
	shown := cardSet{}
	for _, rr := range out {
		for _, s := range rr.syms {
			ix.symCards(pol, shown, s)
		}
	}
	type cand struct {
		feature string
		sym     int64
		rk      string
	}
	var cands []cand
	feats := map[int64]map[string]bool{} // symbol → features it would join
	for _, f := range list {
		rr := out[f.ID]
		files := map[int64]string{}
		var order []int64
		for _, s := range rr.syms[:chainLen[f.ID]] {
			fid := ix.symbols[s].fileID
			if _, ok := files[fid]; !ok && !ix.isScreen(fid) {
				files[fid] = rr.rt[s]
				order = append(order, fid)
			}
		}
		for _, fid := range order {
			for _, s := range ix.fileSyms[fid] {
				if _, in := rr.rt[s]; in || !ix.onlyUnshown(pol, shown, s) {
					continue
				}
				if feats[s] == nil {
					feats[s] = map[string]bool{}
				}
				if !feats[s][f.ID] {
					feats[s][f.ID] = true
					cands = append(cands, cand{f.ID, s, files[fid]})
				}
			}
		}
	}
	for _, c := range cands {
		if len(feats[c.sym]) <= ruleShareMax {
			rr := out[c.feature]
			rr.add(c.sym, c.rk)
			out[c.feature] = rr
		}
	}
}

// onlyUnshown: the symbol has cards and none of them is shown yet.
func (ix *index) onlyUnshown(pol policies, shown cardSet, s int64) bool {
	cards := pol.bySym[ix.symbols[s].path]
	if len(cards) == 0 {
		return false
	}
	for _, c := range cards {
		if shown[c] {
			return false
		}
	}
	return true
}

// typesByName maps a type name to its type symbols.
func (ix *index) typesByName() map[string][]int64 {
	out := map[string][]int64{}
	for _, id := range sortedIDs(ix.symbols) {
		if s := ix.symbols[id]; typeKinds[s.kind] {
			out[s.name] = append(out[s.name], id)
		}
	}
	return out
}

// requestTypes are the types a route's own function takes (the names in its
// parameter list: `create(@Body() dto: CreateOrderDto)`,
// `create(@RequestBody @Valid CreateOrderRequest req)`) and the types those
// name, within typeRefDepth. Only for a route whose handler is its own
// function (not a router function registering many routes).
func (ix *index) requestTypes(ctx context.Context, db *sql.DB, r *route, text func(int64) (string, error), types map[string][]int64) ([]int64, error) {
	h := ix.symbols[r.handler]
	if h == nil || (h.kind != "method" && h.kind != "function") {
		return nil, nil
	}
	if _, ok, err := ix.routeSpan(ctx, db, r); err != nil || ok {
		return nil, err
	}
	return ix.paramTypes(h, text, types)
}

// paramTypes are the types function h takes (the names in its parameter
// list) and the types those name, within typeRefDepth.
func (ix *index) paramTypes(h *symbol, text func(int64) (string, error), types map[string][]int64) ([]int64, error) {
	src, err := text(h.fileID)
	if err != nil {
		return nil, err
	}
	params := paramText(src, h.line, h.name)
	var out []int64
	seen := map[int64]bool{}
	frontier := ix.namedTypes(params, h.fileID, types, seen)
	for depth := 0; len(frontier) > 0; depth++ {
		out = append(out, frontier...)
		if depth == typeRefDepth {
			break
		}
		var next []int64
		for _, t := range frontier {
			body, err := text(ix.symbols[t].fileID)
			if err != nil {
				return nil, err
			}
			next = append(next, ix.namedTypes(ix.typeHead(body, t), ix.symbols[t].fileID, types, seen)...)
		}
		frontier = next
	}
	return out, nil
}

// RequestTypes are the request types of the function at symbolPath
// ("file#Class.method") in source sourceID — the types its parameter list
// names and the types those name (the 2nd reach of featureChecks, for one
// function) — as symbol paths. A change to the function touches their
// input rules. nil when the symbol is not a function in the index.
func RequestTypes(ctx context.Context, db *sql.DB, sourceID, symbolPath string) ([]string, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	file, _, _ := strings.Cut(symbolPath, "#")
	fid, ok := ix.fileByPath[pathKey(sourceID, file)]
	if !ok {
		return nil, nil
	}
	var h *symbol
	for _, s := range ix.fileSyms[fid] {
		if sy := ix.symbols[s]; sy.path == symbolPath && (sy.kind == "method" || sy.kind == "function") {
			h = sy
			break
		}
	}
	if h == nil {
		return nil, nil
	}
	ts, err := ix.paramTypes(h, func(id int64) (string, error) { return ix.content(ctx, db, id) }, ix.typesByName())
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, ix.symbols[t].path)
	}
	return out, nil
}

// namedTypes are the type symbols the identifiers of s name, as seen from
// file from: declared there, in a file it imports or in its folder (a
// package that needs no import), or re-exported to it by index files.
func (ix *index) namedTypes(s string, from int64, types map[string][]int64, seen map[int64]bool) []int64 {
	var out []int64
	ff := ix.files[from]
	imports := ix.fileImports[from]
	for _, w := range identRe.FindAllString(s, -1) {
		for _, t := range types[w] {
			tf := ix.files[ix.symbols[t].fileID]
			if seen[t] || tf == nil {
				continue
			}
			// declared here, imported, in the same folder — or re-exported
			// to it through index files (a package's types: '@scope/api-types')
			near := tf.id == from || slices.Contains(imports, tf.id) ||
				(tf.sourceID == ff.sourceID && path.Dir(tf.path) == path.Dir(ff.path)) || ix.reExported(from, tf.id)
			if near {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return out
}

// typeHead is a type's text up to the next symbol of its file: the
// declaration with its base types and fields.
func (ix *index) typeHead(src string, t int64) string {
	sy := ix.symbols[t]
	end := 0
	for _, o := range ix.fileSyms[sy.fileID] {
		if l := ix.symbols[o].line; l > sy.line {
			end = l - 1
			break
		}
	}
	return lineRange(src, sy.line, end)
}

// lineRange is lines [from, to] of src (1-based; to 0 = the end).
func lineRange(src string, from, to int) string {
	lines := strings.Split(src, "\n")
	if to <= 0 || to > len(lines) {
		to = len(lines)
	}
	if from < 1 || from > to {
		return ""
	}
	return strings.Join(lines[from-1:to], "\n")
}

// paramText is the parameter list of the function name declared from line
// on: the text between the parentheses after its name (decorators before
// the name are skipped, nested parentheses kept).
func paramText(src string, line int, name string) string {
	seg := lineRange(src, line, line+paramLookAhead)
	re, err := regexp.Compile(`\b` + regexp.QuoteMeta(name) + `\s*(?:<[^>()]*>\s*)?\(`)
	if err != nil {
		return ""
	}
	loc := re.FindStringIndex(seg)
	if loc == nil {
		return ""
	}
	depth := 0
	for i := loc[1] - 1; i < len(seg); i++ {
		switch seg[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return seg[loc[1]:i]
			}
		}
	}
	return ""
}

// key identifies the card links (they change outside the graph run).
func (p policies) key() string {
	h := fnv.New64a()
	for _, k := range sortedKeys(p.bySym) {
		h.Write([]byte(k + "\x00" + strings.Join(p.bySym[k], ",") + "\x01"))
	}
	return strconv.FormatUint(h.Sum64(), 36)
}

// featureListKey identifies a feature list by its features and their APIs.
func featureListKey(list []Feature) string {
	h := fnv.New64a()
	for _, f := range list {
		h.Write([]byte(f.ID + "\x00"))
		for _, r := range f.Routes {
			h.Write([]byte(r.Key + "\x01"))
		}
	}
	return strconv.FormatUint(h.Sum64(), 36)
}

// TypePlace is a type symbol: where its declaration is.
type TypePlace struct {
	Source string // source name
	Path   string // file path
	Symbol string // symbol path ("file#Name")
}

// StepRequestTypes are the request types of the chain's handler — the
// function under its first route step — and the types those name (the
// shape the request is checked against: `update(@Body() dto: UpdateDto)`),
// at most limit of them, in the order of its parameter list.
func StepRequestTypes(ctx context.Context, db *sql.DB, steps []Step, limit int) ([]TypePlace, error) {
	route := ""
	var h *symbol
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	for _, st := range steps {
		if route == "" && st.Kind == "route" {
			route = st.ID
			continue
		}
		if route != "" && st.Parent == route && strings.HasPrefix(st.Ref, "s") {
			id, err := strconv.ParseInt(st.Ref[1:], 10, 64)
			if err != nil {
				return nil, nil
			}
			if s := ix.symbols[id]; s != nil && (s.kind == "method" || s.kind == "function") {
				h = s
			}
			break
		}
	}
	if h == nil {
		return nil, nil
	}
	ts, err := ix.paramTypes(h, func(id int64) (string, error) { return ix.content(ctx, db, id) }, ix.typesByName())
	if err != nil {
		return nil, err
	}
	importers := map[int64]int{}
	for _, tos := range ix.fileImports {
		for _, to := range tos {
			importers[to]++
		}
	}
	var out []TypePlace
	for _, t := range ts {
		s := ix.symbols[t]
		f := ix.files[s.fileID]
		if importers[f.id] > sharedTypeImporters || len(out) == limit {
			continue // a request type every handler takes (the logged-in request) says nothing of this one
		}
		out = append(out, TypePlace{Source: ix.sourceName(f.sourceID), Path: f.path, Symbol: s.path})
	}
	return out, nil
}

// sharedTypeImporters: a type file imported by more files is the code base's
// common one, not a feature's request shape.
const sharedTypeImporters = 20

// reExportHops: index files followed from an import to the file declaring
// a type (package entry → dto/index → the dto).
const reExportHops = 3

// reExported: file to is reached from file from through index files it
// imports (index.ts re-exporting), within reExportHops.
func (ix *index) reExported(from, to int64) bool {
	frontier := ix.fileImports[from]
	seen := map[int64]bool{}
	for hop := 0; hop < reExportHops && len(frontier) > 0; hop++ {
		var next []int64
		for _, f := range frontier {
			fl := ix.files[f]
			if seen[f] || fl == nil || !isIndexFile(fl.path) {
				continue
			}
			seen[f] = true
			for _, g := range ix.fileImports[f] {
				if g == to {
					return true
				}
				next = append(next, g)
			}
		}
		frontier = next
	}
	return false
}

func isIndexFile(p string) bool {
	base := path.Base(p)
	return strings.HasPrefix(base, "index.") || strings.HasPrefix(base, "mod.")
}
