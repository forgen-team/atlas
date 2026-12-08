package narrate

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/verify"
)

// Reasons a journey sentence or branch was dropped (verify log).
const (
	reasonUnknownNode = "unknown_node" // a node id not in the trace, or none
	reasonUnknownCard = "unknown_card" // a card id that was not in the input
	reasonOffChain    = "off_chain"    // a branch location not in the code excerpts
	reasonTooMany     = "too_many"     // past journeyStepMax steps
)

// check keeps the steps whose node ids are all in the trace and whose card
// ids were all in the input, and the branches whose location is a line of an
// excerpt; then it adds one unknown step per call whose API was not found.
func (in *journeyInput) check(out journeyOutput) (journeyResult, []verify.TargetLog) {
	res := journeyResult{Name: clip(verify.CleanText(out.Name), journeyNameRunes), Steps: []JourneyStep{}}
	if in.flow.Start.HumanName != "" {
		res.Name = in.flow.Start.HumanName // people's words win over the model's
	}
	nodes := map[string]bool{}
	for _, s := range in.flow.Trace.Steps {
		nodes[s.ID] = true
	}
	cards := map[string]JourneyCard{}
	for _, c := range in.cards {
		cards[strings.ToUpper(c.ref)] = c.card
		cards[c.card.ID] = c.card
	}
	var stepLog, branchLog []verify.Entry
	for i, st := range out.Steps {
		e := verify.Entry{Index: i, Text: verify.CleanText(st.Text), Refs: append(append([]string{}, st.Nodes...), st.Cards...)}
		step, reason := in.step(e.Text, st.Nodes, st.Cards, nodes, cards)
		if reason == "" && len(res.Steps) >= journeyStepMax {
			reason = reasonTooMany
		}
		if reason != "" {
			e.Status, e.Reason = verify.StatusDropped, reason
			res.Dropped++
			stepLog = append(stepLog, e)
			continue
		}
		e.Status = verify.StatusKept
		res.Kept++
		stepLog = append(stepLog, e)
		for _, br := range st.Branches {
			b, ok := in.branch(br)
			be := verify.Entry{Index: len(res.Steps), Text: br.When + " → " + br.Then, Refs: []string{br.Location}, Status: verify.StatusKept}
			if ok {
				step.Branches = append(step.Branches, b)
			} else {
				be.Status, be.Reason = verify.StatusDropped, reasonOffChain
			}
			branchLog = append(branchLog, be)
		}
		res.Steps = append(res.Steps, step)
	}
	for _, u := range in.flow.Unresolved {
		res.Steps = append(res.Steps, JourneyStep{Text: fmt.Sprintf(in.lang.Pick("The `%s` call is not explained: no matching API was found.", "`%s` 호출은 맞는 API 를 찾지 못해 설명하지 않았어요."), u.Label),
			Nodes: []string{u.Node}, Cards: []JourneyCard{}, Branches: []JourneyBranch{}, Unknown: true})
	}
	res.Steps = append(res.Steps, cutSteps(in.flow.Trace, in.lang)...)
	target := in.flow.Start.ID
	return res, []verify.TargetLog{{Target: target, Field: "steps", Log: nonNilEntries(stepLog)}, {Target: target, Field: "branches", Log: nonNilEntries(branchLog)}}
}

// cutStepMax is how many "followed only this far" steps one journey gets.
const cutStepMax = 3

// cutSteps are the dotted steps for where the trace stopped at the depth
// limit although the chain goes on (Step.Cut).
func cutSteps(tr flow.Trace, l outlang.Lang) []JourneyStep {
	var out []JourneyStep
	for _, s := range tr.Steps {
		if !s.Cut || s.Repeat || len(out) >= cutStepMax {
			continue
		}
		out = append(out, JourneyStep{Text: fmt.Sprintf(l.Pick("Followed only as far as `%s`: the calls after it are past the depth limit and not explained.",
			"`%s` 까지만 따라갔어요. 그 뒤 호출은 깊이 한도 밖이라 설명하지 않았어요."), s.Label),
			Nodes: []string{s.ID}, Cards: []JourneyCard{}, Branches: []JourneyBranch{}, Cut: true})
	}
	return out
}

func nonNilEntries(l []verify.Entry) []verify.Entry {
	if l == nil {
		return []verify.Entry{}
	}
	return l
}

// step validates one sentence's citations; reason is "" when it is kept.
func (in *journeyInput) step(text string, nodeIDs, cardIDs []string, nodes map[string]bool, cards map[string]JourneyCard) (JourneyStep, string) {
	if text == "" {
		return JourneyStep{}, verify.ReasonEmpty
	}
	st := JourneyStep{Text: clip(text, journeyTextRunes), Nodes: []string{}, Cards: []JourneyCard{}, Branches: []JourneyBranch{}}
	for _, n := range nodeIDs {
		n = strings.TrimSpace(n)
		if !nodes[n] {
			return JourneyStep{}, reasonUnknownNode
		}
		st.Nodes = appendNew(st.Nodes, n)
	}
	if len(st.Nodes) == 0 {
		return JourneyStep{}, reasonUnknownNode
	}
	for _, c := range cardIDs {
		card, ok := cards[strings.ToUpper(strings.TrimSpace(c))]
		if !ok {
			card, ok = cards[strings.TrimSpace(c)]
		}
		if !ok {
			return JourneyStep{}, reasonUnknownCard
		}
		if !containsCard(st.Cards, card.ID) {
			st.Cards = append(st.Cards, card)
		}
	}
	return st, ""
}

func containsCard(l []JourneyCard, id string) bool {
	for _, c := range l {
		if c.ID == id {
			return true
		}
	}
	return false
}

// branch keeps a branch whose location ("<source>/<path>:<line>" or
// "<path>:<line>") is a line of an excerpt, written as "<source>/<path>:<line>".
func (in *journeyInput) branch(br JourneyBranch) (JourneyBranch, bool) {
	when, then := clip(verify.CleanText(br.When), 120), clip(verify.CleanText(br.Then), 120)
	loc := strings.TrimSpace(br.Location)
	i := strings.LastIndexByte(loc, ':')
	if when == "" || i < 0 {
		return JourneyBranch{}, false
	}
	line, err := strconv.Atoi(loc[i+1:])
	if err != nil {
		return JourneyBranch{}, false
	}
	p := loc[:i]
	for _, sb := range in.flow.Branches {
		if sb.Location == p+":"+strconv.Itoa(line) || strings.HasSuffix(sb.Location, "/"+p+":"+strconv.Itoa(line)) {
			return JourneyBranch{When: when, Then: then, Location: sb.Location}, true
		}
	}
	for _, e := range in.flow.Excerpts {
		full := e.Source + "/" + e.Path
		if (p == full || p == e.Path) && line >= e.Start && line <= e.End {
			return JourneyBranch{When: when, Then: then, Location: full + ":" + strconv.Itoa(line)}, true
		}
	}
	return JourneyBranch{}, false
}
