package ask

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/narrate"
)

// SourceFlow is pack evidence taken from the static call chain of the API the
// question is about: each step's code, in call order (route → handler →
// services → tables). It goes first, so "how does X work" questions stand on
// the entry point and its chain rather than on files that only share words.
const SourceFlow = "flow"

const (
	flowCandidates = 12  // API start points traced before one is picked
	flowRoutePool  = 400 // routes matching the words, scored by name before tracing
	flowDepth      = 4   // trace depth
	flowMaxSteps   = 14  // steps kept in the pack's chain (callers included)
	flowMaxItems   = 8   // pack items the chain may take
	flowScore      = 1000
	minFlowShare   = 0.05 // a chain none of whose repositories holds this share of the evidence is off-topic
)

// PackFlow is the call chain the pack stands on (static analysis, not the
// model): the answer shows it as its flow, each step linked to its evidence.
type PackFlow struct {
	Start  string      `json:"start"` // route key "<source>:<METHOD> <path>"
	Label  string      `json:"label"` // "POST /auth/login"
	Steps  []FlowStep  `json:"steps"` // pre-order; the first caller (screen) first when there is one
	More   int         `json:"more"`  // steps of the trace left out
	Others []FlowStart `json:"others,omitempty"`
}

// FlowStart is another API the question matched (shown as a switch).
type FlowStart struct {
	Start string `json:"start"`
	Label string `json:"label"`
}

// FlowStep is one step of the chain. Ref is the pack item holding its code ("" for tables).
type FlowStep struct {
	ID     string `json:"id"`
	Parent string `json:"parent,omitempty"`
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Sub    string `json:"sub,omitempty"`
	Source string `json:"source"`
	Op     string `json:"op,omitempty"`
	Target string `json:"target,omitempty"` // map target (file key)
	Ref    string `json:"ref,omitempty"`
	Caller bool   `json:"caller,omitempty"` // the screen or API client that calls the start (above the chain)
}

// flowAlias maps question words to the words code names use.
var flowAlias = map[string]string{"sign": "login", "signs": "login", "signin": "login", "sign-in": "login", "sign_in": "login",
	"signup": "register", "sign-up": "register", "sign_up": "register", "registered": "register", "registration": "register"}

// flowTerms are the concepts as seed terms, with English stems and aliases added.
func flowTerms(concepts []Concept) []flow.SeedTerm {
	var out []flow.SeedTerm
	for _, c := range concepts {
		w := 1
		if c.Ident {
			w = 2
		}
		terms := append([]string{}, c.Terms...)
		for _, t := range c.Terms {
			l := strings.ToLower(t)
			if a, ok := flowAlias[l]; ok {
				terms = append(terms, a)
			}
			for _, suf := range []string{"ed", "ing", "s"} {
				if s := strings.TrimSuffix(l, suf); s != l && len(s) >= 4 {
					terms = append(terms, s)
				}
			}
		}
		out = append(out, flow.SeedTerm{Key: c.Key, Terms: uniqueSorted(terms), Weight: w})
	}
	return out
}

// flowBroad are concepts nearly every API touches ("user" is in UserService,
// /users, sys_user): they never decide which chain the question is about.
var flowBroad = map[string]bool{"user": true, "users": true, "사용자": true, "유저": true, "회원": true, "account": true, "team": true, "팀": true}

func broadConcept(t flow.SeedTerm) bool {
	if flowBroad[strings.ToLower(t.Key)] {
		return true
	}
	for _, s := range t.Terms {
		if flowBroad[strings.ToLower(s)] {
			return true
		}
	}
	return false
}

// coveredBy is the weight of the (non-action, non-broad) concepts whose terms
// appear in text, earlier concepts of the question weighing a little more.
// strict counts only terms of 5+ letters (a route path is full of "auth", "role").
func coveredBy(terms []flow.SeedTerm, text string, strict bool) int {
	text = strings.ToLower(text)
	n := 0
	for i, t := range terms {
		if flow.IsActionWord(t.Key) || broadConcept(t) {
			continue
		}
		for _, s := range t.Terms {
			s = strings.ToLower(s)
			size := len([]rune(s))
			if size < 3 || (strict && size < 5 && size == len(s)) {
				continue
			}
			if hasTerm(text, s, strict) {
				n += 10 + max(len(terms)-i, 0)
				break
			}
		}
	}
	return n
}

