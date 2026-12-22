package ask

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/narrate"
)

// SourceFlow is pack evidence taken from the static call chain of the API the
// question is about: each step's code, in call order (route → handler →
// services → tables). It goes first, so "how does X work" questions stand on
// the entry point and its chain rather than on files that only share words.
const SourceFlow = "flow"

const (
	flowCandidates = 12           // API start points traced before one is picked
	flowRoutePool  = 400          // routes matching the words, scored by name before tracing
	flowDepth      = 4            // trace depth
	flowMaxSteps   = 14           // steps kept in the pack's chain (callers included; tables under them do not count)
	flowMaxDirect  = 24           // steps kept down to the main function's own calls (what the feature does)
	flowRuleCalls  = 4            // functions of other files the main function calls that reach no table
	flowListCalls  = 8            // more functions of other files the main function calls, listed by name and place only
	flowDirect     = 3            // trace level of the main function's own calls (route 0, handler 1, main 2)
	flowMaxItems   = 8            // pack items the chain may take (an impact question)
	flowBudget     = MaxItems - 8 // pack items the feature's evidence may take in all (people included): the rest is the other sources'
	// flowLoneBudget: flowBudget of a chain no file of which the other
	// sources found: such a start point was the answer's API for none of the
	// 24 dev feature questions it led (6 of the 15 touched ones), so the
	// other sources keep more room
	// [실측 — wide/dev 기능 40문항, 2026-12-20]
	flowLoneBudget   = MaxItems - 18
	flowCoreItems    = 5 // items of the chain's top steps (callers, route, handler, main function)
	flowTypeItems    = 2 // items of the request types the handler takes (what is sent, its checks)
	flowGuardItems   = 2 // items of guard functions the chain calls (assertNotX)
	flowScreenMax    = 5 // items of the screen sending the request (its files and a payload helper)
	flowScore        = 1000
	minFlowShare     = 0.05 // a chain none of whose repositories holds this share of the evidence is off-topic
	intentFit        = 1000 // an API of the question's verb (10 name points: a much better named one still wins)
	createResource   = 32   // a create question's POST to the collection it names
	uncalledAPI      = 250  // an act's API no code of the workspace calls (2.5 name points)
	legacyAPIPenalty = 5000 // an uncalled API kept for old clients, while a called one fits
	settingsAPI      = 2000 // a settings API, the question saying no setting, while another fits (20 name points)
	// subjectWrites: a chain writing the question's subject table (a chain
	// score, after tracing: more than a route that only names more words —
	// the dojang POST /quotations led the save route by 33)
	// [실측 — F4 정답 대조로 정함, 2026-12-14]
	subjectWrites    = 200
	subjectWriterMax = 4 // APIs storing the subject table joining the candidates
)

// PackFlow is the call chain the pack stands on (static analysis, not the
// model): the answer shows it as its flow, each step linked to its evidence.
type PackFlow struct {
	Start  string      `json:"start"` // route key "<source>:<METHOD> <path>"
	Label  string      `json:"label"` // "POST /auth/login"
	Steps  []FlowStep  `json:"steps"` // pre-order; the first caller (screen) first when there is one
	More   int         `json:"more"`  // steps of the trace left out
	Others []FlowStart `json:"others,omitempty"`
	// Screens are the input screens sending the chain's request (forms
	// people fill), screenAlts+1 at most: the picked one first (Main, the
	// chain's first step), then the others.
	Screens []FlowScreen `json:"screens,omitempty"`
	// Siblings are the other write APIs of the feature the question names
	// (changing, refunding, deleting what the chain's API makes).
	Siblings []FlowStart `json:"siblings,omitempty"`
	// Makers are the other code making the chain's rows (callers of its main
	// function, writers of the tables it inserts into, up to their entries);
	// Reactors the code reacting to the events its main function publishes
	// (trigger definitions and their handlers). Listed by name and place only.
	Makers   []flow.Place `json:"makers,omitempty"`
	Reactors []flow.Place `json:"reactors,omitempty"`
	// Origins are where values the chain reads are computed away from it
	// (flow.Origins): the function computing a column and the save calling it.
	Origins []flow.Place `json:"origins,omitempty"`
	// Upstream is where the request comes from when only another
	// repository's server code sends it (flow.Upstream): the senders up to
	// their entry, the rows they pick up and the code scheduling them.
	Upstream []flow.Place `json:"upstream,omitempty"`
	// Feeds are where the data a screen of the chain shows is pushed from
	// (flowfeeds.go): the realtime message's receiver, the screen's state it
	// fills, the code sending it and the event publishers up to their entry.
	Feeds []flow.Place `json:"feeds,omitempty"`
	// Around are the front-end places around the screens (their parts, the
	// files opening them, the hooks, types and other apps' clients), by
	// place and name only (screenAround).
	Around []FlowPlace `json:"around,omitempty"`
	// Calls are more functions of other files the main function calls that
	// the chain does not show, by name and place only.
	Calls []flow.Place `json:"calls,omitempty"`
	// Path is the chain read as one list: where people press, what it goes
	// through, and under each step where it branches off and what it
	// stores (flowpath.go).
	Path []PathStep `json:"path,omitempty"`
	// PathTotal is the steps of the chain the path was read from, when the
	// path left some out (functions only reading or computing).
	PathTotal int `json:"pathTotal,omitempty"`
	// PathOmitted are the steps the path does not show (up to pathMaxSteps;
	// PathTotal - len(Path) - len(PathOmitted) more), by function and place.
	PathOmitted []PathOmit `json:"pathOmitted,omitempty"`

	// scope is the repositories of the chain when the question names its
	// feature ("수금"): the other evidence is read inside them first.
	scope map[string]bool
	// values are the lookup tables of the chain's long function (an impact
	// question: the values a new one joins).
	values []valueTable
}

// FlowStart is another API the question matched (shown as a switch).
type FlowStart struct {
	Start string `json:"start"`
	Label string `json:"label"`
	Ref   string `json:"ref,omitempty"` // pack item of its handler (siblings)
}

