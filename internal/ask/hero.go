package ask

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// Hero kinds: the block that answers the question at a glance, picked by
// the model from the kind of question (what values, what happens, when it
// is refused, who). The screen draws it first; the sentences back it.
const (
	HeroFields = "fields" // values a person enters or the request sends
	HeroSteps  = "steps"  // what happens, in order
	HeroChecks = "checks" // when it is blocked or refused
	HeroPeople = "people" // who uses, owns or decides it
)

// maxHeroItems bounds one block (a create form with twenty inputs fits).
const maxHeroItems = 24

// maxHeroFaces bounds the other blocks offered beside the hero.
const maxHeroFaces = 2

// Hero is one block of the answer: its items each point at the verified
// claims that state them (Claims: 1-based numbers into Answer.Claims). An
// item whose claims all failed verification is not shown.
type Hero struct {
	Kind  string     `json:"kind"`
	Items []HeroItem `json:"items"`
}

// HeroItem is one row of a hero block. Which fields are filled depends on
// the kind: fields use Label/Key/Detail/Default/Rule/Optional/Sub/Auto,
// steps Label/Detail/Layer/Key, checks Group/Label/Detail/Layer, people
// Label/Detail.
type HeroItem struct {
	Label    string `json:"label"`
	Key      string `json:"key,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Default  string `json:"default,omitempty"`
	Rule     string `json:"rule,omitempty"`
	Layer    string `json:"layer,omitempty"`
	Group    string `json:"group,omitempty"`
	Optional bool   `json:"optional,omitempty"`
	Sub      bool   `json:"sub,omitempty"`
	Auto     bool   `json:"auto,omitempty"`
	// Ref: a row read from this code, not stated by a sentence (Claims
	// empty) — the fields of a list's element (listElemFields).
	Ref    string `json:"ref,omitempty"`
	Claims []int  `json:"claims"`
}

// heroContract is added to the contract of a question that is not an
// impact question: the hero block and the sentence numbers it cites.
const heroContract = `
- Give every "answer" sentence its number "n" (1, 2, 3… in order).
- In "hero", pick the one block that answers this question at a glance and fill it from your sentences:
  "fields" when the question asks what values are entered, sent or chosen: one item per value, in screen order. label = its business name, key = the name it is sent under (verbatim from the evidence), detail = its type or choices, default = its default value, rule = the rule or limit on it, optional = true when it may be left out, sub = true when it belongs to the item above it (a field of each element of the list above, or of the record above), auto = true for a value the system fills in rather than a person.
  "steps" when the question asks what happens or how it works: one item per step, in order. label = what happens in business words, detail = the gist in one short line, layer = screen | api | process | data, key = the function, route or table (verbatim).
  "checks" when the question asks when it fails, is blocked or refused: one item per condition. group = where it is stopped (such as "blocked on the screen", "server refuses: request", "server refuses: amounts"), label = the condition, detail = what the user sees (the message verbatim) or the effect, layer = screen | server.
  "people" when the question asks who uses, owns or decides it: label = the person or role, detail = what they do with it.
  Each item lists in "claims" the "n" of the answer sentences that state it; leave out an item no sentence states. Use null when no block fits.
- In "faces", give up to 2 more blocks of the other kinds when your sentences support them (same rules), so the reader can switch.`

// heroSchema is the hero part of the output schema.
const heroSchema = `,
 "hero":{"kind":"fields|steps|checks|people","items":[{"label":"","key":"","detail":"","default":"","rule":"","layer":"","group":"","optional":false,"sub":false,"auto":false,"claims":[1]}]},
 "faces":[{"kind":"…","items":[]}]}`

// withHero adds the hero rules and schema to a contract.
func withHero(c string) string {
	c = strings.Replace(c, "\n{language}", heroContract+conclusionContract+"\n{language}", 1)
	c = strings.Replace(c, `"answer":[{"role"`, `"answer":[{"n":1,"role"`, 1)
	if i := strings.LastIndex(c, "}"); i >= 0 {
		c = c[:i] + heroSchema[:len(heroSchema)-1] + conclusionSchema + "}" + c[i+1:]
	}
	return c
}

// heroLayers are the layers each kind knows.
var heroLayers = map[string][]string{
	HeroSteps:  {"screen", "api", "process", "data"},
	HeroChecks: {"screen", "server"},
}

// heroBlocks maps the model's hero and faces onto the kept claims: an item
// keeps the claim numbers that passed verification (the rest are dropped)
// and is left out when none is left; a block with no item is left out. A
// key that is not in the code the item's claims cite (nor a step of the
// call chain) is cleared, not trusted. Faces repeat no kind.
func heroBlocks(out modelOutput, kept []int, claims []Claim, quotes map[string]string, chain []string) (*Hero, []Hero) {
	claimOf := claimNumbers(out.Answer, kept)
	block := func(raw json.RawMessage) *Hero {
		var m map[string]any
		if len(raw) == 0 || json.Unmarshal(raw, &m) != nil {
			return nil
		}
		return heroBlock(m, claimOf, claims, quotes, chain)
	}
	hero := block(out.Hero)
	var faces []Hero
	var list []json.RawMessage
	_ = json.Unmarshal(out.Faces, &list)
	seen := map[string]bool{}
	if hero != nil {
		seen[hero.Kind] = true
	}
	for _, raw := range list {
		f := block(raw)
		if f == nil || seen[f.Kind] || len(faces) == maxHeroFaces {
			continue
		}
		seen[f.Kind] = true
		if hero == nil { // the first block that survives leads
			hero = f
			continue
		}
		faces = append(faces, *f)
	}
	return hero, faces
}

// claimNumbers maps a model sentence number ("n", else its position) to the
// 1-based number of the claim it became, for the sentences that were kept.
func claimNumbers(sentences []sentence, kept []int) map[int]int {
	byIndex := map[int]int{}
	for c, i := range kept {
		byIndex[i] = c + 1
	}
	numbered := false
	for _, s := range sentences {
		if number(s.N) > 0 {
			numbered = true
			break
		}
	}
	out := map[int]int{}
	for i, s := range sentences {
		n := i + 1
		if numbered {
			n = number(s.N)
		}
		if c, ok := byIndex[i]; ok && n > 0 {
			if _, dup := out[n]; !dup {
				out[n] = c
			}
		}
	}
	return out
}

func heroBlock(m map[string]any, claimOf map[int]int, claims []Claim, quotes map[string]string, chain []string) *Hero {
	kind := strings.ToLower(text(m["kind"]))
	switch kind {
	case HeroFields, HeroSteps, HeroChecks, HeroPeople:
	default:
		return nil
	}
	raw, _ := m["items"].([]any)
	h := &Hero{Kind: kind, Items: []HeroItem{}}
	for _, r := range raw {
		im, ok := r.(map[string]any)
		if !ok || len(h.Items) == maxHeroItems {
			continue
		}
		it := HeroItem{
			Label: text(im["label"]), Key: text(im["key"]), Detail: text(im["detail"]), Default: text(im["default"]),
			Rule: text(im["rule"]), Group: text(im["group"]), Layer: layer(kind, text(im["layer"])),
			Optional: flag(im["optional"]), Sub: flag(im["sub"]), Auto: flag(im["auto"]), Claims: []int{},
		}
		list, _ := im["claims"].([]any)
		for _, v := range list {
			if c, ok := claimOf[number(v)]; ok && !containsInt(it.Claims, c) {
				it.Claims = append(it.Claims, c)
			}
		}
		if it.Label == "" || len(it.Claims) == 0 {
			continue
		}
		if it.Key != "" && !keyCited(it.Key, it.Claims, claims, quotes, chain) {
			it.Key = ""
		}
		h.Items = append(h.Items, it)
	}
	if len(h.Items) == 0 {
		return nil
	}
	return h
}

// keyWord is one identifier-like word of a key ("결제목록[].결제수단" → 결제목록, 결제수단).
var keyWord = regexp.MustCompile(`[\p{L}_$][\p{L}\p{N}_$]+`)

// keyCited: every word of the key is in the code the item's claims cite, or
// in a step of the call chain (a route's path is joined from its router).
func keyCited(key string, nums []int, claims []Claim, quotes map[string]string, chain []string) bool {
	var hay strings.Builder
	for _, n := range nums {
		if n < 1 || n > len(claims) {
			continue
		}
		for _, e := range claims[n-1].Evidence {
			hay.WriteString(quotes[e.Ref])
			hay.WriteString("\n")
		}
	}
	for _, s := range chain {
		hay.WriteString(s)
		hay.WriteString("\n")
	}
	h := strings.ToLower(hay.String())
	words := keyWord.FindAllString(key, -1)
	if len(words) == 0 {
		return false
	}
	for _, w := range words {
		if !strings.Contains(h, strings.ToLower(w)) {
			return false
		}
	}
	return true
}

// heroQuotes are the pack items' code by ref, and chainLabels the call
// chain's step labels: what a hero key is checked against.
func heroQuotes(pack Pack) (map[string]string, []string) {
	q := map[string]string{}
	for _, it := range pack.Items {
		q[it.Ref] = it.Evidence.Quote
	}
	var chain []string
	if pack.Flow != nil {
		chain = append(chain, pack.Flow.Label)
		for _, s := range pack.Flow.Steps {
			chain = append(chain, s.Label)
		}
		for _, s := range pack.Flow.Screens {
			chain = append(chain, s.Label)
		}
	}
	return q, chain
}

func layer(kind, raw string) string {
	l := strings.ToLower(strings.TrimSpace(raw))
	for _, k := range heroLayers[kind] {
		if k == l {
			return l
		}
	}
	return ""
}

func text(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func flag(v any) bool {
	b, _ := v.(bool)
	return b
}

// number reads a sentence number written as 3, 3.0 or "3".
func number(v any) int {
	switch x := v.(type) {
	case float64:
		if x == float64(int(x)) {
			return int(x)
		}
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err == nil {
			return n
		}
	}
	return 0
}