// hasTerm: an ASCII term in strict mode must be a whole word of the text
// ("signin" is not in "/signing-secret", "login" is in "/kiosk/login");
// otherwise, and for Korean, any substring counts.
func hasTerm(text, term string, strict bool) bool {
	if !strict || term != asciiLower(term) {
		return strings.Contains(text, term)
	}
	norm := func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }
	want := strings.Join(strings.FieldsFunc(term, norm), "")
	words := strings.FieldsFunc(text, norm)
	for i := range words {
		joined := ""
		for j := i; j < len(words) && len(joined) < len(want); j++ {
			joined += words[j]
			if joined == want || joined == want+"s" || joined == want+"es" {
				return true
			}
		}
	}
	return false
}

// resourceIs: the last literal segment of the route path is a concept term
// itself (or its plural): the API of that resource, not of a part of it.
func resourceIs(label string, terms []flow.SeedTerm) bool {
	_, p, _ := strings.Cut(label, " ")
	segs := strings.Split(strings.Trim(p, "/"), "/")
	last := ""
	for _, sg := range segs {
		if sg != "" && !strings.HasPrefix(sg, ":") && !strings.HasPrefix(sg, "{") {
			last = strings.ToLower(sg)
		}
	}
	for _, t := range terms {
		if flow.IsActionWord(t.Key) || broadConcept(t) {
			continue
		}
		for _, w := range t.Terms {
			w = strings.ToLower(w)
			if len(w) >= 3 && (last == w || last == w+"s" || last == w+"es") {
				return true
			}
		}
	}
	return false
}

// asciiLower lowercases term when it is ASCII only ("" for anything else).
func asciiLower(term string) string {
	for _, r := range term {
		if r > 127 {
			return ""
		}
	}
	return strings.ToLower(term)
}

// packHints is what the other sources found: the files they point at and
// each repository's share of them, so the chain is picked where the
// evidence already is.
type packHints struct {
	files map[string]bool    // "<source>:<path>"
	share map[string]float64 // source → share of the items
}

type traced struct {
	seed  flow.Seed
	key   string
	tr    flow.Trace
	score int
}

// pickFlow traces the APIs the question matched and keeps the one whose name
// carries the question's subject, preferring chains through files the other
// sources found. APIs of a repository the evidence hardly touches are not taken.
func pickFlow(ctx context.Context, db *sql.DB, terms []flow.SeedTerm, hints packHints, want intent, named map[string]flow.Seed, nameHit map[string]int) (*traced, []traced, error) {
	seeds, err := flow.RouteSeeds(ctx, db, terms, flowRoutePool)
	if err != nil {
		return nil, nil, err
	}
	// APIs of the features named with the question's words join even when their
	// path says none of them (the dispatch feature's POST /shop/dispatch-jobs)
	seen := map[string]bool{}
	for _, sd := range seeds {
		seen[seedKey(sd)] = true
	}
	for _, k := range sortedKeys(named) {
		if !seen[k] {
			seeds = append(seeds, named[k])
		}
	}
	// cheap name score first, then trace only the best few
	type cand struct {
		seed  flow.Seed
		label int
		pre   int
	}
	var cands []cand
	for _, sd := range seeds {
		path := coveredBy(terms, sd.Label, true)
		byName := nameHit[seedKey(sd)]
		label := max(path, byName)
		if label == 0 {
			continue
		}
		pre := label * 100
		if path > 0 && byName > 0 {
			pre += 20 // the path and the feature's business name both say it
		}
		if resourceIs(sd.Label, terms) || resourceIs(dropVerb(sd.Label, want), terms) {
			pre += 8 // /shop/orders over /shop/order-items (and /shop/orders/new for a create question)
		}
		pre += want.score(sd.Label) + pathFocus(sd.Label, terms, want)*3
		cands = append(cands, cand{seed: sd, label: label, pre: pre})
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].pre > cands[j].pre })
	var list []traced
	for _, c := range cands[:min(len(cands), flowCandidates)] {
		sd := c.seed
		key := seedKey(sd)
		source, _, _ := strings.Cut(key, ":")
		tr, err := flow.TraceFeature(ctx, db, "", key, flowDepth)
		if errors.Is(err, flow.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if len(tr.Steps) < 2 {
			continue
		}
		var text strings.Builder
		overlap := 0
		share := hints.share[source]
		for _, st := range append(append([]flow.Step{}, tr.Callers...), tr.Steps...) {
			text.WriteString(" " + st.Label)
			if st.Impact != "" && hints.files[st.Impact] {
				overlap++
			}
			// the evidence may sit in the screens that call this API (another
			// repository): the chain counts as touched through any of its steps
			share = max(share, hints.share[st.Source])
		}
		if len(hints.share) > 0 && share == 0 {
			continue // no repository of the chain holds any of the evidence
		}
		score := c.pre + min(overlap, 3)*10 + coveredBy(terms, text.String(), false) + int(share*10)
		if share < minFlowShare {
			score -= 50
		}
		// what screens call is what "how does X work" is about
		score += min(len(tr.Callers), 5) * 2
		list = append(list, traced{seed: sd, key: key, tr: tr, score: score})
	}
	if len(list) == 0 {
		return nil, nil, nil
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].score > list[j].score })
	return &list[0], list[1:], nil
}

