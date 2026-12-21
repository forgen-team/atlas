package ask

import (
	"context"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/llm"
)

const (
	pickMax       = 10  // start points shown to the model
	pickAsks      = 3   // the most asks; the pick kept is the one most of them give
	pickTokens    = 100 // {"pick": n}
	pickScreens   = 2   // caller files shown per start point
	pickSteps     = 4   // chain labels shown per start point
	pickLineRunes = 80
)

const pickSystem = `You pick where to start reading code to answer a question about a product.
Each candidate is an API with its business feature name, the screens that call it, and the first steps of its call chain.
Pick the one whose chain does what the question asks about: the question's subject and action, not a word it only shares.
A word the question uses as a means ("태블릿으로", "via email") is not the subject.
Answer only JSON: {"pick": <candidate number>}. If none fits better than candidate 1, answer {"pick": 1}.`

// rerankFlow lets the model pick the start point among the traced ones: the
// scores read words, the model reads what the question is about. extra are
// start points found another way (the code nearest the question by meaning,
// meaningStarts): shown after the first, taken only when the model picks
// one. Any failure (no client, no consent, provider off, a bad reply) keeps
// the scored order.
func rerankFlow(ctx context.Context, client *egress.Client, question string, features []flow.Feature, best *traced, others, extra []traced) (*traced, []traced) {
	if client == nil || best == nil || len(others)+len(extra) == 0 {
		return best, others
	}
	list := append([]traced{*best}, others...)
	// the model picks only among the chains ranked like the first: a chain
	// writing the question's subject table, or one of a feature named with
	// the question's word no code says, is not traded for one by its look.
	// The extra ones are shown whatever their kind: no word of the question
	// ranked them, the code its meaning finds did
	shown := []traced{*best}
	at := []int{0} // shown → index in list, -1-j for extra[j]
	for j, t := range extra {
		if len(shown) < pickMax {
			shown = append(shown, t)
			at = append(at, -1-j)
		}
	}
	for i, t := range list[1:] {
		if t.stores == best.stores && t.bare == best.bare && len(shown) < pickMax {
			shown = append(shown, t)
			at = append(at, i+1)
		}
	}
	if len(shown) < 2 {
		return best, others
	}
	// asked up to pickAsks times, the most said answer kept once it has a
	// majority (two of three): the model's answer varies between asks, and a
	// single odd one neither makes nor breaks a pick. Without a majority for
	// another candidate the scored order stays.
	user := pickPrompt(question, features, shown)
	pick := majorityPick(pickAsks, func() int { return askPick(ctx, client, user, len(shown)) })
	if pick < 2 {
		return best, others
	}
	i := at[pick-1]
	if i < 0 {
		picked := extra[-1-i]
		return &picked, list
	}
	picked := list[i]
	rest := append(append([]traced{}, list[:i]...), list[i+1:]...)
	return &picked, rest
}

// majorityPick asks up to n times and returns the answer more than half of
// them give (0 when none does); it stops once one answer has that majority or
// none can reach it.
func majorityPick(n int, ask func() int) int {
	votes := map[int]int{}
	need := n/2 + 1
	for i := range n {
		p := ask()
		votes[p]++
		if votes[p] >= need {
			return p
		}
		left := n - i - 1
		best := 0
		for _, v := range votes {
			best = max(best, v)
		}
		if best+left < need {
			return 0
		}
	}
	return 0
}

// askPick asks the model once; 0 when it fails or answers out of range.
func askPick(ctx context.Context, client *egress.Client, user string, n int) int {
	res, err := client.Complete(ctx, egress.Request{Request: llm.Request{Point: llm.L11, System: pickSystem, User: user, JSON: true, MaxTokens: pickTokens, Timeout: LLMTimeout}})
	if err != nil {
		return 0
	}
	out, err := llm.DecodeJSON[struct {
		Pick int `json:"pick"`
	}](res.Text)
	if err != nil || out.Pick < 1 || out.Pick > n {
		return 0
	}
	return out.Pick
}

// pickPrompt lists the candidates as the model sees them.
func pickPrompt(question string, features []flow.Feature, list []traced) string {
	byRoute := map[string]flow.Feature{}
	for _, f := range features {
		for _, r := range f.Routes {
			if _, ok := byRoute[r.Key]; !ok {
				byRoute[r.Key] = f
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Question: %s\n\nCandidates:\n", question)
	for i, t := range list {
		fmt.Fprintf(&b, "%d. %s\n", i+1, t.path)
		if f, ok := byRoute[t.key]; ok {
			name := f.Name
			if f.AreaName != "" {
				name = f.AreaName + " > " + name
			}
			if f.Line != "" {
				name += " — " + clip(f.Line, pickLineRunes)
			}
			fmt.Fprintf(&b, "   feature: %s\n", name)
		}
		var screens []string
		for _, c := range t.tr.Callers {
			if len(screens) == pickScreens {
				break
			}
			screens = append(screens, c.Label)
		}
		if len(screens) > 0 {
			fmt.Fprintf(&b, "   called from: %s\n", strings.Join(screens, ", "))
		}
		var steps []string
		for _, st := range t.tr.Steps {
			if len(steps) == pickSteps {
				break
			}
			label := st.Label
			if st.Kind == "table" && st.Op != "" {
				label = st.Op + " " + label
			}
			steps = append(steps, label)
		}
		if len(steps) > 0 {
			fmt.Fprintf(&b, "   chain: %s\n", strings.Join(steps, " → "))
		}
	}
	return b.String()
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
