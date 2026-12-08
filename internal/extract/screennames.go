package extract

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Human-written names of screens and actions (atlas.md §3-7-5 "사람이 읽는
// 화면·행동 이름"): client route titles, menu entries, screen headings and
// button text, plus branch conditions of functions. The journey list names
// a journey from these instead of asking the model.

const (
	labelRunes = 40  // longest kept label
	condRunes  = 120 // longest kept branch condition
	branchMax  = 40  // branch facts kept per symbol
)

// keyLike matches i18n keys and identifiers: "menu.payment", "user-list", "home".
var keyLike = regexp.MustCompile(`^[A-Za-z0-9_$]+([.\-:/][A-Za-z0-9_$]+)*$`)

// humanText reports whether s reads as words people wrote. Strict (route
// and menu `name`): it must hold a letter outside ASCII (Korean, …). Else
// any text with a letter that is not an i18n key or a lowercase identifier
// ("Payments" and "새 고객 접수" pass, "menu.pay" and "home" do not).
func humanText(s string, strict bool) bool {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > labelRunes {
		return false
	}
	letter, wide := false, false
	for _, r := range s {
		if unicode.IsLetter(r) {
			letter = true
			if r > unicode.MaxASCII {
				wide = true
			}
		}
	}
	switch {
	case !letter:
		return false
	case wide:
		return true
	case strict:
		return false
	}
	if strings.Contains(s, " ") {
		return true
	}
	return !keyLike.MatchString(s) || unicode.IsUpper(rune(s[0])) && !strings.ContainsAny(s, ".-_:/")
}

// nameRunes is the longest heading or button text kept as a name.
const nameRunes = 24

// nameLike: text people wrote that reads as a name, not a sentence — a
// heading or button text of at most nameRunes runes that does not end in
// . ? ! nor hold ". " (helper text, guidance).
func nameLike(s string) bool {
	s = strings.TrimSpace(s)
	if !humanText(s, false) || utf8.RuneCountInString(s) > nameRunes || strings.Contains(s, ". ") {
		return false
	}
	return !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "?") && !strings.HasSuffix(s, "!")
}

// cleanLabel collapses spaces and clips a label.
func cleanLabel(s string) string { return clip(s, labelRunes) }

// routeTitle is the human name of a route record: meta.title (or
// meta.label / meta.name), then a route name in people's words.
func (a *analyzer) routeTitle(props map[string]int) string {
	if m, ok := props["meta"]; ok && a.kind(m) == "object" {
		mp := a.objectProps(m)
		for _, k := range []string{"title", "label", "pageTitle", "name"} {
			if v, ok := mp[k]; ok {
				if s, ok := a.stringValue(v); ok && humanText(s, k == "name") {
					return cleanLabel(s)
				}
			}
		}
	}
	if v, ok := props["name"]; ok {
		if s, ok := a.stringValue(v); ok && humanText(s, true) {
			return cleanLabel(s)
		}
	}
	return ""
}

// uiDeps: the file belongs to a front-end package (menus, JSX actions).
func (d deps) ui() bool {
	return d["vue"] || d["react"] || d["react-native"] || d["vue-router"] || d["react-router"] || d["react-router-dom"] || d["next"] || d["nuxt"]
}

var (
	menuPathKeys  = []string{"href", "path", "to", "route", "link", "url"}
	menuLabelKeys = []string{"title", "label", "text", "name"}
	menuGroupKeys = map[string]bool{"subMenu": true, "submenu": true, "subMenus": true, "children": true, "items": true, "menus": true, "subItems": true}
)

// onMenuObject records a menu entry: an object literal with a client path
// ("/…") and a human label that is not a route record.
func (a *analyzer) onMenuObject(i int) {
	if !a.deps.ui() {
		return
	}
	props := a.objectProps(i)
	if hasAnyKey(props, a.rules.RouteKeys) {
		return
	}
	p := a.menuPath(props)
	label := a.menuLabel(props)
	if p == "" || label == "" {
		return
	}
	a.f.labels = append(a.f.labels, uiLabel{kind: LabelMenu, path: p, label: label, grp: a.menuGroup(i), line: a.line(i)})
}