// FlowScreen is a screen sending the chain's request (its root file). Its
// business name is the answer's names[Ref].
type FlowScreen struct {
	Label   string   `json:"label"`             // file name
	Sub     string   `json:"sub,omitempty"`     // path:line of the request hook
	Source  string   `json:"source"`            // repository
	Target  string   `json:"target,omitempty"`  // map target (file key)
	Ref     string   `json:"ref,omitempty"`     // pack item of its form
	Main    bool     `json:"main,omitempty"`    // the picked screen (the chain's first step)
	Entries []string `json:"entries,omitempty"` // files whose template uses it (where people open it), pages first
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
		loose := slices.Contains(c.From, fromGloss) && !c.Ident && !slices.Contains(c.From, fromDict) &&
			!slices.Contains(c.From, fromCard) && !slices.Contains(c.From, fromCode)
		read := slices.Contains(c.From, fromLoan) && !c.Ident && !slices.Contains(c.From, fromDict) &&
			!slices.Contains(c.From, fromCard) && !slices.Contains(c.From, fromGloss)
		out = append(out, flow.SeedTerm{Key: c.Key, Terms: uniqueSorted(terms), Weight: w, Loose: loose, Asked: c.Asked, Read: read})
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

// firstResource is the first resource segment of an API label's path
// ("DELETE /api/v1/users/:id" → users); "" for other text.
func firstResource(label string) string {
	_, p, ok := strings.Cut(label, " ")
	if !ok || !strings.HasPrefix(p, "/") {
		return ""
	}
	for _, sg := range strings.Split(strings.Trim(p, "/"), "/") {
		low := strings.ToLower(sg)
		if low == "" || low == "api" || versionSeg.MatchString(low) {
			continue
		}
		if strings.HasPrefix(low, ":") || strings.HasPrefix(low, "{") {
			return ""
		}
		return low
	}
	return ""
}

// broadHead: one of a broad concept's English words is the path's first
// resource (users for "user").
func broadHead(t flow.SeedTerm, head string) bool {
	if head == "" {
		return false
	}
	for _, s := range t.Terms {
		s = strings.ToLower(s)
		if asciiLower(s) != "" && (head == s || head == s+"s") {
			return true
		}
	}
	return false
}

// coveredBy is the weight of the (non-action, non-broad) concepts whose terms
// appear in text, earlier concepts of the question weighing a little more.
// strict counts only terms of 5+ letters (a route path is full of "auth", "role")
// and lets one word of the path stand for one concept only: "chart" in
// /chart/record-llm is 수리 or 차트, not both. A concept whose word holds
// another's (청구서, 청구) says the same thing again and shares its words.
func coveredBy(terms []flow.SeedTerm, text string, strict bool) int {
	text = strings.ToLower(text)
	weight := func(i int) int {
		w := 10 + max(len(terms)-i, 0)
		if strict && terms[i].Common {
			w /= 2 // "patients" in an ERP path names nearly every API
		}
		return w
	}
	said := map[int]bool{}
	n := 0
	var words []string
	if strict {
		words = strings.FieldsFunc(text, notWordRune)
	}
	// spans[i]: the word spans concept i's ASCII terms take in a strict text
	spans := map[int][][2]int{}
	// what the question asks for ("어떤 요청") tells which chain only when
	// nothing else does
	topical := false
	for _, t := range terms {
		topical = topical || !t.Asked && !flow.IsActionWord(t.Key) && !broadConcept(t)
	}
	head := ""
	if strict {
		head = firstResource(text)
	}
	for i, t := range terms {
		// a broad word ("user") says the API only when it is what the act is
		// done to and the API's own resource ("사용자를 지우면": DELETE
		// /users/:id), not a modifier (수리 of 수리기록 under /charts)
		if flow.IsActionWord(t.Key) || broadConcept(t) && !(t.Object && broadHead(t, head)) || t.Asked && topical {
			continue
		}
		for _, s := range t.Terms {
			s = strings.ToLower(s)
			size := len([]rune(s))
			if size < 3 || (strict && size < 5 && size == len(s) && !shortResource(text, s, t) && t.Weight < 2 && !isAbbrev(s)) {
				// a short word most paths carry ("auth", "role") says nothing —
				// unless the question writes it as code ("pull 을 누르면"):
				// then it is the name it asks about
				continue
			}
			if strict && s == asciiLower(s) {
				spans[i] = append(spans[i], termSpans(words, s)...)
				continue
			}
			if hasTerm(text, s, strict) {
				n += weight(i)
				said[i] = true
				delete(spans, i)
				break
			}
		}
	}
	// a word claimed by one concept is not another's — concepts whose words
	// hold one another (청구서, 청구) are one group and share theirs: match
	// groups to path words, a group taking a word another can give up
	group := make([]int, len(terms))
	for i := range terms {
		group[i] = i
		for j := range i {
			if nests(terms[i].Key, terms[j].Key) {
				group[i] = group[j]
				break
			}
		}
	}
	gspans := map[int][][2]int{}
	for i, sp := range spans {
		gspans[group[i]] = append(gspans[group[i]], sp...)
	}
	owner := map[int]int{}   // word index → group
	held := map[int][2]int{} // group → the span it holds
	var take func(g int, seen map[[2]int]bool) bool
	take = func(g int, seen map[[2]int]bool) bool {
		for _, sp := range gspans[g] {
			// a span touching one already tried in this round (the one being
			// claimed among them) is not free to move to
			busy := false
			for t := range seen {
				busy = busy || sp[0] < t[1] && t[0] < sp[1]
			}
			if busy {
				continue
			}
			seen[sp] = true
			others := map[int]bool{}
			for w := sp[0]; w < sp[1]; w++ {
				if o, ok := owner[w]; ok && o != g {
					others[o] = true
				}
			}
			if len(others) > 1 {
				continue
			}
			freed := true
			for o := range others {
				// o gives the span up when it can hold another one
				old := held[o]
				for w := old[0]; w < old[1]; w++ {
					delete(owner, w)
				}
				if !take(o, seen) {
					for w := old[0]; w < old[1]; w++ {
						owner[w] = o
					}
					held[o] = old
					freed = false
				}
			}
			if !freed {
				continue
			}
			for w := sp[0]; w < sp[1]; w++ {
				owner[w] = g
			}
			held[g] = sp
			return true
		}
		return false
	}
	got := map[int]bool{}
	for g := range terms {
		if len(gspans[g]) > 0 {
			got[g] = take(g, map[[2]int]bool{})
		}
	}
	for i := range terms {
		if len(spans[i]) > 0 && got[group[i]] {
			n += weight(i)
			said[i] = true
		}
	}
	// a word the question writes as code weighs double beside the question's
	// thing ("워크플로우를 archive 하면" → /workflows/:id/archive), or anywhere
	// when the thing is itself written as code ("Git 연동에서 pull"); not on
	// another thing's API (예약 cancel → a cancel of a subscription)
	lead := slices.IndexFunc(terms, func(t flow.SeedTerm) bool { return t.Lead })
	for i := range said {
		if lead >= 0 && (said[lead] || terms[lead].Weight > 1) && terms[i].Weight > 1 {
			n += weight(i) * (terms[i].Weight - 1)
		}
	}
	return n
}

// nests: one word holds the other (청구서, 청구).
func nests(a, b string) bool {
	return a != "" && b != "" && (strings.Contains(a, b) || strings.Contains(b, a))
}

func notWordRune(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }

// termSpans: where the ASCII term stands in words, as [first, end) spans
// (whole words, joined across separators: "overhaul-room" for overhaulroom;
// plural "s"/"es" allowed).
func termSpans(words []string, term string) [][2]int {
	want := strings.Join(strings.FieldsFunc(term, notWordRune), "")
	var out [][2]int
	for i := range words {
		joined := ""
		for j := i; j < len(words) && len(joined) < len(want); j++ {
			joined += words[j]
			if joined == want || joined == want+"s" || joined == want+"es" {
				out = append(out, [2]int{i, j + 1})
				break
			}
		}
	}
	return out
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

// lastSegment is the last literal segment of a route label's path,
// lowercased ("POST /waiting/:id/call" → "call").
func lastSegment(label string) string {
	_, p, _ := strings.Cut(label, " ")
	last := ""
	for _, sg := range strings.Split(strings.Trim(p, "/"), "/") {
		if sg != "" && !strings.HasPrefix(sg, ":") && !strings.HasPrefix(sg, "{") {
			last = strings.ToLower(sg)
		}
	}
	return last
}

// resourceIs: the last literal segment of the route path is a concept term
// itself (or its plural): the API of that resource, not of a part of it.
func resourceIs(label string, terms []flow.SeedTerm) bool {
	last := lastSegment(label)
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

// shortResource: a short code word of a Korean word (태그 → tag) is what a
// path acts on when it is the path's last resource (PUT /workflows/:id/tags),
// not when it passes through on the way to another (/indemnity/link/:token/
// claim/lookup-sessions for 링크). A word typed as is or common says nothing.
func shortResource(text, s string, t flow.SeedTerm) bool {
	if t.Common || asciiLower(t.Key) != "" || !strings.Contains(text, "/") {
		return false
	}
	last := lastSegment(text)
	return last == s || last == s+"s" || last == s+"es"
}

// preScore is the cheap score of an API start before tracing: how much its
// path or its feature's business name (byName) carries the question's
// subject, then how well its method and path fit the question's verb.
// label is the name part (0 = the API says nothing of the question).
func preScore(label string, terms []flow.SeedTerm, want intent, byName int, main bool) (int, int) {
	// the means the question names ("태블릿으로 쓴") is how the thing is
	// reached, not the thing: every path under /tablet says it
	path := coveredBy(withoutMeans(terms), label, true)
	name := max(path, byName)
	if name == 0 {
		return 0, 0
	}
	pre := name * 100
	if path > 0 && byName > 0 {
		pre += 20 // the path and the feature's business name both say it
	}
	if main && want != intentRead {
		// the main API of the feature the question names: "수금" is what
		// POST /v2/receipts does, not what the 청구 module's /after/receipts does
		pre += 25
	}
	if resourceIs(label, terms) || resourceIs(dropVerb(label, want), terms) {
		pre += 8 // /shop/orders over /shop/order-items (and /shop/orders/new for a create question)
		if want == intentCreate && strings.HasPrefix(label, "POST ") {
			// making the thing is POSTing to its own collection, not a
			// transition of one (POST /appointments over /booking-requests/confirm)
			pre += createResource
		}
	}
	if want.score(label) > 0 && objectSaid(label, terms) {
		// the question's verb says which method it is about: "접수하면" is
		// making a reception (POST /waiting), not editing one whose path
		// happens to carry more of the question's words
		pre += intentFit
	}
	return name, pre + want.score(label) + pathFocus(label, terms, want)*3
}

// withoutMeans keeps the means and effects (markMeans) in their places with
// no words: they say nothing of an API, and the other words weigh as before.
func withoutMeans(terms []flow.SeedTerm) []flow.SeedTerm {
	out := slices.Clone(terms)
	for i := range out {
		if out[i].Means {
			out[i].Terms = nil
		}
	}
	return out
}

// markMeans marks the words the question says only as a means, with (으)로
// before a verb ("태블릿으로 환자가 쓴"): how the thing is done, not what.
// A word the question also says otherwise ("태그를 … 태그로") is what too.
// The words of an example ("프로젝트 에디터 같은 역할", "보호자번호처럼")
// are marked too: they show which one, not what the question is about.
func markMeans(terms []flow.SeedTerm, question string) []flow.SeedTerm {
	out := slices.Clone(terms)
	examples := exampleWords(question)
	for i, t := range out {
		n := strings.Count(question, t.Key)
		if n == 0 {
			continue
		}
		means := 0
		for _, p := range []string{t.Key + "으로 ", t.Key + "로 "} {
			means += strings.Count(question, p)
		}
		for _, w := range examples {
			means += strings.Count(w, t.Key)
		}
		out[i].Means = means >= n
	}
	markEffects(out, question)
	lower, lead, at := strings.ToLower(question), -1, len(question)
	for i, t := range out {
		if t.Means || t.Asked || flow.IsActionWord(t.Key) || broadConcept(t) {
			continue
		}
		if j := strings.Index(lower, strings.ToLower(t.Key)); j >= 0 && j < at {
			lead, at = i, j
		}
	}
	if lead >= 0 {
		out[lead].Lead = true
	}
	return out
}

// nounsInMyeon are nouns ending in 면 that are no condition (화면에서 …).
var nounsInMyeon = map[string]bool{"화면": true, "측면": true, "전면": true, "표면": true, "방면": true,
	"국면": true, "정면": true, "장면": true, "단면": true, "지면": true, "이면": true, "내면": true,
	"외면": true, "반면": true, "면": true}

// conditionEnd is where the question's first condition clause ends ("크리덴셜을
// 지우면 | 그걸 쓰던 워크플로우는"): just after its first word ending in 면 that
// is not a noun; -1 when it has none.
func conditionEnd(question string) int {
	at := 0
	for _, w := range strings.Fields(question) {
		j := strings.Index(question[at:], w) + at
		at = j + len(w)
		word := strings.TrimRight(w, ",.?!)")
		if strings.HasSuffix(word, "면") && !nounsInMyeon[word] {
			return at
		}
	}
	return -1
}

// EffectOnly: the question says w only after its condition ("패키지를
// 제거하면 … 워크플로우에 쓰고 있으면"): what the change touches, not the
// thing changed (markEffects).
func EffectOnly(question, w string) bool {
	cut := conditionEnd(question)
	if cut < 0 {
		return false
	}
	q := strings.ToLower(question)
	w = strings.ToLower(w)
	return !strings.Contains(q[:cut], w) && strings.Contains(q[cut:], w)
}

// impactWant is the verb of an impact question's flow: none for a change of
// the code ("추가하려면", "연동하려면"), but removing or cancelling the thing
// when the condition itself is that ("크리덴셜을 지우면", "예약 cancel 하면"):
// an act in the app, whose API is where the change starts. object is the
// word the condition acts on, its particle dropped (크리덴셜, 예약).
func impactWant(question string) (want intent, object string) {
	cut := conditionEnd(question)
	if cut < 0 {
		return "", ""
	}
	words := strings.Fields(question[:cut])
	// the condition's verbs: the one ending it and those joined to it with
	// 거나 ("지우거나 이름을 바꾸면"); a removal among them is the act
	first := -1
	for k := range words {
		if k != len(words)-1 && !strings.HasSuffix(words[k], "거나") {
			continue
		}
		at, cond := k, words[k]
		if k > 0 && (strings.HasPrefix(cond, "하") || strings.HasPrefix(cond, "되")) {
			at--
			cond = words[at] + " " + cond // "cancel 하면", "삭제 하면"
		}
		if w := intentOf(cond); w == intentRemove || w == intentCancel {
			if want == "" {
				want, first = w, at
			}
		}
	}
	if want == "" {
		return "", ""
	}
	if first > 0 {
		object = strings.ToLower(trimParticle(words[first-1]))
	}
	return want, object
}

// verbObject is the word the question's act is done to, its object particle
// dropped: 태그 of "태그를 새로 만들어서" (a word or two before the verb); ""
// when the act has no object word.
func verbObject(question string, want intent) string {
	if want == "" {
		return ""
	}
	q := strings.ToLower(question)
	at := -1
	for _, iw := range intentWords {
		if iw.in != want {
			continue
		}
		for _, w := range iw.words {
			if i := strings.Index(q, w); i >= 0 && (at < 0 || i < at) {
				at = i
			}
		}
	}
	if at < 0 {
		return ""
	}
	if verb := strings.Fields(q[at:]); len(verb) > 0 {
		// "환자를 접수하면": a verbal noun the intent does not list as its
		// own word (접수) is the thing made, the object only whose it is
		if stem, _, ok := strings.Cut(verb[0], "하"); ok && stem != "" && !want.named(stem) {
			return ""
		}
	}
	words := strings.Fields(q[:at])
	for k := len(words) - 1; k >= 0 && k >= len(words)-2; k-- {
		if w := words[k]; strings.HasSuffix(w, "을") || strings.HasSuffix(w, "를") {
			return trimParticle(w)
		}
	}
	return ""
}

// trimParticle drops an object or subject particle (크리덴셜을 → 크리덴셜).
func trimParticle(w string) string {
	for _, p := range []string{"을", "를", "이", "가", "은", "는", "의"} {
		if s, ok := strings.CutSuffix(w, p); ok && s != "" {
			return s
		}
	}
	return w
}

// ConditionActs: the impact question's condition is an act in the app on
// a thing ("계정을 삭제하면", "예약 cancel 하면"), whose API is where the
// change starts — not a change of the code.
func ConditionActs(question string) bool {
	want, _ := impactWant(question)
	return want != ""
}

// withoutObject drops the Object marks: every API fits the condition's verb
// by its method alone.
func withoutObject(terms []flow.SeedTerm) []flow.SeedTerm {
	out := slices.Clone(terms)
	for i := range out {
		out[i].Object = false
	}
	return out
}

// markObject marks the concept the condition acts on (impactWant).
func markObject(terms []flow.SeedTerm, object string) {
	if object == "" {
		return
	}
	for i := range terms {
		if k := strings.ToLower(terms[i].Key); k != "" && strings.Contains(object, k) {
			terms[i].Object = true
			return
		}
	}
}

// objectSaid: the API names the thing the condition acts on, when there is
// one (DELETE /credentials/:id for "크리덴셜을 지우면", not DELETE /saved-logins).
func objectSaid(label string, terms []flow.SeedTerm) bool {
	for _, t := range terms {
		if t.Object {
			o := t
			o.Means = false
			return coveredBy([]flow.SeedTerm{o}, label, true) > 0
		}
	}
	return true
}

// markEffects marks as Means the words the question says only after its
// condition ("공유된 보드에는 어떤 영향"): what the change touches, not the
// change, so they do not pick where the flow starts. Only when the
// condition itself names a thing.
func markEffects(terms []flow.SeedTerm, question string) {
	cut := conditionEnd(question)
	if cut < 0 {
		return
	}
	head, tail := strings.ToLower(question[:cut]), strings.ToLower(question[cut:])
	thing := false
	var after []int
	for i, t := range terms {
		k := strings.ToLower(t.Key)
		switch {
		case strings.Contains(head, k):
			thing = thing || !t.Means && !t.Asked && !flow.IsActionWord(t.Key) && !broadConcept(t)
		case strings.Contains(tail, k):
			after = append(after, i)
		}
	}
	if !thing {
		return
	}
	for _, i := range after {
		terms[i].Means = true
	}
}

// exampleEnds are the particles ending a word that is not a bare noun of an
// example phrase.
var exampleEnds = []string{"을", "를", "은", "는", "이", "가", "에", "의", "로", "와", "과", "랑", "도", "만", "서"}

// exampleWords are the words of the examples the question gives: the bare
// nouns just before 같은 ("프로젝트 에디터 같은 역할") and the word before 처럼
// with them ("보호자번호처럼"), three at most each; a word with a particle
// ends the phrase (주문을 같은 날: no example).
func exampleWords(question string) []string {
	words := strings.Fields(question)
	var out []string
	back := func(j int) {
		for k := 0; j >= 0 && k < 3; j, k = j-1, k+1 {
			w := words[j]
			if strings.ContainsAny(w, ",.?!()[]") || slices.ContainsFunc(exampleEnds, func(e string) bool { return strings.HasSuffix(w, e) }) {
				return
			}
			out = append(out, w)
		}
	}
	for i, w := range words {
		if w == "같은" {
			back(i - 1)
		} else if stem, ok := strings.CutSuffix(strings.TrimRight(w, ",.?!"), "처럼"); ok && stem != "" {
			out = append(out, stem)
			back(i - 1)
		}
	}
	return out
}

// mounted is a route label with the prefix its callers put before the path
// ("POST /before/generate", "/chunggu" → "POST /chunggu/before/generate").
func mounted(label, mount string) string {
	if mount == "" {
		return label
	}
	m, p, ok := strings.Cut(label, " ")
	if !ok {
		return label
	}
	return m + " " + mount + p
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
	seed   flow.Seed
	key    string
	tr     flow.Trace
	score  int
	stores bool   // writes the question's subject table
	bare   bool   // its feature's name says a word of the question no code spelling says
	path   string // the label with its mount prefix
	// overlap counts the chain's files the other sources found (hints)
	overlap int
}

// pickFlow traces the APIs the question matched and keeps the one whose name
// carries the question's subject, preferring chains through files the other
// sources found. APIs of a repository the evidence hardly touches are not taken.
func pickFlow(ctx context.Context, db *sql.DB, terms []flow.SeedTerm, hints packHints, want intent, named map[string]flow.Seed, nameHit map[string]int, mains, bare map[string]bool, subject flowSubject) (*traced, []traced, error) {
	seeds, err := flow.RouteSeeds(ctx, db, terms, flowRoutePool)
	if err != nil {
		return nil, nil, err
	}
	common, err := flow.CommonRouteWords(ctx, db, terms)
	if err != nil {
		return nil, nil, err
	}
	if len(common) > 0 {
		terms = slices.Clone(terms)
		for i := range terms {
			terms[i].Common = common[terms[i].Key]
		}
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
	mounts, err := flow.RouteMounts(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	var cands []cand
	for _, sd := range seeds {
		key := seedKey(sd)
		kt := termsFor(terms, key)
		if named[key].ActNamed {
			kt = withoutObject(kt) // its caller's name says the thing
		}
		label, pre := preScore(mounted(sd.Label, mounts[key]), kt, want, nameHit[key], mains[key])
		if label == 0 {
			continue
		}
		cands = append(cands, cand{seed: sd, label: label, pre: pre})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		bi, bj := bare[seedKey(cands[i].seed)], bare[seedKey(cands[j].seed)]
		if bi != bj {
			return bi // see sortTraced
		}
		return cands[i].pre > cands[j].pre
	})
	picked := cands[:min(len(cands), flowCandidates)]
	for _, c := range cands[len(picked):] {
		if subject.main != "" && seedKey(c.seed) == subject.main {
			// the subject table's main writer is always traced
			picked = append(picked[:len(picked):len(picked)], c)
			break
		}
	}
	var list []traced
	for _, c := range picked {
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
		score := c.pre + min(overlap, 3)*10 + coveredBy(termsFor(terms, key), text.String(), false) + int(share*10)
		if share < minFlowShare {
			score -= 50
		}
		// what screens call is what "how does X work" is about
		score += min(len(tr.Callers), 5) * 2
		stores := subject.table != "" && writesTable(tr, subject.table)
		if stores {
			// the chain stores the thing the question names (its subject
			// table), not another kind of it sharing the word
			score += subjectWrites
		}
		list = append(list, traced{seed: sd, key: key, tr: tr, score: score, stores: stores && want != intentRead, bare: bare[key], path: mounted(sd.Label, mounts[key]), overlap: overlap})
	}
	if len(list) == 0 {
		return nil, nil, nil
	}
	if slices.ContainsFunc(list, func(l traced) bool { return len(l.tr.Callers) > 0 }) {
		for i := range list {
			if len(list[i].tr.Callers) > 0 {
				continue
			}
			if want != "" && want != intentRead {
				// an act a person does in the app goes through the app's
				// requests: an API no code of the workspace calls is an
				// outside client's (a public API twin of the app's own), not
				// what the screens send
				list[i].score -= uncalledAPI
			}
			if legacyAPI(list[i].key) {
				// kept for old clients: how a thing works is the current code
				list[i].score -= legacyAPIPenalty
			}
		}
	}
	if !asksSettings(terms) && slices.ContainsFunc(list, func(l traced) bool { return !settingsPath(l.path) }) {
		// how a thing works or changes is its operations' APIs: the screens
		// configuring it (PATCH /settings/rooms/:id) answer only a question
		// saying a setting
		for i := range list {
			if settingsPath(list[i].path) {
				list[i].score -= settingsAPI
			}
		}
	}
	sortTraced(list)
	return &list[0], list[1:], nil
}

// legacyDirs name the path parts of APIs kept for old clients.
var legacyDirs = map[string]bool{"compat": true, "legacy": true, "deprecated": true}

// legacyAPI: the API key's path ("umami:POST /compat/api/reports") has a part
// legacyDirs names, bare or as a route group ("(compat)").
func legacyAPI(key string) bool {
	_, path, ok := strings.Cut(key, " ")
	if !ok {
		return false
	}
	for _, part := range strings.Split(strings.ToLower(path), "/") {
		if legacyDirs[strings.Trim(part, "()")] {
			return true
		}
	}
	return false
}

// settingsDirs are the path segments of the APIs configuring a thing.
var settingsDirs = map[string]bool{"settings": true, "setting": true, "config": true, "configs": true, "preferences": true}

// settingsPath: a route label whose path has a settings segment, alone or
// ending one ("PATCH /settings/overhauls/rooms/:id", "PUT /patient-settings").
func settingsPath(label string) bool {
	_, path, ok := strings.Cut(label, " ")
	if !ok {
		return false
	}
	for _, part := range strings.Split(strings.ToLower(path), "/") {
		_, last, _ := strings.Cut(part, "-") // patient-settings, timer-config
		if settingsDirs[part] || last != "" && settingsDirs[part[strings.LastIndex(part, "-")+1:]] {
			return true
		}
	}
	return false
}

// asksSettings: a question term's code words say a setting (설정 → settings).
func asksSettings(terms []flow.SeedTerm) bool {
	for _, t := range terms {
		for _, w := range t.Terms {
			if settingsDirs[strings.ToLower(w)] {
				return true
			}
		}
	}
	return false
}

// termsFor are the terms as they speak for the API key: a term pinned to
// other features' APIs says nothing of it.
func termsFor(terms []flow.SeedTerm, key string) []flow.SeedTerm {
	out := terms
	for i, t := range terms {
		if t.For(key) {
			continue
		}
		if len(out) == len(terms) && &out[0] == &terms[0] {
			out = slices.Clone(terms)
		}
		out[i].Terms = nil
	}
	return out
}

// pinMax: a word in more feature names than this is a common word of the
// product (수리, 예약), not one naming its features.
const pinMax = 3

// pinTerms marks the Loose concepts whose own word (Korean, not an action,
// not broad) is a whole word of the business names of at most pinMax named
// features: their code words then speak only for those features' APIs.
func pinTerms(list []flow.Feature, terms []flow.SeedTerm) []flow.SeedTerm {
	out := slices.Clone(terms)
	for i, t := range out {
		if !t.Loose || flow.IsActionWord(t.Key) || broadConcept(t) || asciiLower(t.Key) != "" || len([]rune(t.Key)) < 2 {
			continue
		}
		var hit []flow.Feature
		for _, f := range list {
			if !f.Named {
				continue
			}
			words := strings.FieldsFunc(f.Name, func(r rune) bool { return r == ' ' || r == '·' || r == '/' || r == ',' || r == '(' || r == ')' })
			if slices.Contains(words, t.Key) {
				hit = append(hit, f)
			}
		}
		if len(hit) == 0 || len(hit) > pinMax {
			continue
		}
		pin := map[string]bool{}
		for _, f := range hit {
			for _, r := range f.Routes {
				pin[r.Key] = true
			}
		}
		if len(pin) > 0 {
			out[i].Pinned = pin
		}
	}
	return out
}

// sortTraced orders the traced chains: those storing the question's subject
// first — a question about entering or storing the thing is about a chain
// storing it, however well a chain reading it is named (GET
// /overhaul-quotations says more of the words than POST /:rid/save) —
// then by score.
func sortTraced(list []traced) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].stores != list[j].stores {
			return list[i].stores
		}
		if list[i].bare != list[j].bare {
			// the question's word no code spelling says (세부계산내역서) is
			// said only by business names: a chain of a feature named with
			// it goes before one whose path holds the question's other,
			// commoner words (PUT /chart/:id/unpaid-amount for 수리·금액)
			return list[i].bare
		}
		return list[i].score > list[j].score
	})
}

