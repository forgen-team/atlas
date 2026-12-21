// Package verify is the shared citation check of DESIGN §6.4: every sentence
// an LLM writes from an evidence pack is checked locally and
// deterministically before anything is stored or shown.
//
// Use it in three steps (L2..L8 narration, L6 questions and L7 impact alike):
//
//	var p verify.Pack
//	ref := p.Add(ev)              // "E1", "E2", … in the order added
//	user := p.Format()            // the §6.3 pack text for the prompt
//	res, err := verify.Check(ctx, db, &p, sentences, verify.Options{})
//	err = verify.Record(ctx, db, callID, res)   // llm_outputs.verify_log_json
//
// Check runs the six steps per sentence: (1) cited ids exist in the pack,
// (2) each evidence location still exists in the database (snapshot file and
// line range, raw item, PR number, issue key, document, commit), (3) every
// number, identifier, quoted string, issue key and PR number of the sentence
// occurs in the quotes of its remaining evidence (evidence.Verify), (4) the
// optional quote field occurs in one of those quotes, (5) the grade is
// computed by evidence.GradeClaim and a sentence left without evidence moves
// to Unknowns, (6) a per-sentence log entry says what was kept or why it was
// removed.
package verify

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
)

// Item is one evidence of a pack with the reference the model cites ("E3").
type Item struct {
	Ref      string            `json:"ref"`
	Evidence evidence.Evidence `json:"evidence"`
}

// Pack is an evidence pack: the only evidence a model may cite. The zero
// value is an empty pack.
type Pack struct {
	items []Item
	byRef map[string]int
}

// Add appends ev and returns its reference ("E1" for the first item). The
// same evidence added twice gets two references.
func (p *Pack) Add(ev evidence.Evidence) string {
	if p.byRef == nil {
		p.byRef = map[string]int{}
	}
	ref := "E" + strconv.Itoa(len(p.items)+1)
	p.byRef[ref] = len(p.items)
	p.items = append(p.items, Item{Ref: ref, Evidence: ev})
	return ref
}

// Extend adds lines under the quote of ref.
func (p *Pack) Extend(ref, text string) {
	if i, ok := p.byRef[NormRef(ref)]; ok {
		p.items[i].Evidence.Quote += "\n" + text
	}
}

// NewPack is a pack of evs referenced E1..En in order.
func NewPack(evs []evidence.Evidence) *Pack {
	p := &Pack{}
	for _, ev := range evs {
		p.Add(ev)
	}
	return p
}

// Items lists the pack in reference order.
func (p *Pack) Items() []Item { return p.items }

// Len is the number of items.
func (p *Pack) Len() int { return len(p.items) }

// Lookup finds the item of a reference. It accepts what models write:
// "E3", "e3", " E3 ", "[E3]".
func (p *Pack) Lookup(ref string) (Item, bool) {
	i, ok := p.byRef[NormRef(ref)]
	if !ok {
		return Item{}, false
	}
	return p.items[i], true
}

// NormRef normalises a cited reference to "E<n>".
func NormRef(ref string) string {
	r := strings.ToUpper(strings.Trim(strings.TrimSpace(ref), "[]()"))
	return strings.TrimSpace(r)
}

// EvidenceIDs are the distinct evidence ids of the pack (egress.Request.EvidenceIDs).
func (p *Pack) EvidenceIDs() []string {
	out := []string{}
	seen := map[string]bool{}
	for _, it := range p.items {
		if !seen[it.Evidence.ID] {
			seen[it.Evidence.ID] = true
			out = append(out, it.Evidence.ID)
		}
	}
	return out
}

// Format is the whole pack as prompt text, one item per block (DESIGN §6.3).
func (p *Pack) Format() string {
	var b strings.Builder
	for _, it := range p.items {
		b.WriteString(FormatItem(it))
		b.WriteByte('\n')
	}
	return b.String()
}

// FormatItem renders one item in the §6.3 pack format:
//
//	E3 [pr #1432 2024-03-02] "…quote…"
//	E1 [code utilities/src/payment/discount.ts:88-104 @a1b2c3d]
//	```ts
//	…lines…
//	```
func FormatItem(it Item) string {
	ev := it.Evidence
	label := egress.Label(ev)
	if ev.Kind == evidence.KindCodeSpan {
		return fmt.Sprintf("%s [code %s]\n```%s\n%s\n```", it.Ref, label, fenceLang(ev.Locator.Path), ev.Quote)
	}
	if d := dateOf(ev.CapturedAt); d != "" && ev.Kind != evidence.KindMetric {
		label += " " + d
	}
	if k := kindLabel(ev.Kind); !strings.HasPrefix(label, k+" ") {
		label = k + " " + label
	}
	return fmt.Sprintf("%s [%s] \"%s\"", it.Ref, label, ev.Quote)
}

func kindLabel(kind string) string {
	switch kind {
	case evidence.KindPRComment:
		return "pr comment"
	case evidence.KindIssueComment:
		return "issue comment"
	case evidence.KindDocSection:
		return "doc"
	case evidence.KindSlackThread:
		return "slack"
	}
	return kind
}

func fenceLang(path string) string {
	i := strings.LastIndexByte(path, '.')
	if i < 0 {
		return ""
	}
	return path[i+1:]
}

func dateOf(at string) string {
	if len(at) >= 10 {
		return at[:10]
	}
	return ""
}

// SearchText is what step 3 searches first for a sentence's literals: the
// quote plus the references the locator itself names (PR number, issue key),
// so "PR #12" is found in evidence of PR 12 even when its text omits the
// number. Literals adds the other fallbacks.
func SearchText(ev evidence.Evidence) string {
	var refs []string
	if n := ev.Locator.PRNumber; n > 0 {
		refs = append(refs, "#"+strconv.Itoa(n))
	}
	if k := ev.Locator.IssueKey; k != "" {
		refs = append(refs, k)
	}
	if len(refs) == 0 {
		return ev.Quote
	}
	return ev.Quote + "\n" + strings.Join(refs, " ")
}
