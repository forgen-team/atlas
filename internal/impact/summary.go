package impact

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"path"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/verify"
)

// Summary states.
const (
	SummaryOK          = "ok"
	SummaryDisabled    = "disabled"         // provider none or L7 off
	SummaryNoConsent   = "consent_required" // no consent before the first outbound call
	SummaryBudget      = "budget"
	SummaryUnavailable = "unavailable"
	SummaryFailed      = "error"
)

// Summary is the verified L7 "where can this break" text (impact_runs.summary_json).
type Summary struct {
	Status  string        `json:"status"`
	Message string        `json:"message,omitempty"`
	Items   []SummaryItem `json:"items"`
	Removed []Removed     `json:"removed"`
	CallID  string        `json:"callId,omitempty"`
	Model   string        `json:"model,omitempty"`
	// Labels name the cited nodes in plain words (Answer only): node id →
	// "source/path#name", a test, an owner, a policy title.
	Labels map[string]string `json:"labels,omitempty"`
	// Spans are the lines of the cited code nodes the model read (Answer only).
	Spans map[string]Span `json:"-"`
}

// SummaryItem is one sentence that passed the citation check. Section is
// set on an answer to a question (Answer): impact | risk | test | people.
type SummaryItem struct {
	Text    string   `json:"text"`
	Nodes   []string `json:"nodes"`
	Grade   string   `json:"grade"`
	Section string   `json:"section,omitempty"`
	// Area is the model's short business name for the place the sentence is
	// about ("order screen"). A label for the answer map, not a checked claim.
	Area string `json:"area,omitempty"`
	// Headline is the model's short version of Text for a card line (not
	// checked: the citation check is on Text, shown when the line opens).
	Headline string `json:"headline,omitempty"`
	// Change says what the place does now, after the change, and what to do.
	Change *Change `json:"change,omitempty"`
}

// Removed is a sentence or citation the check dropped, and why.
type Removed struct {
	Text   string `json:"text"`
	Reason string `json:"reason"`
}

// packLimit bounds the seeds and reached nodes sent to L7 (packNodes picks
// which); screen parts and shared uses come on top, with their own caps.
const packLimit = 60

// l7System is the §6.3 contract for this point; the output schema follows
// it. {language} is the output-language directive.
const l7System = `Speak only from the given evidence (E1..En: nodes of the impact graph, files changed together, policy cards). Question: where can this change break things?
- Each sentence states one fact and lists at least one evidence id that supports it.
- Do not invent numbers, identifiers, paths or names that are not in the evidence. Write identifiers in backticks exactly as in the evidence.
- Do not restate the link certainty (static, string_match, name_only, history) as something else. Say that an inferred link is inferred.
- Do not assign grades (the system computes them). At most 8 sentences.
{language}
Output JSON: {"summary":[{"text":"…","evidenceIds":["E1"]}]}`

// l7Pack is the evidence pack of a graph and which node each reference stands for.
type l7Pack struct {
	pack   verify.Pack
	nodeOf map[string]string // "E3" → node id ("s12", "f40"), coupled "C1", policy "P1"
	asked  string            // the question, whose words a sentence may quote (verify.Options.Asked)
}