// writesTable: a step of the chain inserts or updates table.
func writesTable(tr flow.Trace, table string) bool {
	for _, st := range tr.Steps {
		if st.Kind == "table" && st.Label == table && (st.Op == "insert" || st.Op == "update" || st.Op == "merge") {
			return true
		}
	}
	return false
}

// subjectWriters adds the APIs storing the question's subject table
// (flow.SubjectTable: the kind of the question's word the code uses most,
// when no table has the word's whole name) to the named APIs, weighted by
// how much the table's name carries the question; the most called of them
// counts as the main API of the thing.
func (s searcher) subjectWriters(ctx context.Context, terms []flow.SeedTerm, named map[string]flow.Seed, nameHit map[string]int, mains map[string]bool) (flowSubject, error) {
	var words []string
	for _, t := range terms {
		if flow.IsActionWord(t.Key) || broadConcept(t) {
			continue
		}
		for _, w := range t.Terms {
			if asciiLower(w) == "" {
				words = append(words, w)
			}
		}
	}
	table, word, err := flow.SubjectTable(ctx, s.db, words)
	if err != nil || table == "" {
		return flowSubject{}, err
	}
	writers, err := flow.TableWriters(ctx, s.db, table)
	if err != nil {
		return flowSubject{}, err
	}
	columns, err := s.subjectColumns(ctx, table)
	if err != nil {
		return flowSubject{}, err
	}
	out := flowSubject{table: table, word: word, columns: columns}
	// the table stands for the word: its APIs name the thing as fully as a
	// path saying the word
	w := max(nameCover(terms, word, s.question), 1)
	for i, sd := range writers[:min(len(writers), subjectWriterMax)] {
		k := seedKey(sd)
		if _, ok := named[k]; !ok {
			named[k] = sd
		}
		nameHit[k] = max(nameHit[k], w)
		if i == 0 {
			mains[k] = true
			out.main = k
		}
	}
	return out, nil
}

