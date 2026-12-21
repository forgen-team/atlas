package ask

import (
	"strings"
	"unicode/utf8"
)

// stepNameMax bounds a flow-step business name: a few words, never a sentence.
const stepNameMax = 24

// stepNames keeps the model's names of call-chain steps: only evidence ids
// that are a step of the pack's chain, and only short labels (no path or code
// name, which the contract forbids). nil when nothing is left.
func stepNames(names map[string]string, pack Pack) map[string]string {
	if len(names) == 0 || pack.Flow == nil {
		return nil
	}
	steps := map[string]bool{}
	for _, s := range pack.Flow.Steps {
		if s.Ref != "" {
			steps[s.Ref] = true
		}
	}
	for _, s := range pack.Flow.Screens {
		if s.Ref != "" {
			steps[s.Ref] = true // the other screens sending the request are named like the first one
		}
	}
	out := map[string]string{}
	for ref, name := range names {
		name = strings.TrimSpace(name)
		if !steps[ref] || name == "" || utf8.RuneCountInString(name) > stepNameMax || strings.ContainsAny(name, "/`#()") {
			continue
		}
		out[ref] = name
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