// hintsFrom reads the best candidates of the other sources.
func (s searcher) hintsFrom(ctx context.Context, bySource map[string][]Item) (packHints, error) {
	h := packHints{files: map[string]bool{}, share: map[string]float64{}}
	names := map[string]string{}
	snaps, err := s.snapshotBySource(ctx)
	if err != nil {
		return h, err
	}
	for name, id := range snaps {
		names[id] = name
	}
	total := 0
	for _, src := range []string{SourceCard, SourceSymbol, SourceCode} {
		list := bySource[src]
		for _, it := range list[:min(len(list), 8)] {
			l := it.Evidence.Locator
			name := names[l.SnapshotID]
			if it.Evidence.Kind != evidence.KindCodeSpan || name == "" {
				continue
			}
			h.files[name+":"+l.Path] = true
			h.share[name]++
			total++
		}
	}
	for k := range h.share {
		h.share[k] /= float64(total)
	}
	return h, nil
}

// flowItems finds the question's call chain and turns its steps' code into
// pack items (scores descending in call order, so refs follow the chain). It
// also returns the whole traced chain (the impact map reads its tables). An
// impact question keeps only the chain's entry: its verb ("추가하면") is the
// change to the code, not what the API does.
func (s searcher) flowItems(ctx context.Context, bySource map[string][]Item) ([]Item, *PackFlow, []flow.Step, error) {
	terms := flowTerms(s.concepts)
	hints, err := s.hintsFrom(ctx, bySource)
	if err != nil {
		return nil, nil, nil, err
	}
	want, maxItems := intentOf(s.question), flowMaxItems
	if s.impact {
		want, maxItems = "", impactFlowItems
	}
	features, _, err := narrate.Features(ctx, s.db)
	if err != nil {
		return nil, nil, nil, err
	}
	named, nameHit := featureSeeds(features, terms, s.question)
	best, others, err := pickFlow(ctx, s.db, terms, hints, want, named, nameHit)
	if err != nil || best == nil {
		return nil, nil, nil, err
	}
	tr := best.tr
	steps := append([]flow.Step{}, tr.Callers[:min(1, len(tr.Callers))]...)
	steps = append(steps, tr.Steps...)
	more := max(len(steps)-flowMaxSteps, 0)
	steps = steps[:min(len(steps), flowMaxSteps)]
	ids := make([]string, 0, len(steps))
	for _, st := range steps {
		if st.Kind != "table" {
			ids = append(ids, st.ID)
		}
	}
	callerTrace := flow.Trace{Steps: steps}
	spans, err := flow.StepSpans(ctx, s.db, callerTrace, ids)
	if err != nil {
		return nil, nil, nil, err
	}
	snaps, err := s.snapshotBySource(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	pf := &PackFlow{Start: best.key, Label: best.seed.Label, More: more}
	for _, o := range others[:min(2, len(others))] {
		pf.Others = append(pf.Others, FlowStart{Start: o.key, Label: o.seed.Label})
	}
	var items []Item
	byPlace := map[string]int{} // snapshot:path:start → item index
	for n, st := range steps {
		fs := FlowStep{Caller: n < len(tr.Callers[:min(1, len(tr.Callers))]), ID: st.ID, Parent: st.Parent, Kind: st.Kind, Label: st.Label, Sub: st.Sub, Source: st.Source, Op: st.Op, Target: st.Impact}
		if sp, ok := spans[st.ID]; ok && len(items) < maxItems {
			if snap := snaps[sp.Source]; snap != "" {
				idx, err := s.flowItem(ctx, &items, byPlace, snap, sp, best.seed.Matched)
				if err != nil {
					return nil, nil, nil, err
				}
				if idx >= 0 {
					fs.Ref = "#" + strconv.Itoa(idx) // resolved to E<n> after refs are assigned
				}
			}
		}
		pf.Steps = append(pf.Steps, fs)
	}
	people, err := s.peopleItems(ctx, features, best.key, flowScore-flowMaxItems-1)
	if err != nil {
		return nil, nil, nil, err
	}
	return append(items, people...), pf, append(append([]flow.Step{}, tr.Callers...), tr.Steps...), nil
}

// flowItem adds the code of one step (the whole function when it is short)
// and returns its item index (-1 when the code is not in the snapshot).
func (s searcher) flowItem(ctx context.Context, items *[]Item, byPlace map[string]int, snap string, sp flow.StepSpan, matched []string) (int, error) {
	start, end, symbol := sp.Start, sp.End, ""
	sym, err := evidence.SymbolAt(ctx, s.db, snap, sp.Path, sp.Start)
	switch {
	case err == nil && sym.EndLine-sym.StartLine < maxSpanLines && sym.StartLine >= sp.Start-2:
		start, end, symbol = sym.StartLine, sym.EndLine, sym.SymbolPath
	case err != nil && !errors.Is(err, evidence.ErrNotFound):
		return -1, err
	}
	place := snap + ":" + sp.Path + ":" + strconv.Itoa(start)
	if i, ok := byPlace[place]; ok {
		return i, nil
	}
	ev, ok, err := s.codeSpan(ctx, snap, sp.Path, max(start, 1), end, symbol)
	if err != nil || !ok {
		return -1, err
	}
	i := len(*items)
	*items = append(*items, Item{Source: SourceFlow, Score: flowScore - i, Matched: matched, Evidence: ev})
	byPlace[place] = i
	return i, nil
}

// snapshotBySource maps a source name to its snapshot in the pack's group.
func (s searcher) snapshotBySource(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	if len(s.snapshots) == 0 {
		return out, nil
	}
	args := make([]any, len(s.snapshots))
	for i, id := range s.snapshots {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT src.name, sn.id FROM snapshots sn JOIN sources src ON src.id = sn.source_id WHERE sn.id IN (`+placeholders(len(args))+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, id string
		if err := rows.Scan(&name, &id); err != nil {
			return nil, err
		}
		out[name] = id
	}
	return out, rows.Err()
}

// flowPrompt is the chain as the model reads it, after the evidence.
func flowPrompt(pf *PackFlow) string {
	if pf == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nCall chain found by static analysis (order of calls; describe behavior in this order):\n")
	depth := map[string]int{}
	for _, st := range pf.Steps {
		d := 0
		if st.Parent != "" {
			d = depth[st.Parent] + 1
		}
		depth[st.ID] = d
		b.WriteString(strings.Repeat("  ", d) + "- " + st.Kind + " " + st.Label)
		if st.Op != "" {
			b.WriteString(" (" + st.Op + ")")
		}
		if st.Ref != "" {
			b.WriteString(" [" + st.Ref + "]")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// linkFlow turns the chain's "#<index into flow items>" refs into the pack refs (E<n>).
func linkFlow(pf *PackFlow, flowItems, items []Item) *PackFlow {
	if pf == nil {
		return nil
	}
	refOf := map[string]string{}
	for _, it := range items {
		refOf[it.key()] = it.Ref
	}
	for i, st := range pf.Steps {
		if !strings.HasPrefix(st.Ref, "#") {
			continue
		}
		n, err := strconv.Atoi(st.Ref[1:])
		if err != nil || n >= len(flowItems) {
			pf.Steps[i].Ref = ""
			continue
		}
		pf.Steps[i].Ref = refOf[flowItems[n].key()]
	}
	return pf
}

// intent is what the question wants done to the thing: the API method (and
// path words) that fits it. "" = how it works in general.
// seedKey is the route key "<source>:<METHOD> <path>" of an API seed.
func seedKey(sd flow.Seed) string {
	source, _, _ := strings.Cut(sd.Target, ":")
	return source + ":" + sd.Label
}

// featureSeeds are the APIs of the features whose business name (or, half as
// much when the name says nothing, the other words of their screens) carries
// the question's concepts, with that weight per route key. A name with words
// the question does not have weighs less. A feature's name is people's word for it,
// so "출고" finds the API its path calls "dispatch-jobs".
func featureSeeds(list []flow.Feature, terms []flow.SeedTerm, question string) (map[string]flow.Seed, map[string]int) {
	seeds, hit := map[string]flow.Seed{}, map[string]int{}
	for _, f := range list {
		if !f.Named {
			continue // a code word is no better than the path itself
		}
		w := nameCover(terms, f.Name, question)
		if w > 0 && !allCovered(terms, f.Name) {
			w = w * 3 / 4 // "통합 결제" says more than "결제" asked
		}
		if w == 0 {
			w = nameCover(terms, strings.Join(f.Words, " "), question) / 2 // the screens' other words, when the name says nothing
		}
		if w == 0 {
			continue
		}
		for _, r := range f.Routes {
			if w <= hit[r.Key] {
				continue
			}
			hit[r.Key] = w
			source, _, _ := strings.Cut(r.Key, ":")
			seeds[r.Key] = flow.Seed{Kind: flow.SeedAPI, Target: source + ":" + strings.TrimPrefix(r.Target, source+":"), Label: r.Label}
		}
	}
	return seeds, hit
}

// nameCover is coveredBy for people's words. A Korean term of two letters
// ("출고", "주문") is a whole business word, not noise; a word of the name
// that is the term counts in full, a longer word holding it ("주문대장" for
// "주문") half. The question's verb noun ("출고" in "출고하면") counts double:
// it is what the question is about, the other nouns are its objects.
func nameCover(terms []flow.SeedTerm, text, question string) int {
	words := strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == '·' || r == '/' || r == ',' })
	n := 0
	for i, t := range terms {
		if flow.IsActionWord(t.Key) || broadConcept(t) {
			continue
		}
		best := 0
		for _, term := range t.Terms {
			if asciiLower(term) != "" || len([]rune(term)) < 2 {
				continue
			}
			w := 10 + max(len(terms)-i, 0)
			if verbNoun(question, term) {
				w *= 2
			}
			for _, word := range words {
				switch {
				case word == term:
					best = max(best, w)
				case strings.Contains(word, term):
					best = max(best, w/2)
				}
			}
		}
		n += best
	}
	return n
}

// verbNoun: the question uses term as its verb ("출고하면", "환불돼?").
func verbNoun(question, term string) bool {
	for _, end := range []string{"하", "한", "해", "되", "된", "돼"} {
		if strings.Contains(question, term+end) {
			return true
		}
	}
	return false
}

// allCovered: every word of the name holds one of the question's terms.
func allCovered(terms []flow.SeedTerm, name string) bool {
	for _, word := range strings.FieldsFunc(name, func(r rune) bool { return r == ' ' || r == '·' || r == '/' || r == ',' }) {
		hit := false
		for _, t := range terms {
			for _, term := range t.Terms {
				if len([]rune(term)) >= 2 && strings.Contains(strings.ToLower(word), strings.ToLower(term)) {
					hit = true
				}
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

// dropVerb drops a last path segment that is the intent's own verb ("POST /orders/new" → "POST /orders").
func dropVerb(label string, want intent) string {
	i := strings.LastIndex(label, "/")
	if i <= 0 || !want.says(strings.ToLower(label[i+1:])) {
		return label
	}
	return label[:i]
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// pathFocus is how much of the route path is the question's subject: each
// literal segment carrying a concept (or the question's verb: "new" for a
// create question) counts for, each other one against, so "/orders/new"
// comes before "/messages/push/channel/order". Version segments do not count.
func pathFocus(label string, terms []flow.SeedTerm, want intent) int {
	_, p, _ := strings.Cut(label, " ")
	n := 0
	for _, sg := range strings.Split(strings.Trim(p, "/"), "/") {
		low := strings.ToLower(sg)
		if low == "" || strings.HasPrefix(low, ":") || strings.HasPrefix(low, "{") || low == "api" || versionSeg.MatchString(low) {
			continue
		}
		switch {
		case coveredBy(terms, low, true) > 0:
			n += 2
		case want.says(low):
			n++
		default:
			n--
		}
	}
	return min(max(n, -6), 6)
}

var versionSeg = regexp.MustCompile(`^v[0-9]+$`)

// says: the path segment is the intent's own verb ("new" for create, "cancel" for cancel).
func (want intent) says(seg string) bool {
	words := map[intent][]string{
		intentCreate: {"new", "create", "register", "add"},
		intentCancel: {"cancel", "revoke", "void"},
		intentRemove: {"delete", "remove"},
		intentChange: {"update", "edit"},
	}[want]
	for _, w := range words {
		if seg == w || strings.HasPrefix(seg, w+"-") || strings.HasSuffix(seg, "-"+w) {
			return true
		}
	}
	return false
}

type intent string

const (
	intentCreate intent = "create"
	intentRead   intent = "read"
	intentChange intent = "change"
	intentCancel intent = "cancel"
	intentRemove intent = "remove"
)

// intentWords: the question's verbs (Korean and English) → intent. Checked in
// order, so "취소" wins over "바꾸" in "취소하면 어디가 바뀌어".
var intentWords = []struct {
	in    intent
	words []string
}{
	{intentCancel, []string{"취소", "철회", "cancel", "revoke", "void"}},
	{intentRemove, []string{"삭제", "지우", "지워", "없애", "제거", "delete", "remove"}},
	{intentCreate, []string{"등록", "저장", "만들", "생성", "추가", "접수하", "create", "add", "save", "register"}},
	{intentChange, []string{"수정", "변경", "고치", "바꾸", "바꿔", "update", "edit", "change"}},
	{intentRead, []string{"조회", "보여", "목록", "검색", "불러", "list", "show", "search", "find"}},
}

func intentOf(question string) intent {
	q := strings.ToLower(question)
	for _, iw := range intentWords {
		for _, w := range iw.words {
			if strings.Contains(q, w) {
				return iw.in
			}
		}
	}
	return ""
}

// score is how well an API ("PATCH /a/:id/cancel") fits the intent. Without an
// intent, making the thing (POST) is the usual "how does it work".
func (want intent) score(label string) int {
	method, path, _ := strings.Cut(label, " ")
	path = strings.ToLower(path)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(path, w) {
				return true
			}
		}
		return false
	}
	switch want {
	case intentCancel:
		switch {
		case method == "GET":
			return 0 // reading cancelled ones is not cancelling
		case has("cancel", "revoke", "void"):
			return 30
		case method == "PATCH" || method == "PUT":
			return 12
		case method == "DELETE":
			return 10
		}
	case intentRemove:
		switch {
		case method == "GET":
			return 0
		case method == "DELETE" || has("delete", "remove"):
			return 30
		case method == "PATCH" || method == "PUT":
			return 5
		}
	case intentChange:
		if method == "PATCH" || method == "PUT" {
			return 20
		}
	case intentRead:
		if method == "GET" {
			return 20 - min(strings.Count(path, "/"), 5) // the list itself over its sub-lists
		}
	case intentCreate:
		switch {
		case method == "GET":
			return -20 // reading what was made is not making it
		case method == "POST" && !has("cancel", "delete", "remove", "refund"):
			return 20
		}
	default:
		switch {
		case method == "POST":
			return 7
		case method != "GET":
			return 5
		}
	}
	return 0
}