// flowSubject is the question's subject table (subjectWriters), the
// question's word it stands for, its telling columns (subjectColumns) and
// the key of its main writer API ("" = none).
type flowSubject struct {
	table, word, main string
	columns           []string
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
	for _, src := range []string{SourceCard, SourceSymbol, SourceMeaning, SourceCode} {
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
	object := ""
	if s.impact {
		want, object = impactWant(s.question)
		maxItems = impactFlowItems
	} else {
		object = verbObject(s.question, want)
	}
	features, _, err := narrate.Features(ctx, s.db)
	if err != nil {
		return nil, nil, nil, err
	}
	terms = pinTerms(features, terms)
	terms = markMeans(terms, s.question)
	markObject(terms, object)
	named, nameHit, mains := featureSeeds(features, terms, s.question)
	bare := bareNamed(features, terms, s.question)
	subject, err := s.subjectWriters(ctx, terms, named, nameHit, mains)
	if err != nil {
		return nil, nil, nil, err
	}
	if !s.impact || want != "" {
		// how a feature works may be told from its client side (a page
		// script's request); an impact question only when it removes or
		// cancels the thing in the app, by the API that does so — a change
		// of the code names what it changes, not who calls it
		if err := s.calledSeeds(ctx, bySource, terms, named, nameHit, s.impact, want); err != nil {
			return nil, nil, nil, err
		}
	}
	if s.impact && object != "" {
		if err := actSeeds(ctx, s.db, terms, named, nameHit, want); err != nil {
			return nil, nil, nil, err
		}
	}
	best, others, err := pickFlow(ctx, s.db, terms, hints, want, named, nameHit, mains, bare, subject)
	if err != nil {
		return nil, nil, nil, err
	}
	var said []string // the files saying the question's words, best first
	if !s.impact {
		order, score, err := s.textRank(ctx)
		if err != nil {
			return nil, nil, nil, err
		}
		said = order
		lead, err := s.textStart(ctx, features, score, want, best)
		if err != nil {
			return nil, nil, nil, err
		}
		if lead != nil {
			others = slices.DeleteFunc(others, func(o traced) bool { return o.key == lead.key })
			if best != nil {
				others = append([]traced{*best}, others...)
			}
			best = lead
		}
	}
	if best == nil {
		return nil, nil, nil, nil
	}
	if !s.impact {
		var extra []traced
		if s.llm != nil {
			if extra, err = s.meaningStarts(ctx, bySource, best, others); err != nil {
				return nil, nil, nil, err
			}
		}
		best, others = rerankFlow(ctx, s.llm, s.question, features, best, others, extra)
	}
	branch := branchOf(*best, others, terms, subject, want)
	tr := best.tr
	if !s.impact {
		// the shared rules the main function applies (no table below them)
		rules, err := flow.RuleCalls(ctx, s.db, tr, flowRuleCalls)
		if err != nil {
			return nil, nil, nil, err
		}
		tr.Steps = withChildren(tr.Steps, rules)
	}
	snaps, err := s.snapshotBySource(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	callers := min(1, len(tr.Callers))
	steps := append([]flow.Step{}, tr.Callers[:callers]...)
	var screens, alts []*screen
	if !s.impact {
		if screens, alts, err = s.pickScreen(ctx, snaps, tr.Callers, flowScreenMax); err != nil {
			return nil, nil, nil, err
		}
		if len(screens) > 0 {
			// the chain is shown from the client the screen calls through
			steps[0] = tr.Callers[screens[0].caller]
		}
	}
	steps = append(steps, tr.Steps...)
	more := max(len(steps)-flowMaxSteps, 0)
	if s.impact {
		steps = steps[:min(len(steps), flowMaxSteps)]
	} else {
		steps, more = chainSteps(steps, callers, flowMaxSteps)
	}
	var listed []flow.Place
	if !s.impact {
		// more rules and helpers the main function calls, by name and place
		if listed, err = flow.MainCalls(ctx, s.db, flow.Trace{Kind: tr.Kind, Key: tr.Key, Steps: steps[callers:]}, flowListCalls); err != nil {
			return nil, nil, nil, err
		}
	}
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
	pf := &PackFlow{Start: best.key, Label: best.seed.Label, More: more, Calls: listed}
	if nameHit[best.key] > 0 {
		pf.scope = flowScope(features, best.key, tr)
	}
	for _, o := range others[:min(2, len(others))] {
		pf.Others = append(pf.Others, FlowStart{Start: o.key, Label: o.seed.Label})
	}
	var items []Item
	byPlace := map[string]int{} // snapshot:path:start → item index
	if !s.impact {
		if pf.Makers, pf.Reactors, pf.Origins, err = s.flowAround(ctx, tr, snaps); err != nil {
			return nil, nil, nil, err
		}
		app, own := "", map[int64]bool{}
		for _, sc := range screens {
			own[sc.id] = true
		}
		if len(screens) > 0 {
			app = sourceOf(snaps, screens[0].snap)
		} else if len(tr.Callers) > 0 {
			app = tr.Callers[0].Source
		}
		if err := s.makerSenders(ctx, snaps, pf.Makers, app, own); err != nil {
			return nil, nil, nil, err
		}
		if pf.Feeds, err = s.feeds(ctx, snaps, screens); err != nil {
			return nil, nil, nil, err
		}
		if len(screens) == 0 {
			if pf.Upstream, err = flow.Upstream(ctx, s.db, best.key, maxUpstream, func(p string) bool { return oneOff(p) || filerole.Noise(filerole.Of(p)) }); err != nil {
				return nil, nil, nil, err
			}
		}
		if err := s.featureItems(ctx, &items, byPlace, pf, snaps, spans, steps, callers, screens, alts, features, best.seed.Matched, flowItemBudget(*best)); err != nil {
			return nil, nil, nil, err
		}
		// the screen people press: the picked one (its form may have found no
		// room in the pack), else the best one sending the request
		var press *screen
		if len(screens) > 0 {
			press = screens[0]
		} else if press, err = s.pressRoot(ctx, snaps, tr.Callers); err != nil {
			return nil, nil, nil, err
		}
		if pf.Path, err = s.flowPath(ctx, snaps, pf, steps, spans, press); err != nil {
			return nil, nil, nil, err
		}
	} else {
		for n, st := range steps {
			fs := FlowStep{Caller: n < callers, ID: st.ID, Parent: st.Parent, Kind: st.Kind, Label: st.Label, Sub: st.Sub, Source: st.Source, Op: st.Op, Target: st.Impact}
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
		if err := s.schemaItems(ctx, &items, byPlace, snaps, spans, steps, maxItems, best.seed.Matched); err != nil {
			return nil, nil, nil, err
		}
		b, err := s.longBody(ctx, snaps, spans, steps)
		if err != nil {
			return nil, nil, nil, err
		}
		if b != nil {
			pf.values = valueTablesOf(b.lines, b.sym.StartLine, b.sym.EndLine)
		}
	}
	if !s.impact {
		quoted := map[string]bool{}
		for _, it := range items {
			quoted[it.Evidence.Locator.SnapshotID+":"+it.Evidence.Locator.Path] = true
		}
		for _, p := range append(append(append(append(append([]flow.Place{}, pf.Makers...), pf.Reactors...), pf.Origins...), pf.Upstream...), pf.Feeds...) {
			quoted[snaps[p.Source]+":"+p.Path] = true
			for _, t := range p.Through {
				quoted[snaps[p.Source]+":"+t.Path] = true
			}
			for _, sd := range p.Senders {
				quoted[snaps[sd.Source]+":"+sd.Path] = true
			}
		}
		// the main function's other calls not already quoted or listed above
		calls := pf.Calls[:0]
		for _, p := range pf.Calls {
			if k := snaps[p.Source] + ":" + p.Path; !quoted[k] {
				quoted[k] = true
				calls = append(calls, p)
			}
		}
		pf.Calls = calls
		if pf.Around, err = s.screenAround(ctx, snaps, pf.Label, tr.Callers, screens, alts, pf.Siblings, quoted, subject.columns); err != nil {
			return nil, nil, nil, err
		}
		for _, a := range pf.Around {
			quoted[snaps[a.Source]+":"+a.Path] = true
		}
		mod, err := s.moduleAround(ctx, snaps, best.key, tr, screens, quoted)
		if err != nil {
			return nil, nil, nil, err
		}
		pf.Around = append(pf.Around, mod...)
		stored, err := s.storedAround(ctx, snaps, tr, subject, quoted)
		if err != nil {
			return nil, nil, nil, err
		}
		pf.Around = append(pf.Around, stored...)
		// the other API storing a part of the question the chain leaves out
		alt, err := s.branchAround(ctx, snaps, branch, quoted)
		if err != nil {
			return nil, nil, nil, err
		}
		pf.Around = append(pf.Around, alt...)
		// the chains the question's later sentences name (a process walked
		// through step by step), by place like the branch
		shown := map[string]bool{best.key: true}
		if branch != nil {
			shown[branch.key] = true
		}
		steps, err := s.clauseStarts(ctx, features, hints, shown)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, c := range steps {
			more, err := s.branchAround(ctx, snaps, c, quoted)
			if err != nil {
				return nil, nil, nil, err
			}
			pf.Around = append(pf.Around, more...)
			pf.Others = slices.DeleteFunc(pf.Others, func(o FlowStart) bool { return o.Start == c.key })
			pf.Others = append([]FlowStart{{Start: c.key, Label: c.seed.Label}}, pf.Others...)
		}
		for _, a := range pf.Around {
			quoted[snaps[a.Source]+":"+a.Path] = true
		}
		pf.Around = append(pf.Around, textAround(said, snaps, quoted)...)
	}
	people, err := s.peopleItems(ctx, features, best.key, min(flowScore-flowMaxItems, flowScore-len(items))-1)
	if err != nil {
		return nil, nil, nil, err
	}
	return append(items, people...), pf, append(append([]flow.Step{}, tr.Callers...), tr.Steps...), nil
}

// flowItemBudget is the pack items a feature question's chain may take:
// flowLoneBudget when no file of it is one the other sources found.
func flowItemBudget(t traced) int {
	if t.overlap == 0 {
		return flowLoneBudget
	}
	return flowBudget
}

// featureItems is the evidence of a feature question ("수금에서 무슨 값을
// 입력해?"), within budget (flowBudget, or flowLoneBudget): the chain's top steps, the request schema,
// the main function's tables, refusals and the values it fills itself, the
// guard functions it calls, the screen that sends the request, the other
// write APIs of the feature, then the other steps' code while room remains.
func (s searcher) featureItems(ctx context.Context, items *[]Item, byPlace map[string]int, pf *PackFlow, snaps map[string]string, spans map[string]flow.StepSpan, steps []flow.Step, callers int, screens, alts []*screen, features []flow.Feature, matched []string, budget int) error {
	budget -= peopleItems
	for n, st := range steps {
		pf.Steps = append(pf.Steps, FlowStep{Caller: n < callers, ID: st.ID, Parent: st.Parent, Kind: st.Kind, Label: st.Label, Sub: st.Sub, Source: st.Source, Op: st.Op, Target: st.Impact})
	}
	stepItem := func(k int) error {
		sp, ok := spans[steps[k].ID]
		if !ok || pf.Steps[k].Ref != "" || len(*items) >= budget || snaps[sp.Source] == "" {
			return nil
		}
		idx, err := s.flowItem(ctx, items, byPlace, snaps[sp.Source], sp, matched)
		if idx >= 0 {
			pf.Steps[k].Ref = "#" + strconv.Itoa(idx) // resolved to E<n> after refs are assigned
		}
		return err
	}
	core := 0
	for k, st := range steps {
		if st.Kind != "table" && (k < callers || st.Level <= 2) && core < flowCoreItems {
			core++
			if err := stepItem(k); err != nil {
				return err
			}
		}
	}
	if err := s.schemaItems(ctx, items, byPlace, snaps, spans, steps, min(len(*items)+2, budget), matched); err != nil {
		return err
	}
	if err := s.requestTypeItems(ctx, items, byPlace, snaps, steps, min(len(*items)+flowTypeItems, budget), matched); err != nil {
		return err
	}
	if err := s.bodyItems(ctx, items, byPlace, snaps, spans, steps, matched); err != nil {
		return err
	}
	guards := 0
	for k, st := range steps {
		if st.Kind == "function" && !st.Repeat && guardName.MatchString(shortName(st.Label)) && guards < flowGuardItems {
			guards++
			if err := stepItem(k); err != nil {
				return err
			}
		}
	}
	room := budget - len(*items)
	if pf.scope != nil {
		room -= maxSiblings
	}
	// each other screen sending the request takes one more item (its form's root)
	sc, err := s.screenItems(ctx, items, byPlace, snaps, screens, alts, min(flowScreenMax+min(len(alts), screenAlts), room), matched)
	if err != nil {
		return err
	}
	if sc != nil {
		st := sc.step
		fs := FlowStep{Caller: true, ID: st.ID, Kind: st.Kind, Label: st.Label, Sub: st.Sub, Source: st.Source, Target: st.Impact}
		if sc.item >= 0 {
			fs.Ref = "#" + strconv.Itoa(sc.item)
		}
		if callers > 0 {
			pf.Steps[0].Parent = fs.ID // the screen calls the API client
		}
		pf.Steps = append([]FlowStep{fs}, pf.Steps...)
		pf.Screens = sc.screens
		steps = append([]flow.Step{st}, steps...)
	}
	if pf.scope != nil {
		if err := s.siblingItems(ctx, items, byPlace, snaps, features, pf, matched); err != nil {
			return err
		}
	}
	for k, st := range steps {
		if st.Kind == "function" && !st.Repeat {
			if err := stepItem(k); err != nil {
				return err
			}
		}
	}
	return nil
}

// chainSteps keeps the callers and limit-callers steps of the chain that are
// not tables, the shallow ones first (a parent before its children), and
// the tables under the kept steps once each (a function writing the same
// table twice shows it once): tables do not use up the cap, so a function
// with many writes no longer hides the functions after it. Steps shown
// above (Repeat) are dropped. It returns them in the trace's order and how
// many were left out.
func chainSteps(steps []flow.Step, callers, limit int) ([]flow.Step, int) {
	keep := map[string]bool{}
	// the functions reading or writing a table themselves (a table step
	// under them) for a parent touching none (a DAO handing its query to a
	// query function): where the parent's rows come from, kept past limit at
	// any depth
	rows := map[string]bool{}
	for _, st := range steps[callers:] {
		if st.Kind == "table" {
			rows[st.Parent] = true
		}
	}
	n := callers
	for k := range callers {
		keep[steps[k].ID] = true
	}
	for level := 0; ; level++ {
		// the main function's own calls are what the feature does: they are
		// kept past limit (up to flowMaxDirect), the deeper ones only within it
		found := false
		for _, st := range steps[callers:] {
			if st.Level != level {
				continue
			}
			found = true
			capN := limit
			if level <= flowDirect || rows[st.ID] && !rows[st.Parent] {
				capN = max(limit, flowMaxDirect)
			}
			if st.Kind != "table" && !st.Repeat && n < capN && (st.Parent == "" || keep[st.Parent]) {
				keep[st.ID] = true
				n++
			}
		}
		if !found {
			break
		}
	}
	seen := map[string]bool{}
	var out []flow.Step
	for k, st := range steps {
		if st.Kind == "table" && k >= callers && keep[st.Parent] {
			key := st.Parent + "\x00" + st.Label + "\x00" + st.Op
			if !seen[key] {
				seen[key] = true
				keep[st.ID] = true
			}
		}
		if keep[st.ID] {
			out = append(out, st)
		}
	}
	return out, len(steps) - len(out)
}

// withChildren puts kids (children of one step) after that step's subtree.
func withChildren(steps, kids []flow.Step) []flow.Step {
	if len(kids) == 0 {
		return steps
	}
	at := -1
	for i, st := range steps {
		if st.ID == kids[0].Parent {
			at = i
			break
		}
	}
	if at < 0 {
		return steps
	}
	end := at + 1
	for end < len(steps) && steps[end].Level > steps[at].Level {
		end++
	}
	return append(append(append([]flow.Step{}, steps[:end]...), kids...), steps[end:]...)
}

// shortName is a function label without its owner ("Service.assertX" → "assertX").
func shortName(label string) string {
	return label[strings.LastIndex(label, ".")+1:]
}

// flowScope is the repositories a feature question reads: the chain's, and
// those of the screens of the features holding its API (the desk's screens
// call it through a client the trace may not reach).
func flowScope(features []flow.Feature, key string, tr flow.Trace) map[string]bool {
	scope := map[string]bool{}
	for _, st := range append(append([]flow.Step{}, tr.Callers...), tr.Steps...) {
		if st.Source != "" {
			scope[st.Source] = true
		}
	}
	for _, f := range features {
		for _, r := range f.Routes {
			if r.Key == key {
				for _, src := range f.Sources {
					scope[src] = true
				}
				break
			}
		}
	}
	return scope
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
	if len(pf.Screens) > 1 {
		b.WriteString("Other screens sending the same request (people enter the values there too; name each screen where the values are entered):\n")
		for _, sc := range pf.Screens {
			if sc.Main {
				continue
			}
			b.WriteString("- screen " + sc.Label)
			if sc.Ref != "" {
				b.WriteString(" [" + sc.Ref + "]")
			}
			b.WriteString("\n")
		}
	}
	if len(pf.Calls) > 0 {
		b.WriteString("More functions the main function calls (shared rules and helpers of other files; names and places only, no code):\n")
		for _, p := range pf.Calls {
			b.WriteString("- " + p.Label + " (" + p.Source + ":" + p.Path + ")\n")
		}
	}
	if len(pf.Upstream) > 0 {
		b.WriteString("Where the request comes from (only another repository's server code sends it): the functions sending it and their callers up to the entry (a scheduled job, a queue handler), then the table rows it picks up (the function reading them, the table) and the code inserting those rows up to its entry; names and places only, no code: tell the whole way in, in this order, before the chain:\n")
		for _, p := range pf.Upstream {
			b.WriteString("- " + p.Label + " (" + p.Source + ":" + p.Path)
			if p.Via != "" {
				b.WriteString(", " + p.Via)
			}
			b.WriteString(")\n")
		}
	}
	if len(pf.Feeds) > 0 {
		b.WriteString("Where the data the screen shows is pushed from (no request brings it): the code receiving the realtime message by its tag and the screen state it fills, the code of another repository sending that message, then the code publishing the event it runs on up to the entry where it starts; names and places only, no code: tell this whole way, from where it starts to the screen:\n")
		for _, p := range pf.Feeds {
			b.WriteString("- " + p.Label + " (" + p.Source + ":" + p.Path)
			if p.Via != "" {
				b.WriteString(", " + p.Via)
			}
			b.WriteString(")\n")
		}
	}
	if len(pf.Makers) > 0 {
		b.WriteString("Other code making the same rows (another entry calling the main function, or writing the table it inserts into, one line per way in with the files its calls pass through, then after ← where its request is sent from (the client and screen, or another repository's code calling it); names and places only, no code: mention them as other ways the thing gets made, without describing their logic):\n")
		for _, p := range pf.Makers {
			b.WriteString("- " + p.Label + " (" + p.Source + ":" + p.Path)
			for _, t := range p.Through {
				b.WriteString(" → " + hopText(t))
			}
			b.WriteString(", via " + p.Via)
			for _, sd := range p.Senders {
				b.WriteString(" ← ")
				if sd.Via != "" {
					b.WriteString("table " + sd.Label + " written by " + sd.Via + " in ") // where the sender records the outcome
				}
				b.WriteString(sd.Source + ":" + sd.Path)
			}
			b.WriteString(")\n")
		}
	}
	if len(pf.Reactors) > 0 {
		b.WriteString("Code reacting after the write (handlers of the queue messages the chain sends, other apps receiving the message it tags, trigger definitions naming the event the main function publishes, and their handlers; names and places only, no code):\n")
		for _, p := range pf.Reactors {
			b.WriteString("- " + p.Label + " (" + p.Source + ":" + p.Path)
			if len(p.Through) > 0 {
				// a queue's handler: the message comes from Via, its calls go on into Through
				for _, t := range p.Through {
					b.WriteString(" → " + hopText(t))
				}
				b.WriteString(", message of " + p.Via + ")\n")
				continue
			}
			b.WriteString(", event " + p.Via + ")\n")
		}
	}
	if len(pf.Origins) > 0 {
		b.WriteString("Where values the chain reads are computed (the function giving a column of its tables a computed value, then the save calling it; names and places only, no code: mention them as where the amounts come from):\n")
		for _, p := range pf.Origins {
			b.WriteString("- " + p.Label + " (" + p.Source + ":" + p.Path + ", " + p.Via + ")\n")
		}
	}
	writeAround(&b, pf.Around)
	if len(pf.Siblings) > 0 {
		b.WriteString("Other write APIs of the same feature (end with one note claim saying in words what else they let people do, citing their refs; their paths join mount prefixes, so do not quote the paths):\n")
		for _, sb := range pf.Siblings {
			b.WriteString("- " + sb.Label)
			if sb.Ref != "" {
				b.WriteString(" [" + sb.Ref + "]")
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// calledTop: the search's code pieces whose requests seed the flow.
const calledTop = 3

// calledSeeds adds the APIs the search's top code pieces send requests to
// (the tracker script the question describes: its POST /api/send), weighing
// half what those pieces say of the question: an API is what the question
// describes from its client side though its path says none of its words.
func (s searcher) calledSeeds(ctx context.Context, bySource map[string][]Item, terms []flow.SeedTerm, named map[string]flow.Seed, nameHit map[string]int, fit bool, want intent) error {
	snaps, err := s.snapshotBySource(ctx)
	if err != nil {
		return err
	}
	names := map[string]string{}
	for name, id := range snaps {
		names[id] = name
	}
	for _, src := range []string{SourceCode, SourceSymbol} {
		list := bySource[src]
		for _, it := range list[:min(len(list), calledTop)] {
			l := it.Evidence.Locator
			name := names[l.SnapshotID]
			if it.Evidence.Kind != evidence.KindCodeSpan || name == "" {
				continue
			}
			w := coveredBy(terms, strings.Join(it.Matched, " "), false) / 2
			if w == 0 {
				continue
			}
			seeds, err := flow.CalledSeeds(ctx, s.db, []string{name + ":" + l.Path})
			if err != nil {
				return err
			}
			for _, sd := range seeds {
				if fit && want.score(sd.Label) <= 0 {
					continue
				}
				if coveredBy(withoutMeans(terms), sd.Label, true) > 0 {
					// its path says the question already: it weighs by that,
					// the client's words would only lift it over its peers
					continue
				}
				k := seedKey(sd)
				if _, ok := named[k]; !ok {
					named[k] = sd
				}
				nameHit[k] = max(nameHit[k], w)
			}
		}
	}
	return nil
}

// actSeeds adds the APIs the functions named for the condition's act and
// its object send to ("직원 계정 삭제하면": deleteUserAccount's DELETE
// /users/:id), weighing what the object weighs on a path.
func actSeeds(ctx context.Context, db *sql.DB, terms []flow.SeedTerm, named map[string]flow.Seed, nameHit map[string]int, want intent) error {
	var acts []string
	for _, iw := range intentWords {
		if iw.in != want {
			continue
		}
		for _, w := range iw.words {
			if asciiLower(w) == w {
				acts = append(acts, w)
			}
		}
	}
	for i, t := range terms {
		if !t.Object {
			continue
		}
		var things []string
		for _, w := range t.Terms {
			if w = strings.ToLower(w); asciiLower(w) == w && !strings.ContainsAny(w, " -_") {
				things = append(things, w)
			}
		}
		seeds, err := flow.ActNamedSeeds(ctx, db, acts, things)
		if err != nil {
			return err
		}
		w := 10 + max(len(terms)-i, 0) // the object's weight on a path (coveredBy)
		for _, sd := range seeds {
			if want.score(sd.Label) <= 0 {
				continue
			}
			k := seedKey(sd)
			if old, ok := named[k]; ok {
				old.ActNamed = true
				named[k] = old
			} else {
				named[k] = sd
			}
			nameHit[k] = max(nameHit[k], w)
		}
		break
	}
	return nil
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
	link := func(ref string) string {
		n, err := strconv.Atoi(strings.TrimPrefix(ref, "#"))
		if !strings.HasPrefix(ref, "#") || err != nil || n < 0 || n >= len(flowItems) {
			return ""
		}
		return refOf[flowItems[n].key()]
	}
	for i, sb := range pf.Siblings {
		pf.Siblings[i].Ref = link(sb.Ref)
	}
	for i, sc := range pf.Screens {
		pf.Screens[i].Ref = link(sc.Ref)
	}
	linkPath(pf.Path, pf.PathOmitted, pf.Steps, items)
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
func featureSeeds(list []flow.Feature, terms []flow.SeedTerm, question string) (map[string]flow.Seed, map[string]int, map[string]bool) {
	seeds, hit, mains := map[string]flow.Seed{}, map[string]int{}, map[string]bool{}
	weights := make([]int, len(list))
	byWords := make([]bool, len(list))
	named := 0 // the least weight of a name carrying the question's words
	for i, f := range list {
		if !f.Named {
			continue // a code word is no better than the path itself
		}
		w := nameCover(terms, f.Name, question)
		if extra := uncoveredWords(terms, f.Name); w > 0 && extra > 0 {
			// "통합 결제" says more than "결제" asked, 「비공제 접수 등록」 more
			// than 「접수 대기」: each word the question does not hold narrows it
			w = w * (8 - 2*min(extra, 2)) / 8
		}
		if w > 0 && f.Main != "" && (allCovered(terms, f.Name) || verbNamed(terms, f.Name, question)) {
			// the question names the feature itself, or its verb is a word of
			// the name ("접수하면" → 「접수 대기」): the main API does it
			mains[f.Main] = true
		}
		if w > 0 && (named == 0 || w < named) {
			named = w
		}
		if w == 0 {
			w = nameCover(terms, strings.Join(f.Words, " "), question) / 2 // the screens' other words, when the name says nothing
			byWords[i] = w > 0
		}
		weights[i] = w
	}
	for i, f := range list {
		w := weights[i]
		if byWords[i] && named > 0 {
			// a name saying nothing of the question never leads any name saying
			// its words (「단보 자격조회」 whose screens say 접수 under 「접수 대기」)
			w = min(w, named-1)
		}
		if w <= 0 {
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
	buttonSeeds(list, terms, question, seeds, hit)
	return seeds, hit, mains
}

// bareMinRunes: a code-less word of two letters (정비, 일반, 이미) is a
// common word many names hold in passing (이미 in 이미지); one of three or
// more (현황판, 세부계산내역서) names a thing.
const bareMinRunes = 3

// routesSay: a route path holds one of the code words.
func routesSay(routes []flow.FeatureRoute, spell []string) bool {
	for _, r := range routes {
		label := strings.ToLower(r.Label)
		for _, s := range spell {
			if len(s) >= 3 && strings.Contains(label, s) {
				return true
			}
		}
	}
	return false
}

// bareNamed are the APIs of the features whose business names say a word of
// the question that has no code spelling (세부계산내역서, not 수리 → chart):
// no path can say such a word, so its names are all that point at it. The
// APIs a word is pinned to (pinTerms: 수신거부 to 「수신거부」's) are too.
func bareNamed(list []flow.Feature, terms []flow.SeedTerm, question string) map[string]bool {
	type word struct {
		term  string
		spell []string // the code words read from it (태블릿 → tablet), if any
	}
	var bare []word
	pinned := map[string]bool{}
	first := question
	if i := strings.IndexAny(question, "?!.\n"); i >= 0 {
		first = question[:i]
	}
	for _, t := range terms {
		if verbNoun(question, t.Key) || !strings.Contains(first, t.Key) {
			// the question's verb ("반영돼?") names no thing; a word of a
			// later sentence asks a side question ("…생겨? 선수금은?"), the
			// first says what the question is about
			continue
		}
		// a word pinned to the features it names (pinTerms: its code names
		// are a guess) points at them as surely
		for k := range t.Pinned {
			pinned[k] = true
		}
		// a code word read from the Korean (태블릿 → tablet) is a guess at
		// its spelling, which a feature's own paths may not say: there its
		// business name saying the word is still all that names it
		var spell []string
		for _, s := range t.Terms {
			if !hangulOnly(s) {
				spell = append(spell, strings.ToLower(s))
			}
		}
		if flow.IsActionWord(t.Key) || broadConcept(t) || utf8.RuneCountInString(t.Key) < bareMinRunes || len(spell) > 0 && !t.Read {
			continue
		}
		for _, s := range t.Terms {
			if hangulOnly(s) {
				bare = append(bare, word{s, spell})
			}
		}
	}
	out := map[string]bool{}
	if len(bare) == 0 && len(pinned) == 0 {
		return out
	}
	for _, f := range list {
		if !f.Named {
			continue
		}
		words := nameWords(f.Name)
		says, kind := false, false
		for _, word := range words {
			for _, b := range bare {
				term := b.term
				if utf8.RuneCountInString(term) < bareMinRunes || routesSay(f.Routes, b.spell) {
					// the feature's paths say the word's code spelling
					// (워크플로우's /workflows): its paths point at it already
					continue
				}
				switch {
				case strings.Contains(word, term):
					says = true
				case compoundHead(term, word) && utf8.RuneCountInString(word) >= bareMinRunes:
					// a compound's last part names it only when itself no
					// short, common word (내역서 for 세부계산내역서, not 번호
					// for 연번호); the question's compound names a kind of
					// the name's thing with its own first part (현금영수증)
					says, kind = true, true
				}
			}
		}
		if !says && !slices.ContainsFunc(f.Routes, func(r flow.FeatureRoute) bool { return pinned[r.Key] }) {
			continue
		}
		if !kind && !nameSaid(words, terms, question) {
			// the question's word itself in a name whose other words say
			// which of those things it is — 안내 of 「약관 안내 조회」 for
			// "예약 안내 문자", 현황판 of 「대기 현황판」 for "정비실
			// 현황판" — names another thing than the question asks about
			continue
		}
		for _, r := range f.Routes {
			if says || pinned[r.Key] {
				out[r.Key] = true
			}
		}
	}
	return out
}

// nameWords are the words of a business name.
func nameWords(name string) []string {
	return strings.FieldsFunc(name, func(r rune) bool {
		return r == ' ' || r == '·' || r == '/' || r == ',' || r == '(' || r == ')'
	})
}

// nameSaid: the question says every word of the name but its last, which
// may be the operation said otherwise (「수리비 세부내역서 발급」 for "수리비
// 세부계산내역서 뽑으면"); an action word need not be said.
func nameSaid(words []string, terms []flow.SeedTerm, question string) bool {
	for i, w := range words {
		if i == len(words)-1 && i > 0 || flow.IsActionWord(w) || strings.Contains(question, w) {
			continue
		}
		said := false
		for _, t := range terms {
			for _, term := range append([]string{t.Key}, t.Terms...) {
				if hangulOnly(term) && utf8.RuneCountInString(term) >= 2 && (strings.Contains(w, term) || compoundHead(term, w)) {
					said = true
				}
			}
		}
		if !said {
			return false
		}
	}
	return true
}

// buttonSeeds: a button the question's words name in full — 「예약 취소」 for
// "예약 cancel 하면" — calls the APIs doing what the question asks, though no
// feature name says its verb (the 예약 feature's PATCH /appointments/:id
// cancels). Its writing APIs (all it calls when it only reads) count as a
// feature name of the button's words would.
func buttonSeeds(list []flow.Feature, terms []flow.SeedTerm, question string, seeds map[string]flow.Seed, hit map[string]int) {
	for _, f := range list {
		routes := map[string]flow.FeatureRoute{}
		for _, r := range f.Routes {
			routes[r.Key] = r
		}
		for _, j := range f.Journeys {
			w := 0
			for _, a := range j.Actions {
				words := strings.Fields(a)
				if len(words) < 2 || !allCovered(terms, a) || !nounNamed(terms, words, question) {
					continue
				}
				w = max(w, nameCover(terms, a, question))
			}
			if w == 0 {
				continue
			}
			keys := slices.DeleteFunc(slices.Clone(j.Routes), func(k string) bool { return strings.Contains(k, ":GET ") })
			if len(keys) == 0 {
				keys = j.Routes
			}
			for _, k := range keys {
				r, ok := routes[k]
				if !ok || w <= hit[k] {
					continue
				}
				hit[k] = w
				source, _, _ := strings.Cut(k, ":")
				seeds[k] = flow.Seed{Kind: flow.SeedAPI, Target: source + ":" + strings.TrimPrefix(r.Target, source+":"), Label: r.Label}
			}
		}
	}
}

// verbNamed: the question uses a word of the name as its verb ("접수하면" and
// 「접수 대기」).
func verbNamed(terms []flow.SeedTerm, name, question string) bool {
	words := strings.FieldsFunc(name, func(r rune) bool { return r == ' ' || r == '·' || r == '/' || r == ',' })
	for _, t := range terms {
		if flow.IsActionWord(t.Key) || broadConcept(t) {
			continue
		}
		for _, term := range t.Terms {
			if asciiLower(term) != "" || len([]rune(term)) < 2 || !verbNoun(question, term) {
				continue
			}
			if slices.Contains(words, term) {
				return true
			}
		}
	}
	return false
}

// nameCover is coveredBy for people's words. A Korean term of two letters
// ("출고", "주문") is a whole business word, not noise; a word of the name
// that is the term counts in full, a longer word holding it ("주문대장" for
// "주문") half. The question's verb noun ("출고" in "출고하면") counts double:
// it is what the question is about, the other nouns are its objects.
func nameCover(terms []flow.SeedTerm, text, question string) int {
	words := strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == '·' || r == '/' || r == ',' })
	return nameCoverOf(terms, words, question, nounNamed(terms, words, question))
}

// nounNamed: the name holds a word of a concept of the question that is no
// action word ("수리 저장" for "수리 기록 … 저장돼?", not for "약속견적은
// 어떻게 저장돼?").
func nounNamed(terms []flow.SeedTerm, words []string, question string) bool {
	var nouns []flow.SeedTerm
	for _, t := range terms {
		if !flow.IsActionWord(t.Key) {
			nouns = append(nouns, t)
		}
	}
	return nameCoverOf(nouns, words, question, false) > 0
}

// nameCoverOf is nameCover over the name's words; verbs counts the
// question's action verb double (the name holds what it acts on).
func nameCoverOf(terms []flow.SeedTerm, words []string, question string, verbs bool) int {
	n := 0
	// a name ending in another action word than the question's verb does
	// that: the verb before it says which things it acts on (「접수 환자
	// 선택」 selects patients to receive), it is no name of the verb's own
	// doing ("환자를 접수하면" is 「접수 대기」)
	otherOp := len(words) > 1 && flow.IsActionWord(words[len(words)-1]) && !verbNoun(question, words[len(words)-1])
	for i, t := range terms {
		action := flow.IsActionWord(t.Key)
		if broadConcept(t) || t.Means {
			continue // the means or an example names no feature of the thing (markMeans)
		}
		best := 0
		for _, term := range t.Terms {
			if asciiLower(term) != "" || len([]rune(term)) < 2 {
				continue
			}
			// an action word counts only as the question's own verb, said
			// by a word of the name: "저장돼?" and 「수리 저장」 — not a verb
			// of a part of it ("지정하는 필드를 추가하면": the verb is 추가)
			if action && !(verbNoun(question, term) && slices.Contains(words, term) && intentOf(question).named(term)) {
				continue
			}
			w := 10 + max(len(terms)-i, 0)
			if verbNoun(question, term) && (!action || verbs) && !otherOp {
				// the question's verb counts double ("출고하면"); an action
				// word ("저장돼?") only beside a word of what it acts on —
				// alone it never outweighs a name of the thing itself
				w *= 2
			}
			for _, word := range words {
				switch {
				case word == term:
					best = max(best, w)
				case strings.Contains(word, term) || compoundHead(term, word):
					best = max(best, w/2)
				}
			}
		}
		n += best
	}
	return n
}

// compoundHead: the Korean word is the last part of a longer term written
// as one compound (세부계산내역서 → 내역서), or the two are compounds of the
// same last part of three letters or more (세부계산내역서, 세부내역서 → 내역서):
// a Korean compound names a kind of its last part, so the term says that word.
func compoundHead(term, word string) bool {
	if !hangulOnly(word) || !hangulOnly(term) || term == word {
		return false
	}
	t, w := []rune(term), []rune(word)
	n := 0
	for n < len(t) && n < len(w) && t[len(t)-1-n] == w[len(w)-1-n] {
		n++
	}
	if n == len(w) {
		return n >= 2 && len(t) > n
	}
	return n >= bareMinRunes && n < len(t)
}

func hangulOnly(s string) bool {
	for _, r := range s {
		if !unicode.Is(unicode.Hangul, r) {
			return false
		}
	}
	return true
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
	return uncoveredWords(terms, name) == 0
}

// uncoveredWords counts the words of the name holding none of the question's terms.
func uncoveredWords(terms []flow.SeedTerm, name string) int {
	n := 0
	for _, word := range strings.FieldsFunc(name, func(r rune) bool { return r == ' ' || r == '·' || r == '/' || r == ',' }) {
		hit := false
		for _, t := range terms {
			for _, term := range t.Terms {
				if len([]rune(term)) >= 2 && strings.Contains(strings.ToLower(word), strings.ToLower(term)) || compoundHead(term, word) {
					hit = true
				}
			}
		}
		if !hit {
			n++
		}
	}
	return n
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
		case coveredBy(terms, low, true) > 0 && !namesOther(low, terms, want):
			n += 2
		case coveredBy(terms, low, true) > 0:
			n-- // /patient-tags: the tags of the patient, another thing
		case want.says(low):
			n++
		default:
			n--
		}
	}
	return min(max(n, -6), 6)
}

var versionSeg = regexp.MustCompile(`^v[0-9]+$`)

// namesOther: a path segment of joined words (patient-tags) has a word of
// three letters or more that is neither the question's nor its verb's.
func namesOther(seg string, terms []flow.SeedTerm, want intent) bool {
	parts := strings.FieldsFunc(seg, func(r rune) bool { return r == '-' || r == '_' })
	if len(parts) < 2 {
		return false
	}
	for _, w := range parts {
		if len(w) >= 3 && coveredBy(terms, w, false) == 0 && !want.says(w) {
			return true
		}
	}
	return false
}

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

// intentWords: the question's verbs (Korean and English) → intent. The verb
// said first is the question's ("취소하면 어디가 바뀌어" is about cancelling,
// "상태가 어떻게 바뀌고 어디에 저장돼" about changing); at one place the
// earlier list wins.
var intentWords = []struct {
	in    intent
	words []string
}{
	{intentCancel, []string{"취소", "철회", "cancel", "revoke", "void"}},
	{intentRemove, []string{"삭제", "지우", "지워", "없애", "제거", "delete", "remove"}},
	// "무슨 값을 입력해야 해": what a form sends is what making the thing takes.
	{intentCreate, []string{"등록", "저장", "만들", "생성", "추가", "접수하", "입력", "create", "add", "save", "register", "input"}},
	{intentChange, []string{"수정", "변경", "고치", "고친", "고쳐", "바꾸", "바꿔", "바뀌", "update", "edit", "change"}},
	{intentRead, []string{"조회", "보여", "목록", "검색", "불러", "list", "show", "search", "find"}},
}

// named: term is one of the intent's own words ("저장" of create).
func (want intent) named(term string) bool {
	for _, iw := range intentWords {
		if iw.in == want && slices.Contains(iw.words, term) {
			return true
		}
	}
	return false
}

func intentOf(question string) intent {
	q := strings.ToLower(question)
	best, at, word := intent(""), len(q), ""
	changed := false
	for _, iw := range intentWords {
		for _, w := range iw.words {
			i := strings.Index(q, w)
			if i < 0 {
				continue
			}
			changed = changed || iw.in == intentChange
			if i < at {
				best, at, word = iw.in, i, w
			}
		}
	}
	if best == intentCreate && saveWords[word] && changed {
		// "저장" saves a new thing or the edits of one: the question's
		// "고친" says it is the edits
		return intentChange
	}
	return best
}

// saveWords are create words that save the edits of a thing as well.
var saveWords = map[string]bool{"저장": true, "save": true}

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

// hopText is a file a way in passes through, with the function reached there.
func hopText(h flow.Hop) string {
	if h.Label == "" {
		return h.Path
	}
	return h.Path + "#" + h.Label
}
