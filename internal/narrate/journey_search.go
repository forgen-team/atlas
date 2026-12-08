package narrate

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/flow"
)

// reportTextRunes caps what a person writes about a wrong narration.
const reportTextRunes = 500

// ReportJourney files "this narration is wrong" as a question card for
// 지식 › 물어볼 것: 「결제 › 결제하기」 2단계 설명이 틀려요: <text> (step 0 = the
// whole narration). It returns the question card id.
func ReportJourney(ctx context.Context, db *sql.DB, workspaceID, journeyID string, step int, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > reportTextRunes || step < 0 {
		return "", fmt.Errorf("%w: text is required (at most %d characters) and step is 0 or a step number", ErrInvalid, reportTextRunes)
	}
	starts, err := flow.Journeys(ctx, db, flow.JourneyFilter{})
	if err != nil {
		return "", err
	}
	i := flow.FindJourney(starts, journeyID)
	if i < 0 {
		return "", fmt.Errorf("journey %s: %w", journeyID, flow.ErrNotFound)
	}
	row, err := loadJourneyRow(ctx, db, starts[i].ID)
	if err != nil {
		return "", err
	}
	if step > 0 && (row == nil || step > len(row.Result.Steps)) {
		return "", fmt.Errorf("%w: step %d is not in the narration", ErrInvalid, step)
	}
	s := summarize(starts[i], row)
	where := "설명이"
	if step > 0 {
		where = fmt.Sprintf("%d단계 설명이", step)
	}
	question := fmt.Sprintf("「%s」 %s 틀려요: %s", s.title(), where, text)
	why := fmt.Sprintf("사용자 여정 설명을 읽은 사람이 틀렸다고 알렸어요 (화면 %s · %s).", s.Screen.File, s.Function)
	q, err := cards.ToQuestion(ctx, db, workspaceID, "human", question, why)
	if err != nil {
		return "", err
	}
	return q.ID, nil
}

// JourneyMatch is where a search hit a journey.
type JourneyMatch struct {
	Kind  string  `json:"kind"` // name | step | code
	Step  *int    `json:"step"` // 1-based, null when not on a step
	Text  string  `json:"text"`
	Stage *string `json:"stage"` // code: 화면 · API · 서비스 · 호출 · DB 표
	Node  *string `json:"node"`  // trace step id to open
}

// JourneyHit is one journey search result.
type JourneyHit struct {
	Journey JourneySummary `json:"journey"`
	Match   JourneyMatch   `json:"match"`
}

// journeyDoc is one journey with what search looks at.
type journeyDoc struct {
	sum   JourneySummary
	trace flow.Trace
	steps []JourneyStep // nil = no narration
}

func journeyDocs(ctx context.Context, db *sql.DB) ([]journeyDoc, error) {
	starts, traces, err := flow.JourneyTraces(ctx, db)
	if err != nil {
		return nil, err
	}
	rows, err := loadJourneyRows(ctx, db, "")
	if err != nil {
		return nil, err
	}
	out := make([]journeyDoc, len(starts))
	for i, j := range starts {
		out[i] = journeyDoc{sum: summarize(j, rows[j.ID]), trace: traces[i]}
		if r := rows[j.ID]; r != nil {
			out[i].steps = r.Result.Steps
		}
	}
	slices.SortStableFunc(out, func(a, b journeyDoc) int { return compareSummaries(a.sum, b.sum) })
	return out, nil
}

// SearchJourneys finds journeys whose name, step sentence or code name
// (label or path of a trace step) contains q, case-insensitive; one hit per
// journey at the first place it matches in that order.
func SearchJourneys(ctx context.Context, db *sql.DB, q string) ([]JourneyHit, error) {
	q = strings.ToLower(strings.TrimSpace(q))
	out := []JourneyHit{}
	if q == "" {
		return out, nil
	}
	docs, err := journeyDocs(ctx, db)
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		if m, ok := d.match(q); ok {
			out = append(out, JourneyHit{Journey: d.sum, Match: m})
		}
	}
	return out, nil
}

func has(s, q string) bool { return strings.Contains(strings.ToLower(s), q) }

func (d journeyDoc) match(q string) (JourneyMatch, bool) {
	if has(d.sum.Name, q) {
		return JourneyMatch{Kind: "name", Text: d.sum.Name}, true
	}
	for i, st := range d.steps {
		if !st.Unknown && has(st.Text, q) {
			n := i + 1
			m := JourneyMatch{Kind: "step", Step: &n, Text: st.Text}
			if len(st.Nodes) > 0 {
				m.Node = &st.Nodes[0]
			}
			return m, true
		}
	}
	stages := flow.Stages(d.trace)
	for _, s := range d.trace.Steps {
		if !has(s.Label, q) && !has(s.Sub, q) {
			continue
		}
		node, stage := s.ID, stages[s.ID]
		m := JourneyMatch{Kind: "code", Text: s.Label, Stage: &stage, Node: &node}
		if n := d.stepOf(s.ID); n > 0 {
			m.Step = &n
		}
		return m, true
	}
	return JourneyMatch{}, false
}

// stepOf is the 1-based narration step holding a trace node or its nearest
// ancestor, 0 when none.
func (d journeyDoc) stepOf(node string) int {
	parent := map[string]string{}
	for _, s := range d.trace.Steps {
		parent[s.ID] = s.Parent
	}
	for n := node; n != ""; n = parent[n] {
		for i, st := range d.steps {
			if slices.Contains(st.Nodes, n) {
				return i + 1
			}
		}
	}
	return 0
}

// SearchRelation finds the relation view ids (flow/erd rows and table
// boxes) of a scope whose code names contain q, plus the screens, APIs and
// tables of the journey steps whose business words contain q (a name match
// counts the whole chain of the journey).
func SearchRelation(ctx context.Context, db *sql.DB, scope, q string) ([]string, error) {
	lq := strings.ToLower(strings.TrimSpace(q))
	var extra []string
	if lq != "" {
		docs, err := journeyDocs(ctx, db)
		if err != nil {
			return nil, err
		}
		for _, d := range docs {
			extra = append(extra, d.relationRefs(lq)...)
		}
	}
	out, err := flow.SearchRelation(ctx, db, scope, q, extra)
	if out == nil && err == nil {
		out = []string{}
	}
	return out, err
}

// relationRefs are the trace refs (the relation view's ids) under the
// narrated steps whose words match q.
func (d journeyDoc) relationRefs(q string) []string {
	if d.steps == nil {
		return nil
	}
	all := d.sum.Named && has(d.sum.Name, q)
	nodes := map[string]bool{}
	for _, st := range d.steps {
		if st.Unknown || (!all && !has(st.Text, q)) {
			continue
		}
		for _, n := range st.Nodes {
			nodes[n] = true
		}
	}
	var out []string
	for _, s := range d.trace.Steps {
		if all || nodes[s.ID] || (nodes[s.Parent] && s.Kind == "route") { // an http node stands for the API it reaches
			out = append(out, s.Ref)
		}
	}
	return out
}