// pack builds the cited material: seeds, reached nodes (packNodes), the parts
// of reached screens, shared code the change calls, coupled files, policies.
// Statically linked code is code_span evidence (its file and lines are
// re-checked in the snapshot); the rest is metric evidence (inferred).
func pack(g Graph, l outlang.Lang) *l7Pack {
	p := &l7Pack{nodeOf: map[string]string{}}
	names := nodeNames(g)
	for _, n := range g.Seeds {
		p.add(n.ID, nodeEvidence(n, l.Pick("[changed] ", "[변경됨] ")+nodeLabel(n, l), true))
	}
	for _, n := range packNodes(g, packLimit-len(g.Seeds)) {
		v := n.Via
		q := fmt.Sprintf(l.Pick("[depth %d · %s · %s · depends on %s] %s", "[깊이 %d · %s · %s · %s 에 의존] %s"), n.Depth, v.Kind, v.Certainty, names.of(v.From), nodeLabel(n, l))
		if v.Detail != "" {
			q += " (" + v.Detail + ")"
		}
		p.add(n.ID, nodeEvidence(n, q, v.Certainty == "static" || v.Certainty == "scip"))
	}
	for _, n := range g.Parts {
		q := fmt.Sprintf(l.Pick("[screen part · rendered by %s] %s", "[화면 구성 요소 · %s 가 그림] %s"), names.of(n.Via.From), nodeLabel(n, l))
		p.add(n.ID, nodeEvidence(n, q, true))
	}
	for _, s := range g.SharedUses {
		u := s.Node
		q := fmt.Sprintf(l.Pick("[the changed code calls it · %d other places call it too, %d of them in this result] %s", "[변경 코드가 부름 · 다른 %d곳도 부름, 그중 %d곳은 이 결과 안] %s"), s.Callers, s.Reached, nodeLabel(u, l))
		p.add(u.ID, nodeEvidence(u, q, u.Via.Certainty == "static" || u.Via.Certainty == "scip"))
		for _, m := range s.Examples {
			if p.has(m.ID) {
				continue
			}
			p.add(m.ID, nodeEvidence(m, fmt.Sprintf(l.Pick("[also calls %s] %s", "[%s 를 함께 부름] %s"), names.of(u.ID), nodeLabel(m, l)), true))
		}
	}
	for i, c := range g.Coupled {
		if i >= 10 {
			break
		}
		q := fmt.Sprintf(l.Pick("[history · changed with %s %d times] %s/%s", "[history · %s 와 함께 %d번 바뀜] %s/%s"), c.With, c.Support, c.Source, c.Path)
		p.add(fmt.Sprintf("C%d", i+1), evidence.Evidence{Kind: evidence.KindMetric, Quote: q, Locator: evidence.Locator{Repo: c.Source, Path: c.Path}})
	}
	for i, pol := range g.Policies {
		q := fmt.Sprintf(l.Pick("[policy card · linked to %s] %s", "[정책 카드 · %s 에 연결] %s"), names.of(pol.Node), pol.Title)
		p.add(fmt.Sprintf("P%d", i+1), evidence.Evidence{ID: pol.CardID, Kind: evidence.KindMetric, Quote: q})
	}
	return p
}

// idNames maps a graph's node ids ("s12", "f40") to their code names, so the
// model never sees an internal id it could repeat to a person.
type idNames map[string]string

func nodeNames(g Graph) idNames {
	out := idNames{}
	for _, list := range [][]Node{g.Seeds, g.Nodes, g.More, g.Uses, g.Related, g.Tests.Files, g.Parts, sideNodes(g)} {
		for _, n := range list {
			out[n.ID] = n.Source + "/" + nodeName(n)
		}
	}
	return out
}

// sideNodes are the shared uses' callers and the fork nodes (around.go).
func sideNodes(g Graph) []Node {
	var out []Node
	for _, s := range g.SharedUses {
		out = append(append(out, s.Node), s.Examples...)
	}
	for _, f := range g.Forks {
		out = append(out, f.Nodes...)
	}
	return out
}

// packNodes picks at most limit reached nodes for L7 so that every part of
// the result speaks, not only the first in depth order: nodes are grouped by
// layer (source, component — else folder — and how they were reached: code,
// a table read, a shared table), and the groups take turns, each giving its
// best node first (depth, then the file's rank, then score). A file node
// whose symbols are in the result is left to them. Picked nodes keep the
// result order.
func packNodes(g Graph, limit int) []Node {
	if limit <= 0 {
		return nil
	}
	rank := map[string]float64{}
	for _, r := range g.Ranked {
		rank[r.SourceID+":"+r.Path] = r.Score
	}
	hasSymbols := map[int64]bool{}
	for _, n := range g.Nodes {
		if n.SymbolID != 0 {
			hasSymbols[n.FileID] = true
		}
	}
	type item struct {
		i int
		n Node
	}
	byID := make(map[string]Node, len(g.Nodes))
	for _, n := range g.Nodes {
		byID[n.ID] = n
	}
	groups := map[string][]item{}
	var order []string
	for i, n := range g.Nodes {
		if n.Via == nil || n.SymbolID == 0 && hasSymbols[n.FileID] {
			continue
		}
		k := packLayer(n, byID)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], item{i, n})
	}
	for _, k := range order {
		list := groups[k]
		sort.SliceStable(list, func(a, b int) bool {
			x, y := list[a].n, list[b].n
			if x.Depth != y.Depth {
				return x.Depth < y.Depth
			}
			if rx, ry := rank[x.SourceID+":"+x.Path], rank[y.SourceID+":"+y.Path]; rx != ry {
				return rx > ry
			}
			if x.Score != y.Score {
				return x.Score > y.Score
			}
			return list[a].i < list[b].i
		})
	}
	var picked []item
	for round := 0; len(picked) < limit; round++ {
		took := false
		for _, k := range order {
			if list := groups[k]; round < len(list) && len(picked) < limit {
				picked, took = append(picked, list[round]), true
			}
		}
		if !took {
			break
		}
	}
	sort.Slice(picked, func(a, b int) bool { return picked[a].i < picked[b].i })
	out := make([]Node, len(picked))
	for i, it := range picked {
		out[i] = it.n
	}
	return out
}