func (a *analyzer) menuPath(props map[string]int) string {
	for _, k := range menuPathKeys {
		if v, ok := props[k]; ok {
			if s, ok := a.stringValue(v); ok && strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
				return s
			}
		}
	}
	return ""
}

func (a *analyzer) menuLabel(props map[string]int) string {
	for _, k := range menuLabelKeys {
		if v, ok := props[k]; ok {
			if s, ok := a.stringValue(v); ok && humanText(s, k == "name") {
				return cleanLabel(s)
			}
		}
	}
	return ""
}

// menuGroup is the label of the menu entry whose subMenu / children array
// holds the object i ("" = top level).
func (a *analyzer) menuGroup(i int) string {
	arr := a.parent(i)
	if arr < 0 || a.kind(arr) != "array" {
		return ""
	}
	pair := a.parent(arr)
	if pair < 0 || a.kind(pair) != "pair" {
		return ""
	}
	if k := a.field(pair, "key"); k < 0 || !menuGroupKeys[a.text(k)] {
		return ""
	}
	obj := a.parent(pair)
	if obj < 0 || a.kind(obj) != "object" {
		return ""
	}
	return a.menuLabel(a.objectProps(obj))
}

// jsxEvents are the JSX props of a screen action.
var jsxEvents = map[string]string{"onClick": "click", "onPress": "press", "onSubmit": "submit"}

// onJSXAttribute records <button onClick={onPay}>결제</button>.
func (a *analyzer) onJSXAttribute(i int) {
	cs := a.named(i)
	if len(cs) < 2 || a.kind(cs[0]) != "property_identifier" {
		return
	}
	event, ok := jsxEvents[a.text(cs[0])]
	if !ok || a.kind(cs[1]) != "jsx_expression" {
		return
	}
	open := a.parent(i)
	if open < 0 || (a.kind(open) != "jsx_opening_element" && a.kind(open) != "jsx_self_closing_element") {
		return
	}
	expr := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(a.text(cs[1]), "{"), "}"))
	act := uiAction{event: event, handler: handlerName(expr), line: a.line(i), sym: -1}
	act.label = a.jsxLabel(open)
	if act.handler != "" && !strings.Contains(act.handler, ".") {
		if s := a.topSymbol(act.handler); s >= 0 {
			act.sym, act.bound = s, BoundName
		}
	}
	if act.sym < 0 && a.owner[i] >= 0 {
		act.sym, act.bound = a.owner[i], BoundOwner
	}
	a.f.actions = append(a.f.actions, act)
}

// topSymbol is the function or method symbol of the file with this name, or -1.
func (a *analyzer) topSymbol(name string) int32 {
	for k, s := range a.f.symbols {
		if s.name == name && (s.kind == "function" || s.kind == "method") {
			return int32(k)
		}
	}
	return -1
}

// jsxLabel is the text of the element (nested text included, {…} skipped),
// else its aria-label / label / title attribute.
func (a *analyzer) jsxLabel(open int) string {
	if a.kind(open) == "jsx_opening_element" {
		if el := a.parent(open); el >= 0 && a.kind(el) == "jsx_element" {
			var b strings.Builder
			a.t.Walk(el, func(j int) bool {
				switch a.kind(j) {
				case "jsx_expression", "jsx_opening_element", "jsx_closing_element":
					return j == el
				case "jsx_text", "html_character_reference":
					b.WriteString(" " + a.text(j))
				}
				return true
			})
			if s := cleanLabel(b.String()); nameLike(s) {
				return s
			}
		}
	}
	return a.jsxAttrLabel(open)
}

func (a *analyzer) jsxAttrLabel(open int) string {
	attrs := map[string]string{}
	for _, c := range a.named(open) {
		if a.kind(c) != "jsx_attribute" {
			continue
		}
		cs := a.named(c)
		if len(cs) == 2 && a.kind(cs[0]) == "property_identifier" {
			if s, ok := a.stringValue(cs[1]); ok {
				attrs[a.text(cs[0])] = s
			}
		}
	}
	for _, k := range []string{"aria-label", "label", "title"} {
		if s := cleanLabel(attrs[k]); nameLike(s) {
			return s
		}
	}
	return ""
}

