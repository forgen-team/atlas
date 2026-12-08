package policy

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/outlang"
)

// Candidate is one policy_candidates row.
type Candidate struct {
	ID        string             `json:"id"`
	Kind      string             `json:"kind"`
	Key       string             `json:"key"`
	Title     string             `json:"title"`
	Source    string             `json:"source,omitempty"`
	Path      string             `json:"path,omitempty"`
	Symbol    string             `json:"symbol,omitempty"`
	SymbolID  int64              `json:"symbolId,omitempty"`
	Score     float64            `json:"score"`
	Breakdown map[string]float64 `json:"scoreBreakdown"`
	Signals   []Signal           `json:"signals"`
	Docs      DocMatches         `json:"docs"`
	State     string             `json:"state"`
	CardID    string             `json:"cardId,omitempty"`
	InputHash string             `json:"inputHash"`
	CreatedAt string             `json:"createdAt,omitempty"`
	UpdatedAt string             `json:"updatedAt,omitempty"`
	// formerTitles: titles an earlier run may have given the card that this
	// title replaces — the other output language, the lead's name (retitleCards).
	formerTitles []string
}

// maxUsers: a constant read by more candidates than this is shared
// vocabulary and does not merge them (otherwise one enum joins everything).
const maxUsers = 3

// groupSignals turns the kept signals of the workspace into candidates:
// same source + innermost symbol (or file + constant name) is one group;
// a constant read by at most maxUsers groups joins them; transitions group
// by field and enum type; one rule written in several places (the same
// condition, result and message, or a guard calling the same predicate
// such as canUpdateWebsite) is one group with every place as evidence, and
// a predicate guard joins the predicate's own group; tests attach to the
// candidate whose symbol their describe (or an imported name) names — a
// test no rule takes is no candidate (a test name is no rule).
func groupSignals(sigs []Signal, l outlang.Lang) []*Candidate {
	uf := newUnion()
	keyOf := make([]string, len(sigs))
	constGroup := map[string]string{} // source|NAME → group key of the constant
	var tests []int
	for i := range sigs {
		s := &sigs[i]
		if s.Kind == SigTest {
			tests = append(tests, i)
			continue
		}
		keyOf[i] = groupKey(s)
		if s.Kind == SigConstant {
			constGroup[s.Source+"|"+s.Name] = keyOf[i]
		}
	}
	splitRules(sigs, keyOf)
	sameRule(sigs, keyOf)
	for _, k := range keyOf {
		if k != "" {
			uf.add(k)
		}
	}
	mergeConstantUsers(sigs, keyOf, constGroup, uf)
	joinPredicates(sigs, keyOf, uf)
	groups := map[string][]int{}
	for i, k := range keyOf {
		if k != "" {
			root := uf.find(k)
			groups[root] = append(groups[root], i)
		}
	}
	attachTests(sigs, tests, groups)
	out := make([]*Candidate, 0, len(groups))
	for key, idx := range groups {
		out = append(out, newCandidate(key, sigs, idx, l))
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Key < out[b].Key })
	return out
}