// packLayer is the group of a reached node in packNodes: its source, its
// component (else folder), and how its chain began — the first hop from the
// changed code (code, a table read, a shared table), so a caller of a
// shared-table user is not grouped with a caller of a table reader.
func packLayer(n Node, byID map[string]Node) string {
	area := n.Component
	if area == "" {
		area = path.Dir(n.Path)
	}
	first := n
	for i := 0; i < MaxDepth && first.Depth > 1; i++ {
		up, ok := byID[first.Via.From]
		if !ok || up.Via == nil {
			break
		}
		first = up
	}
	how := "code"
	switch first.Via.Kind {
	case "db", "db_shared":
		how = first.Via.Kind
	}
	return n.SourceID + "|" + area + "|" + how
}

// of is the name of node id (the id itself when the graph does not hold it).
func (m idNames) of(id string) string {
	if name, ok := m[id]; ok {
		return name
	}
	return id
}

func (p *l7Pack) add(node string, ev evidence.Evidence) {
	p.nodeOf[p.pack.Add(ev)] = node
}

// has says node is already cited by some reference of the pack.
func (p *l7Pack) has(node string) bool {
	for _, n := range p.nodeOf {
		if n == node {
			return true
		}
	}
	return false
}

// nodeEvidence is a node as evidence: static links point at the node's
// lines in its snapshot (a file node at its first line).
func nodeEvidence(n Node, quote string, static bool) evidence.Evidence {
	ev := evidence.Evidence{ID: n.ID, Kind: evidence.KindMetric, Quote: quote, Locator: evidence.Locator{Repo: n.Source, Path: n.Path, Symbol: n.Symbol}}
	if static {
		start, end := max(n.Line, 1), max(n.EndLine, n.Line, 1)
		ev.Kind, ev.State = evidence.KindCodeSpan, evidence.StateLive
		ev.Locator.SnapshotID, ev.Locator.StartLine, ev.Locator.EndLine = n.SnapshotID, start, end
	}
	return ev
}

func nodeLabel(n Node, l outlang.Lang) string {
	s := n.Source + "/" + n.Path
	if n.Symbol != "" {
		s = n.Source + "/" + n.Symbol
	}
	if n.Component != "" {
		s += l.Pick(" [component ", " [컴포넌트 ") + n.Component + "]"
	}
	return s
}

// Summarize asks L7 for the summary and keeps only the sentences that pass
// the shared citation check (internal/verify). It never fails the run: a
// disabled or failing provider is a status.
func Summarize(ctx context.Context, db *sql.DB, client *egress.Client, g Graph) Summary {
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		log.Printf("impact: summary language: %v", err)
		return Summary{Status: SummaryFailed, Message: llm.FailMessage(err), Items: []SummaryItem{}, Removed: []Removed{}}
	}
	return complete(ctx, db, client, pack(g, lang), lang.Fill(l7System), "", "summary")
}

// l7MaxTokens caps an L7 answer: two dozen sentences over eight layers.
const l7MaxTokens = 6000