// onJSXHeading records the text of the first <h1> / <title> of a file.
func (a *analyzer) onJSXHeading(i int) {
	open := a.field(i, "open_tag")
	if open < 0 {
		return
	}
	n := a.field(open, "name")
	if n < 0 || (a.text(n) != "h1" && a.text(n) != "title") || a.hasLabel(LabelHeading) {
		return
	}
	if s := a.jsxLabel(open); s != "" {
		a.f.labels = append(a.f.labels, uiLabel{kind: LabelHeading, label: s, line: a.line(i)})
	}
}

func (a *analyzer) hasLabel(kind string) bool {
	for _, l := range a.f.labels {
		if l.kind == kind {
			return true
		}
	}
	return false
}

var (
	arrowHead = regexp.MustCompile(`^(?:async\s+)?(?:\([^()]*\)|[\p{L}_$][\p{L}\p{N}_$]*)\s*=>\s*`)
	callHead  = regexp.MustCompile(`^(?:await\s+|void\s+)?([\p{L}_$][\p{L}\p{N}_$]*(?:\??\.[\p{L}_$][\p{L}\p{N}_$]*)*)\s*(\(|;|$)`)
)

// handlerName is the function a handler expression calls: "onPay",
// "onPay($event)", "() => save(row)", "navigator.move(-1)" ("navigator.move").
// Assignments, emits and anything else give "".
func handlerName(expr string) string {
	e := strings.TrimSpace(expr)
	e = arrowHead.ReplaceAllString(e, "")
	e = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(e), "{"))
	m := callHead.FindStringSubmatch(e)
	if m == nil {
		return ""
	}
	name := strings.ReplaceAll(m[1], "?.", ".")
	switch name {
	case "emit", "$emit", "props.onClick", "this.$emit":
		return ""
	}
	return strings.TrimPrefix(name, "this.")
}

// onBranch records an if or switch inside a function or method.
func (a *analyzer) onBranch(i int) {
	sym := a.owner[i]
	if sym < 0 {
		return
	}
	if k := a.f.symbols[sym].kind; k != "function" && k != "method" {
		return
	}
	if a.branchCount(sym) >= branchMax {
		return
	}
	switch a.kind(i) {
	case "if_statement":
		c := a.field(i, "condition")
		if c < 0 {
			return
		}
		kind := BranchIf
		if a.endsInExit(a.field(i, "consequence")) {
			kind = BranchGuard
		}
		a.addBranch(kind, unparen(a.text(c)), i, sym)
	case "switch_statement":
		v := a.field(i, "value")
		if v < 0 {
			return
		}
		a.addBranch(BranchSwitch, a.switchCond(i, unparen(a.text(v))), i, sym)
	}
}

func (a *analyzer) addBranch(kind, cond string, i int, sym int32) {
	if cond = clip(cond, condRunes); cond != "" {
		a.f.branches = append(a.f.branches, branchFact{kind: kind, cond: cond, line: a.line(i), sym: sym})
	}
}

func (a *analyzer) branchCount(sym int32) int {
	n := 0
	for _, b := range a.f.branches {
		if b.sym == sym {
			n++
		}
	}
	return n
}

// endsInExit: a statement that is, or a block whose last statement is, a
// return or throw.
func (a *analyzer) endsInExit(s int) bool {
	if s < 0 {
		return false
	}
	if a.kind(s) == "statement_block" {
		cs := a.named(s)
		if len(cs) == 0 {
			return false
		}
		s = cs[len(cs)-1]
	}
	return a.kind(s) == "return_statement" || a.kind(s) == "throw_statement"
}

// switchCond is "<value>: <case> · <case> · default" (at most 6 cases).
func (a *analyzer) switchCond(i int, value string) string {
	body := a.field(i, "body")
	if body < 0 {
		return value
	}
	var cases []string
	for _, c := range a.named(body) {
		switch a.kind(c) {
		case "switch_case":
			if v := a.field(c, "value"); v >= 0 && len(cases) < 6 {
				cases = append(cases, clip(a.text(v), 30))
			}
		case "switch_default":
			cases = append(cases, "default")
		}
	}
	if len(cases) == 0 {
		return value
	}
	return value + ": " + strings.Join(cases, " · ")
}

func unparen(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		s = s[1 : len(s)-1]
	}
	return strings.TrimSpace(s)
}
