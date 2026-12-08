package impact

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
}

// SummaryItem is one sentence that passed the citation check.
type SummaryItem struct {
	Text  string   `json:"text"`
	Nodes []string `json:"nodes"`
	Grade string   `json:"grade"`
}

// Removed is a sentence or citation the check dropped, and why.
type Removed struct {
	Text   string `json:"text"`
	Reason string `json:"reason"`
}

// packLimit bounds the nodes sent to L7 (seeds first, then by score).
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
}

// pack builds the cited material: seeds, reached nodes by score, coupled
// files, policies. Statically linked code is code_span evidence (its file and
// lines are re-checked in the snapshot); the rest is metric evidence (inferred).
func pack(g Graph, l outlang.Lang) *l7Pack {
	p := &l7Pack{nodeOf: map[string]string{}}
	for _, n := range g.Seeds {
		p.add(n.ID, nodeEvidence(n, l.Pick("[changed] ", "[변경됨] ")+nodeLabel(n, l), true))
	}
	for _, n := range g.Nodes {
		if p.pack.Len() >= packLimit {
			break
		}
		v := n.Via
		q := fmt.Sprintf(l.Pick("[depth %d · %s · %s · depends on %s] %s", "[깊이 %d · %s · %s · %s 에 의존] %s"), n.Depth, v.Kind, v.Certainty, v.From, nodeLabel(n, l))
		if v.Detail != "" {
			q += " (" + v.Detail + ")"
		}
		p.add(n.ID, nodeEvidence(n, q, v.Certainty == "static" || v.Certainty == "scip"))
	}
	for i, c := range g.Coupled {
		if i >= 10 {
			break
		}
		q := fmt.Sprintf(l.Pick("[history · changed with %s %d times] %s/%s", "[history · %s 와 함께 %d번 바뀜] %s/%s"), c.With, c.Support, c.Source, c.Path)
		p.add(fmt.Sprintf("C%d", i+1), evidence.Evidence{Kind: evidence.KindMetric, Quote: q, Locator: evidence.Locator{Repo: c.Source, Path: c.Path}})
	}
	for i, pol := range g.Policies {
		q := fmt.Sprintf(l.Pick("[policy card · linked to %s] %s", "[정책 카드 · %s 에 연결] %s"), pol.Node, pol.Title)
		p.add(fmt.Sprintf("P%d", i+1), evidence.Evidence{ID: pol.CardID, Kind: evidence.KindMetric, Quote: q})
	}
	return p
}

func (p *l7Pack) add(node string, ev evidence.Evidence) {
	p.nodeOf[p.pack.Add(ev)] = node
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
		return Summary{Status: SummaryFailed, Message: err.Error(), Items: []SummaryItem{}, Removed: []Removed{}}
	}
	p := pack(g, lang)
	nodeIDs := make([]string, 0, p.pack.Len())
	for _, it := range p.pack.Items() {
		nodeIDs = append(nodeIDs, p.nodeOf[it.Ref])
	}
	req := llm.Request{Point: llm.L7, System: lang.Fill(l7System), User: p.pack.Format(), JSON: true, MaxTokens: 2000}
	res, err := client.Complete(ctx, egress.Request{Request: req, EvidenceIDs: nodeIDs})
	if err != nil {
		return failedSummary(err, res.Call.ID)
	}
	out, err := llm.DecodeJSON[struct {
		Summary []verify.Sentence `json:"summary"`
	}](res.Text)
	if err != nil {
		return Summary{Status: SummaryFailed, Message: i18n.T("srv.impact.summary.decode", err.Error()), CallID: res.Call.ID, Items: []SummaryItem{}, Removed: []Removed{}}
	}
	checked, err := verify.Check(ctx, db, &p.pack, out.Summary, verify.Options{})
	if err != nil {
		return Summary{Status: SummaryFailed, Message: i18n.T("srv.impact.summary.verify", err.Error()), CallID: res.Call.ID, Items: []SummaryItem{}, Removed: []Removed{}}
	}
	s := Summary{Status: SummaryOK, CallID: res.Call.ID, Model: res.Call.Model, Items: []SummaryItem{}, Removed: removals(checked.Log)}
	for _, k := range checked.Kept {
		it := SummaryItem{Text: k.Text, Grade: k.Grade}
		for _, ref := range k.Refs {
			it.Nodes = append(it.Nodes, p.nodeOf[ref])
		}
		s.Items = append(s.Items, it)
	}
	if err := verify.Record(context.WithoutCancel(ctx), db, res.Call.ID, []verify.TargetLog{{Target: "impact", Field: "summary", Log: checked.Log}}); err != nil {
		s.Message = i18n.T("srv.impact.summary.record", err.Error())
	}
	return s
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
		s.Status, s.Message = SummaryBudget, err.Error()
	case errors.Is(err, llm.ErrUnavailable):
		s.Status, s.Message = SummaryUnavailable, err.Error()
	default:
		s.Status, s.Message = SummaryFailed, err.Error()
	}
	return s
}