// splitRules gives each further refusal of a function its own key: a
// function that refuses for two different reasons (a department with users,
// a department with child departments) states two rules, so it makes two
// candidates. The first reason keeps the function's key with the signals that
// state no reason; only a reason seen again in the same function stays with it.
func splitRules(sigs []Signal, keyOf []string) {
	first := map[string]string{} // function key → its first reason
	order := make([]int, 0, len(sigs))
	for i := range sigs {
		if keyOf[i] != "" {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(a, b int) bool {
		x, y := &sigs[order[a]], &sigs[order[b]]
		return x.Path < y.Path || x.Path == y.Path && x.Start < y.Start
	})
	for _, i := range order {
		s := &sigs[i]
		r := refusalReason(s)
		if r == "" || s.Symbol == "" {
			continue
		}
		k := keyOf[i]
		if f, ok := first[k]; !ok {
			first[k] = r
		} else if f != r {
			keyOf[i] = k + "|rule:" + r
		}
	}
}

// refusalReason: the reason a refusing condition states — its message, else
// its error code; "" when it refuses without one or does not refuse.
func refusalReason(s *Signal) string {
	if s.Kind != SigCondition && s.Kind != SigPermission || s.Effect != "throw" && s.Effect != EffectDeny {
		return ""
	}
	if m := collapse(s.Message); m != "" {
		return strings.ToLower(m)
	}
	return errorCode(s.EffectText)
}

// guardEffects are the results that make a condition a decision.
var guardEffects = map[string]bool{"throw": true, EffectDeny: true, EffectAllow: true}

// guardCallee: the predicate a guard calls (`!(await canUpdateWebsite(…))` → canUpdateWebsite).
func guardCallee(s *Signal) string {
	if s.Kind != SigCondition && s.Kind != SigPermission || !guardEffects[s.Effect] {
		return ""
	}
	for _, r := range s.Refs {
		if rePredicateFn.MatchString(r) {
			return r
		}
	}
	return ""
}

// sameRule re-keys the signals of one rule written in several places: a
// guard calling the same predicate, or the same condition with the same
// result and message in two or more groups of a source.
func sameRule(sigs []Signal, keyOf []string) {
	where := map[string]map[string]bool{}
	ruleOf := make([]string, len(sigs))
	fields := map[string][]string{} // group|field → the field's bounds in that group
	for i := range sigs {
		if s := &sigs[i]; keyOf[i] != "" && s.Kind == SigSchema && s.Name != "" && validation(*s) {
			fields[keyOf[i]+"|"+s.Name] = append(fields[keyOf[i]+"|"+s.Name], collapse(s.Value))
		}
	}
	for k := range fields {
		sort.Strings(fields[k])
	}
	for i := range sigs {
		s := &sigs[i]
		if keyOf[i] == "" {
			continue
		}
		if f := guardCallee(s); f != "" {
			keyOf[i] = s.Source + "|guard:" + f
			continue
		}
		switch {
		case s.Kind == SigSchema && s.Name != "" && validation(*s): // the same field with the same bounds in several forms / DTOs
			ruleOf[i] = s.Source + "|" + s.Kind + "\x00" + s.Name + "\x00" + strings.Join(fields[keyOf[i]+"|"+s.Name], "\x00")
		case (s.Kind == SigCondition || s.Kind == SigPermission || s.Kind == SigDateTime) && s.Effect != "":
			ruleOf[i] = s.Source + "|" + s.Kind + "\x00" + collapse(s.Text) + "\x00" + s.Effect + "\x00" + collapse(s.Message)
		default:
			continue
		}
		if where[ruleOf[i]] == nil {
			where[ruleOf[i]] = map[string]bool{}
		}
		where[ruleOf[i]][keyOf[i]] = true
	}
	for i, r := range ruleOf {
		if r != "" && len(where[r]) > 1 {
			sum := sha256.Sum256([]byte(r))
			keyOf[i] = sigs[i].Source + "|same:" + hex.EncodeToString(sum[:8])
		}
	}
}

// joinPredicates joins a guard group (source|guard:F) with the group of the
// predicate F itself, when the source defines one.
func joinPredicates(sigs []Signal, keyOf []string, uf *union) {
	byName := map[string][]string{}
	for i := range sigs {
		if keyOf[i] != "" && !strings.Contains(keyOf[i], "|guard:") && !strings.Contains(keyOf[i], "|same:") {
			if n := shortSymbol(sigs[i].Symbol); n != "" {
				byName[sigs[i].Source+"|"+n] = append(byName[sigs[i].Source+"|"+n], keyOf[i])
			}
		}
	}
	for i := range sigs {
		k := keyOf[i]
		f, ok := strings.CutPrefix(k, sigs[i].Source+"|guard:")
		if !ok {
			continue
		}
		if keys := byName[sigs[i].Source+"|"+f]; len(keys) > 0 {
			sort.Strings(keys)
			uf.join(k, keys[0])
		}
	}
}

func groupKey(s *Signal) string {
	if s.Kind == SigTransition {
		enum := ""
		if i := strings.IndexByte(s.To, '.'); i > 0 {
			enum = s.To[:i]
		} else {
			enum = path.Dir(s.Path)
		}
		return s.Source + "|transition:" + s.Name + ":" + enum
	}
	if s.Symbol != "" {
		return s.Source + "|" + s.Symbol
	}
	if s.Owner != "" { // the fields of one schema object are one rule set
		return s.Source + "|" + s.Path + "#" + s.Owner
	}
	if s.Kind == SigConstant {
		return s.Source + "|" + s.Path + "#" + s.Name
	}
	return s.Source + "|" + s.Path + "#L" + strconv.Itoa(s.Start)
}

func mergeConstantUsers(sigs []Signal, keyOf []string, constGroup map[string]string, uf *union) {
	users := map[string]map[string]bool{}
	for i := range sigs {
		for _, r := range sigs[i].Refs {
			ck, ok := constGroup[sigs[i].Source+"|"+r]
			if !ok || keyOf[i] == "" || ck == keyOf[i] {
				continue
			}
			if users[ck] == nil {
				users[ck] = map[string]bool{}
			}
			users[ck][keyOf[i]] = true
		}
	}
	for ck, us := range users {
		if len(us) > maxUsers {
			continue
		}
		for u := range us {
			uf.join(ck, u)
		}
	}
}

// attachTests adds each test signal to the group whose symbol name its
// describe titles (or the names it imports) mention (same source; with
// several, the one in the test's folder, then the smallest key); a test no
// group takes is dropped.
func attachTests(sigs []Signal, tests []int, groups map[string][]int) {
	byName := map[string][]string{}
	for key, idx := range groups {
		for _, i := range idx {
			if n := shortSymbol(sigs[i].Symbol); n != "" {
				byName[sigs[i].Source+"|"+n] = append(byName[sigs[i].Source+"|"+n], key)
			}
		}
	}
	for _, i := range tests {
		s := &sigs[i]
		target := ""
		for _, r := range s.Refs {
			if keys := byName[s.Source+"|"+r]; len(keys) > 0 {
				target = pickGroup(keys, path.Dir(testStem(s.Path)), groups, sigs)
				break
			}
		}
		if target != "" {
			groups[target] = append(groups[target], i)
		}
	}
}

// pickGroup prefers a group with a signal in dir, then the smallest key.
func pickGroup(keys []string, dir string, groups map[string][]int, sigs []Signal) string {
	sort.Strings(keys)
	for _, k := range keys {
		for _, i := range groups[k] {
			if path.Dir(sigs[i].Path) == dir {
				return k
			}
		}
	}
	return keys[0]
}

// shortSymbol: "a/b.ts#Class.method" → "method".
func shortSymbol(sym string) string {
	if i := strings.LastIndexByte(sym, '#'); i >= 0 {
		sym = sym[i+1:]
	}
	if i := strings.LastIndexByte(sym, '.'); i >= 0 {
		sym = sym[i+1:]
	}
	return sym
}

func newCandidate(key string, sigs []Signal, idx []int, l outlang.Lang) *Candidate {
	sort.Slice(idx, func(a, b int) bool {
		x, y := &sigs[idx[a]], &sigs[idx[b]]
		if x.Path != y.Path {
			return x.Path < y.Path
		}
		return x.Start < y.Start
	})
	c := &Candidate{Kind: KindPolicy, Key: key, State: StateLive}
	for _, i := range idx {
		c.Signals = append(c.Signals, sigs[i])
	}
	lead := leadSignal(c.Signals)
	c.Source, c.Path, c.Symbol = lead.Source, lead.Path, lead.Symbol
	fb := fieldBounds(lead, c.Signals)
	other := outlang.KO
	if l == outlang.KO {
		other = outlang.EN
	}
	titled := fb
	if !soleHead(lead, c.Signals) { // the rule itself, no one place's name; earlier runs titled it after the lead
		cp := *fb
		cp.Symbol, cp.Note = "", ""
		titled = &cp
		c.formerTitles = []string{candidateTitle(fb, l), candidateTitle(fb, other)}
	}
	c.Title = candidateTitle(titled, l)
	c.formerTitles = append(c.formerTitles, candidateTitle(titled, other))
	c.InputHash = signalsHash(c.Signals)
	return c
}

// rulePlaces: the functions / classes the rule is written in — tests and the
// constants it reads left out.
func rulePlaces(sigs []Signal) []string {
	var out []string
	for i := range sigs {
		if s := &sigs[i]; s.Kind != SigTest && s.Kind != SigConstant && s.Symbol != "" && !contains(out, s.Symbol) {
			out = append(out, s.Symbol)
		}
	}
	return out
}

// soleHead: the lead's name (the title head) is the name of every place the
// rule is written in. The same Min(0) on CreateOrderDto and CreateShipmentDto
// is one card on both pages: its title names neither.
func soleHead(lead *Signal, sigs []Signal) bool {
	head := shortSymbol(lead.Symbol)
	for _, p := range rulePlaces(sigs) {
		if shortSymbol(p) != head {
			return false
		}
	}
	return true
}

// kindWeight is how much one signal kind says "business rule".
var kindWeight = map[string]float64{SigCondition: 1, SigPermission: 1, SigMessage: 1, SigTransition: 1, SigDateTime: 0.8,
	SigSchema: 0.6, SigConstant: 0.6, SigTest: 0.5}

// leadSignal is the signal the title and the primary symbol come from.
func leadSignal(sigs []Signal) *Signal {
	best := 0
	for i := range sigs {
		if kindWeight[sigs[i].Kind] > kindWeight[sigs[best].Kind] || kindWeight[sigs[i].Kind] == kindWeight[sigs[best].Kind] && sigs[i].Message != "" && sigs[best].Message == "" {
			best = i
		}
	}
	for i := range sigs { // the primary symbol: the first signal that has one
		if sigs[best].Symbol == "" && sigs[i].Symbol != "" && sigs[i].Kind != SigTest {
			cp := sigs[best]
			cp.Symbol = sigs[i].Symbol
			return &cp
		}
	}
	return &sigs[best]
}

// fieldBounds: a schema lead with every bound its field has in the candidate
// (password MinLength(6) + MaxLength(16) → one title "… MinLength(6).MaxLength(16)").
func fieldBounds(lead *Signal, sigs []Signal) *Signal {
	if lead.Kind != SigSchema || lead.Name == "" {
		return lead
	}
	var vals []string
	for _, s := range sigs {
		if s.Kind == SigSchema && s.Name == lead.Name && !contains(vals, s.Value) {
			vals = append(vals, s.Value)
		}
	}
	if len(vals) < 2 {
		return lead
	}
	cp := *lead
	cp.Value = strings.Join(vals, ".")
	return &cp
}

func signalsHash(sigs []Signal) string {
	parts := make([]string, len(sigs))
	for i, s := range sigs {
		parts[i] = s.Kind + "\x00" + s.Path + "\x00" + s.Hash + "\x00" + s.Text + "\x00" + s.Message + "\x00" + s.Note
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x01")))
	return hex.EncodeToString(sum[:])
}

// union is a small union-find over group keys.
type union struct{ parent map[string]string }

func newUnion() *union { return &union{parent: map[string]string{}} }

func (u *union) add(k string) {
	if _, ok := u.parent[k]; !ok {
		u.parent[k] = k
	}
}

func (u *union) find(k string) string {
	for u.parent[k] != k {
		u.parent[k] = u.parent[u.parent[k]]
		k = u.parent[k]
	}
	return k
}

// join keeps the lexically smaller root so the result does not depend on map order.
func (u *union) join(a, b string) {
	ra, rb := u.find(a), u.find(b)
	if ra == rb {
		return
	}
	if rb < ra {
		ra, rb = rb, ra
	}
	u.parent[rb] = ra
}

// --- scoring ---

// domainWords: path words of business areas (score +2).
var domainWords = set("pay payment payments billing bill bills invoice invoices receipt receipts rebate fee fees price prices pricing " +
	"charge charges refund refunds settlement settlements tax discount discounts coupon coupons point points membership memberships " +
	"subscription subscriptions plan plans reservation reservations booking bookings appointment appointments schedule schedules " +
	"reception receptions treatment treatments prescription prescriptions diagnosis insurance claim claims patient patients chart charts " +
	"medical clinic clinics doctor doctors visit visits order orders stock inventory policy policies rule rules calc calculate calculator " +
	"limit limits quota contract contracts benefit benefits deposit deposits penalty commission commissions grade grades reward rewards " +
	"permission permissions role roles auth approval approvals")

// coreDirs / uiDirs nudge business logic up and screen code down.
var (
	coreDirs = set("service services domain domains usecase usecases application core modules module server api handlers repository repositories policy rules lib")
	uiDirs   = set("components component views view pages page layouts layout ui widgets widget")
)

// score fills c.Score and c.Breakdown (design §5.5: domain folder + message +
// test + churn), deterministic.
func score(c *Candidate, tested bool, churn int) {
	b := map[string]float64{}
	kinds := map[string]bool{}
	ruleSigs, decision, valuesOnly := 0, false, true
	guarded := hasGuard(c.Signals)
	for _, s := range c.Signals {
		if s.Kind != SigTest {
			kinds[s.Kind] = true
			ruleSigs++
		}
		tech := technical(s, c.Path)
		decision = decision || !tech && (s.Kind == SigTransition && (s.From != "" || guarded) || s.Kind == SigSchema && validation(s) ||
			s.Kind == SigMessage && ruleWording(s.Message) && !messageNoise(&s) ||
			(s.Kind == SigCondition || s.Kind == SigPermission || s.Kind == SigDateTime) && guardEffects[s.Effect] && !identityCheck(s))
		valuesOnly = valuesOnly && (s.Kind == SigConstant && s.Note == "" || s.Kind == SigTest)
		b["base"] = math.Max(b["base"], kindWeight[s.Kind])
		if s.Message != "" && !tech && !messageNoise(&s) { // a notice or a missing-data error says no rule
			b["message"] = 2
			if ruleWording(s.Message) {
				b["messageRule"] = 1
			}
		}
		if s.Note != "" {
			b["note"] = 0.5
		}
		if s.Kind == SigTest {
			tested = true
		}
	}
	pw := words(c.Path)
	for _, w := range pw {
		if domainWords[w] {
			b["domain"] = 2
		}
		if coreDirs[w] {
			b["core"] = 0.5
		}
		if uiDirs[w] {
			b["ui"] = -1
		}
	}
	if tested {
		b["test"] = 1.5
	}
	if churn > 0 {
		b["churn"] = math.Min(2, 0.5*math.Log2(1+float64(churn)))
	}
	b["kinds"] = math.Min(2, 0.5*float64(max(0, len(kinds)-1)))
	b["signals"] = math.Min(1, 0.2*float64(ruleSigs))
	if decision { // a condition with its result (reject · allow · error) or a state change
		b["decision"] = decisionWeight
	}
	if valuesOnly { // a value restated with no condition using it
		b["valueOnly"] = valueOnlyWeight
	}
	if inputCheck(c.Signals) { // a DTO / form length or format bound: kept, but below the rules
		b["input"] = inputWeight
	}
	if allTechnical(c) { // a no-op, an outside service's state, a framework or token check
		b["technical"] = technicalWeight
	}
	if formValidator(pw) || validatorFile(c.Path) {
		b["form"] = formWeight
	}
	if shapingFunc(c.Symbol) || helperDir(c.Path) {
		b["shaping"] = shapingWeight
	}
	total := 0.0
	for k, v := range b {
		b[k] = math.Round(v*100) / 100
		total += v
	}
	c.Breakdown, c.Score = b, math.Round(total*100)/100
}

// reValidation: an input check with a bound or a pattern (min(8), MaxLength(20), regex).
var reValidation = regexp.MustCompile(`^(min|max|length|gte|lte|gt|lt|regex|matches|pattern|Min|Max|MinLength|MaxLength|Length|Matches|ArrayMaxSize|ArrayMinSize)\(`)

// validation: a schema signal that bounds or patterns an input (not a DB column default).
func validation(s Signal) bool {
	for _, p := range s.Parts {
		if reValidation.MatchString(p) {
			return true
		}
	}
	return false
}

// ruleShaped: the candidate states a rule a person can judge — a condition
// with its result (reject · allow · error, or a number / constant threshold
// that sets or computes a value), a state change, a permission, an input
// bound, a message that is no notice, a business value its comment names, or
// one a document states. A value restated alone, a branch
// that picks a label, or test names only make no card (B4: 사람이 볼 카드는 규칙만).
func ruleShaped(c *Candidate) bool {
	if len(c.Docs.Conflicts) > 0 || c.Breakdown["docs"] > 0 {
		return true // a document states it, or says another value
	}
	guarded := hasGuard(c.Signals)
	for _, s := range c.Signals {
		switch s.Kind {
		case SigConstant:
			if s.Note != "" { // a business value the code comment names (documents are checked against it)
				return true
			}
		case SigTransition:
			if s.From != "" || guarded { // from → to, or set only past a check; a bare assignment restates the action
				return true
			}
		case SigPermission:
			if !identityCheck(s) {
				return true
			}
		case SigSchema:
			if validation(s) {
				return true
			}
		case SigMessage:
			if !messageNoise(&s) {
				return true
			}
		case SigCondition, SigDateTime:
			if guardEffects[s.Effect] && !identityCheck(s) || s.Message != "" && !messageNoise(&s) || thresholdLiteral(s.Literals) && !identityCheck(s) {
				return true
			}
		}
	}
	return false
}

// hasGuard: a condition with a result (reject · allow · error) among the signals.
func hasGuard(sigs []Signal) bool {
	for _, s := range sigs {
		if (s.Kind == SigCondition || s.Kind == SigPermission) && guardEffects[s.Effect] && !identityCheck(s) {
			return true
		}
	}
	return false
}

// reIDEquals: one part of a condition that compares an id with a constant or
// literal (`Number(user.id) === ROOT_USER_ID`, `id === 1`); reIDPresent: a
// part that only checks the id is there (`user.id != null`, `user.id !== ”`).
var (
	reIDEquals  = regexp.MustCompile(`^[!(\s]*[\w.?()]*(?:\bid|Id|ID)\)?\s*===?\s*(?:[A-Z][A-Z0-9_]*|\d+|'[^']*'|"[^"]*")[)\s]*$`)
	reIDPresent = regexp.MustCompile(`^[!(\s]*[\w.?]*(?:\bid|Id|ID)\s*!==?\s*(?:null|undefined|''|"")[)\s]*$`)
)

// identityCheck: a branch with no message that answers by who a record is —
// "the built-in admin is user 1" — an identity, not a rule a person decides.
// A refusal that says why (`id === ROOT_ROLE_ID` → "不能删除超级管理员") is a rule.
func identityCheck(s Signal) bool {
	if s.Message != "" || !guardEffects[s.Effect] {
		return false
	}
	eq := false
	for _, part := range strings.Split(s.Text, "&&") {
		part = strings.TrimSpace(part)
		switch {
		case reIDEquals.MatchString(part):
			eq = true
		case reIDPresent.MatchString(part):
		default:
			return false
		}
	}
	return eq
}

// thresholdLiteral: a number other than 0 / ±1 or a SCREAMING constant among the literals.
func thresholdLiteral(lits []string) bool {
	for _, l := range lits {
		if n, err := strconv.ParseFloat(l, 64); err == nil && (n >= 2 || n <= -2 || n > 0 && n < 1) {
			return true
		}
		if reScreaming.MatchString(l) && len(l) > 1 {
			return true
		}
	}
	return false
}

// inputCheck: every rule signal is an input bound with plain numbers or a
// format (MinLength(4), min(8).max(100), email()) — the length and format
// checks every form has. A bound named by a constant (ArrayMaxSize(MAX_ITEMS))
// or a column default is a product decision and stays (B4 2차 판정: DTO·폼의
// 길이·형식 검사는 업무 규칙이 아니다).
func inputCheck(sigs []Signal) bool {
	n := 0
	for _, s := range sigs {
		switch {
		case s.Kind == SigTest:
			continue
		case s.Kind != SigSchema || !validation(s):
			return false
		}
		n++ // a named bound (ArrayMaxSize(NETDISK_HANDLE_MAX_ITEM)) is still an input check (B4 r5)
	}
	return n > 0
}

// formValidator: screen code of a form (views/…/formSchemas.ts, components/…/rules.ts)
// — a form's own check before the server sees the input.
func formValidator(pathWords []string) bool {
	ui, form := false, false
	for _, w := range pathWords {
		ui = ui || uiDirs[w]
		form = form || formWords[w]
	}
	return ui && form
}

var formWords = set("form forms schema schemas validator validators validate validation rules")

// shapingFunc: a function that filters, maps or formats data
// (filterAsyncRoutes, transformMenuToRoutes, formatDate) — its branches
// shape a list or a value for the next step, they decide nothing.
func shapingFunc(symbol string) bool {
	name := symbol
	if i := strings.LastIndexAny(name, "#."); i >= 0 {
		name = name[i+1:]
	}
	return reShaping.MatchString(name)
}

// helperDir: code under a utils / helpers folder (src/utils/ip.util.ts) —
// shared helpers every app has, called by the rules rather than being them.
func helperDir(path string) bool {
	dirs := strings.Split(path, "/")
	for _, d := range dirs[:max(len(dirs)-1, 0)] {
		if helperDirs[strings.ToLower(d)] {
			return true
		}
	}
	return false
}

var helperDirs = set("utils util helpers helper")

var reShaping = regexp.MustCompile(`^(filter|map|transform|format|parse|build|convert|normalize|sort|render|resolve|serialize|to)[A-Z]`)

// inputWeight / formWeight / shapingWeight: kept as candidates and cards, ranked below the rules.
const (
	inputWeight   = -3.0
	formWeight    = -2.0
	shapingWeight = -1.5
)

// decisionWeight / valueOnlyWeight: a rule is a condition and its result
// (B4: 조건 + 결과 규칙 우선); a constant on its own only restates a value.
const (
	decisionWeight  = 1.5
	valueOnlyWeight = -2.0
)

// repeatWeight: candidates whose lead message another, better candidate
// already states are the same rule (or the same notice) guarded in several
// places — they rank below the first one (shown once near the top).
const repeatWeight = -2.0

// scoreRepeats lowers every candidate but the best (list sorted by score)
// of those sharing a lead message.
func scoreRepeats(list []*Candidate) {
	seen := map[string]bool{}
	for _, c := range list {
		m := collapse(leadSignal(c.Signals).Message)
		if m == "" {
			continue
		}
		if seen[m] {
			c.Breakdown["repeat"] = repeatWeight
			c.Score = math.Round((c.Score+repeatWeight)*100) / 100
		}
		seen[m] = true
	}
}

// docWeight: a candidate whose rule a document, ticket, PR or chat states
// (DESIGN §5.6) ranks above one only the code states. A mention of its
// names only (identifier) says nothing about the rule and adds nothing.
const docWeight = 3.0

// scoreDocs adds the document check to the score (after score).
func scoreDocs(c *Candidate) {
	for _, d := range c.Docs.Matches {
		if d.Kind != "identifier" {
			c.Breakdown["docs"] = docWeight
			c.Score = math.Round((c.Score+docWeight)*100) / 100
			return
		}
	}
}

// testStems are "dir/base" of test files (rebate.spec.ts → dir/rebate) per
// source, so a candidate in dir/rebate.ts counts as tested.
func testStem(p string) string {
	dir, base := path.Dir(p), path.Base(p)
	for _, suf := range []string{".spec.", ".test."} {
		if i := strings.Index(base, suf); i > 0 {
			base = base[:i]
		}
	}
	base = strings.TrimSuffix(base, path.Ext(base))
	dir = strings.TrimSuffix(strings.TrimSuffix(dir, "/__tests__"), "__tests__")
	return dir + "/" + base
}

func codeStem(p string) string {
	return path.Dir(p) + "/" + strings.TrimSuffix(path.Base(p), path.Ext(p))
}
