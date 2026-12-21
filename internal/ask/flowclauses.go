package ask

import (
	"context"
	"strings"

	"github.com/forgen-team/atlas/internal/flow"
)

// clauseMax caps the further starts a question of several sentences takes.
const clauseMax = 2

// sentences splits a question at its sentence ends (? ! . and line breaks),
// trimmed, empty pieces dropped.
func sentences(q string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(q, func(r rune) bool { return strings.ContainsRune("?!.？！。\n", r) }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// clauseConcepts are the concepts a sentence names itself (its word in the
// sentence), in the question's order; nil when it names no subject — only
// verbs or broad words ("어떤 값들을 넣고 어디에 저장돼").
func clauseConcepts(concepts []Concept, sentence string) []Concept {
	var out []Concept
	subject := false
	for _, c := range concepts {
		if c.Key == "" || !strings.Contains(sentence, c.Key) {
			continue
		}
		out = append(out, c)
		t := flow.SeedTerm{Key: c.Key, Terms: c.Terms}
		subject = subject || !flow.IsActionWord(c.Key) && !broadConcept(t)
	}
	if !subject {
		return nil
	}
	return out
}

// clauseStart: a sentence's own chain is a further start when it is not one
// already shown (the picked chain, the branch, an earlier sentence's) and,
// for a question about doing something, not a GET.
func clauseStart(c *traced, shown map[string]bool, want intent) bool {
	if c == nil || shown[c.key] {
		return false
	}
	method, _, _ := strings.Cut(c.seed.Label, " ")
	return want == intentRead || method != "GET"
}

// clauseStarts are the chains the later steps of a question walking through
// a process name ("…부르면 상태가 어떻게 바뀌어? 수리가 끝나고 수금으로 넘어갈
// 때까지 …?"): each sentence naming a subject of its own picks its chain by
// its own words and verb; those not shown yet join, clauseMax at most.
func (s searcher) clauseStarts(ctx context.Context, features []flow.Feature, hints packHints, shown map[string]bool) ([]*traced, error) {
	list := sentences(s.question)
	if len(list) < 2 {
		return nil, nil
	}
	var out []*traced
	for _, sent := range list {
		if len(out) >= clauseMax {
			break
		}
		cs := clauseConcepts(s.concepts, sent)
		if cs == nil {
			continue
		}
		terms := pinTerms(features, flowTerms(cs))
		named, nameHit, mains := featureSeeds(features, terms, sent)
		bare := bareNamed(features, terms, sent)
		sub := s
		sub.question = sent
		subject, err := sub.subjectWriters(ctx, terms, named, nameHit, mains)
		if err != nil {
			return nil, err
		}
		want := intentOf(sent)
		best, _, err := pickFlow(ctx, s.db, terms, hints, want, named, nameHit, mains, bare, subject)
		if err != nil {
			return nil, err
		}
		if clauseStart(best, shown, want) {
			shown[best.key] = true
			out = append(out, best)
		}
	}
	return out, nil
}