// complete sends the pack (and extra user text before it) to L7, decodes
// {key: [{text, evidenceIds, section?}]} and keeps what the citation check passes.
func complete(ctx context.Context, db *sql.DB, client *egress.Client, p *l7Pack, system, before, key string) Summary {
	nodeIDs := make([]string, 0, p.pack.Len())
	for _, it := range p.pack.Items() {
		nodeIDs = append(nodeIDs, p.nodeOf[it.Ref])
	}
	req := llm.Request{Point: llm.L7, System: system, User: before + p.pack.Format(), JSON: true, MaxTokens: l7MaxTokens}
	res, err := client.Complete(ctx, egress.Request{Request: req, EvidenceIDs: nodeIDs})
	if err != nil {
		return failedSummary(err, res.Call.ID)
	}
	out, err := llm.DecodeJSON[map[string][]sectionSentence](res.Text)
	if err != nil {
		return Summary{Status: SummaryFailed, Message: i18n.T("srv.impact.summary.decode", err.Error()), CallID: res.Call.ID, Items: []SummaryItem{}, Removed: []Removed{}}
	}
	sentences := make([]verify.Sentence, 0, len(out[key]))
	sectionOf := map[string]string{}
	areaOf := map[string]string{}
	headOf := map[string]string{}
	changeOf := map[string]Change{}
	for _, x := range out[key] {
		sentences = append(sentences, verify.Sentence{Text: x.Text, EvidenceIDs: x.EvidenceIDs, Quote: x.Quote})
		sectionOf[x.Text] = x.Section
		areaOf[x.Text] = areaLabel(x.Area)
		headOf[x.Text] = headlineLabel(x.Headline)
		changeOf[x.Text] = x.Change
	}
	checked, err := verify.Check(ctx, db, &p.pack, sentences, verify.Options{Asked: p.asked})
	if err != nil {
		return Summary{Status: SummaryFailed, Message: i18n.T("srv.impact.summary.verify", err.Error()), CallID: res.Call.ID, Items: []SummaryItem{}, Removed: []Removed{}}
	}
	s := Summary{Status: SummaryOK, CallID: res.Call.ID, Model: res.Call.Model, Items: []SummaryItem{}, Removed: removals(checked.Log)}
	for _, k := range checked.Kept {
		it := SummaryItem{Text: k.Text, Grade: k.Grade, Section: sectionOf[k.Text], Area: areaOf[k.Text], Headline: headOf[k.Text]}
		if it.Change, err = checkChange(ctx, db, p, changeOf[k.Text], k.Refs); err != nil {
			return Summary{Status: SummaryFailed, Message: i18n.T("srv.impact.summary.verify", err.Error()), CallID: res.Call.ID, Items: []SummaryItem{}, Removed: []Removed{}}
		}
		for _, ref := range k.Refs {
			it.Nodes = append(it.Nodes, p.nodeOf[ref])
		}
		s.Items = append(s.Items, it)
	}
	if err := verify.Record(context.WithoutCancel(ctx), db, res.Call.ID, []verify.TargetLog{{Target: "impact", Field: key, Log: checked.Log}}); err != nil {
		s.Message = i18n.T("srv.impact.summary.record", err.Error())
	}
	return s
}

// sectionSentence is a model sentence with the answer section it belongs to.
type sectionSentence struct {
	Section     string   `json:"section,omitempty"`
	Area        string   `json:"area,omitempty"`
	Headline    string   `json:"headline,omitempty"`
	Text        string   `json:"text"`
	EvidenceIDs []string `json:"evidenceIds"`
	Quote       string   `json:"quote,omitempty"`
	Change
}

// removals turns the check log into what the screen shows: dropped
// sentences and the citations taken off kept ones.
func removals(log []verify.Entry) []Removed {
	out := []Removed{}
	for _, e := range log {
		for _, r := range e.Removed {
			out = append(out, Removed{Text: e.Text, Reason: r.Reason + " " + r.Ref})
		}
		if e.Status == verify.StatusKept {
			continue
		}
		reason := e.Reason
		if len(e.Missing) > 0 {
			reason += ": " + strings.Join(e.Missing, ", ")
		}
		out = append(out, Removed{Text: e.Text, Reason: reason})
	}
	return out
}

func failedSummary(err error, callID string) Summary {
	s := Summary{CallID: callID, Items: []SummaryItem{}, Removed: []Removed{}}
	switch {
	case errors.Is(err, llm.ErrDisabled):
		s.Status, s.Message = SummaryDisabled, i18n.T("srv.impact.summary.disabled")
	case errors.Is(err, egress.ErrConsentRequired):
		s.Status, s.Message = SummaryNoConsent, i18n.T("srv.impact.summary.no_consent")
	case errors.Is(err, llm.ErrBudget):
		s.Status, s.Message = SummaryBudget, llm.FailMessage(err)
	case errors.Is(err, llm.ErrUnavailable):
		s.Status, s.Message = SummaryUnavailable, llm.FailMessage(err)
	default: // a busy provider (429) too: the screen offers to try again
		s.Status, s.Message = SummaryFailed, llm.FailMessage(err)
	}
	if s.Status != SummaryDisabled && s.Status != SummaryNoConsent {
		// The raw error (provider text, HTTP codes) goes to the log, not the screen.
		log.Printf("impact: model call %s: %v", callID, err)
	}
	return s
}
