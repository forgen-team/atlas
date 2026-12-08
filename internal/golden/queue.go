package golden

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/ask"
	"github.com/forgen-team/atlas/internal/eval"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/impact"
	"github.com/forgen-team/atlas/internal/policy"
)

// Params choose the queue: how many samples of each kind and the seed.
// The same database and params give the same queue in the same order.
type Params struct {
	Seed   string `json:"seed"`
	Policy int    `json:"policy"`
	Impact int    `json:"impact"`
	Answer int    `json:"answer"`
}

// Defaults [추정 — 첫 판정 뒤 조정].
const (
	DefaultSeed   = "atlas-golden-v1"
	DefaultPolicy = 20
	DefaultImpact = 20
	DefaultAnswer = 20
	// MaxPerKind bounds one kind of the queue.
	MaxPerKind = 200
	// PolicyPool: the best live candidates the policy sample is drawn from
	// (the audit's policy check reads the same top 50).
	PolicyPool = 50
	// ImpactRuns / ImpactTop: the newest finished impact runs (one per set
	// of changed files) and the ranked files of each the sample is drawn from.
	ImpactRuns = 50
	ImpactTop  = 10
	// answerClaims bounds the answer sentences shown on a card.
	answerClaims = 8
	// policySignals bounds the signals shown on a card.
	policySignals = 4
)

// WithDefaults fills zero fields and bounds the rest.
func (p Params) WithDefaults() Params {
	if strings.TrimSpace(p.Seed) == "" {
		p.Seed = DefaultSeed
	}
	fix := func(v *int, d int) {
		if *v <= 0 {
			*v = d
		}
		*v = min(*v, MaxPerKind)
	}
	fix(&p.Policy, DefaultPolicy)
	fix(&p.Impact, DefaultImpact)
	fix(&p.Answer, DefaultAnswer)
	return p
}

// Line is one row of a card: a label, a short text and where it is.
type Line struct {
	Label string `json:"label"`
	Text  string `json:"text,omitempty"`
	Where string `json:"where,omitempty"`
}

// Item is one sample of the queue with the judgment it has (nil = not yet).
// Title and Lines are shown on the local screen only (they may quote code);
// Ref is what is stored and exported.
type Item struct {
	Kind     string    `json:"kind"`
	Key      string    `json:"key"`
	Ref      Ref       `json:"ref"`
	Title    string    `json:"title"`
	Lines    []Line    `json:"lines"`
	Judgment *Judgment `json:"judgment"`
}

// KindProgress is how far one kind of the queue is judged.
type KindProgress struct {
	Kind    string `json:"kind"`
	Label   string `json:"label"`
	Sampled int    `json:"sampled"`
	Judged  int    `json:"judged"`
	// Empty says why there is nothing to sample ("" when there is).
	Empty string `json:"empty,omitempty"`
}

// Queue is the drawn sample, kind by kind, and its progress.
type Queue struct {
	Params   Params         `json:"params"`
	Items    []Item         `json:"items"`
	Progress []KindProgress `json:"progress"`
	Summary  Summary        `json:"summary"`
}

// Draw samples the queue and attaches the stored judgments.
func Draw(ctx context.Context, db *sql.DB, workspaceID string, p Params) (Queue, error) {
	p = p.WithDefaults()
	q := Queue{Params: p, Items: []Item{}}
	type drawer struct {
		kind string
		n    int
		fn   func(context.Context, *sql.DB, string, int, string) ([]Item, string, error)
	}
	for _, d := range []drawer{{KindPolicy, p.Policy, drawPolicy}, {KindImpact, p.Impact, drawImpact}, {KindAnswer, p.Answer, drawAnswers}} {
		items, empty, err := d.fn(ctx, db, workspaceID, d.n, p.Seed)
		if err != nil {
			return q, err
		}
		prog := KindProgress{Kind: d.kind, Label: KindLabel(d.kind), Sampled: len(items), Empty: empty}
		for i := range items {
			j, found, err := get(ctx, db, workspaceID, items[i].Kind, items[i].Key)
			if err != nil {
				return q, err
			}
			if found {
				items[i].Judgment = &j
				prog.Judged++
			}
		}
		q.Items = append(q.Items, items...)
		q.Progress = append(q.Progress, prog)
	}
	all, err := List(ctx, db, workspaceID)
	if err != nil {
		return q, err
	}
	q.Summary = summarize(all)
	return q, nil
}

// pick returns n of keys chosen by a seeded hash (the same as the audit's
// sample): the same seed and keys give the same sample in the same order.
func pick(keys []string, n int, seed string) []string {
	type kh struct {
		k string
		h uint64
	}
	hs := make([]kh, len(keys))
	for i, k := range keys {
		f := fnv.New64a()
		f.Write([]byte(seed + "\x00" + k))
		hs[i] = kh{k, f.Sum64()}
	}
	sort.Slice(hs, func(i, j int) bool {
		if hs[i].h != hs[j].h {
			return hs[i].h < hs[j].h
		}
		return hs[i].k < hs[j].k
	})
	out := make([]string, 0, min(n, len(hs)))
	for i := 0; i < len(hs) && i < n; i++ {
		out = append(out, hs[i].k)
	}
	return out
}

// --- policy candidates ---

var signalLabels = map[string]string{
	policy.SigConstant: "srv.golden.sig.constant", policy.SigCondition: "srv.golden.sig.condition", policy.SigSchema: "srv.golden.sig.schema", policy.SigTransition: "srv.golden.sig.transition",
	policy.SigMessage: "srv.golden.sig.message", policy.SigPermission: "srv.golden.sig.permission", policy.SigTest: "srv.golden.sig.test", policy.SigDateTime: "srv.golden.sig.datetime",
}

func drawPolicy(ctx context.Context, db *sql.DB, workspaceID string, n int, seed string) ([]Item, string, error) {
	cands, err := policy.List(ctx, db, workspaceID, policy.Filter{Kind: policy.KindPolicy, Limit: PolicyPool})
	if err != nil {
		return nil, "", err
	}
	if len(cands) == 0 {
		return nil, i18n.T("srv.golden.empty.policy"), nil
	}
	byKey := map[string]policy.Candidate{}
	keys := make([]string, 0, len(cands))
	for _, c := range cands {
		byKey[c.Key] = c
		keys = append(keys, c.Key)
	}
	var out []Item
	for _, k := range pick(keys, n, seed) {
		out = append(out, policyItem(byKey[k]))
	}
	return out, "", nil
}

func policyItem(c policy.Candidate) Item {
	ref := Ref{CandID: c.ID, Source: c.Source, Path: c.Path, Symbol: c.Symbol}
	var lines []Line
	for _, s := range c.Signals {
		if ref.Line == 0 && s.Path == c.Path {
			ref.Line = s.Start
		}
		if len(lines) >= policySignals {
			continue
		}
		text := s.Text
		if s.Message != "" && !strings.Contains(text, s.Message) {
			text += " — " + s.Message
		}
		label := s.Kind
		if key := signalLabels[s.Kind]; key != "" {
			label = i18n.T(key)
		}
		lines = append(lines, Line{Label: label, Text: clip(text, 300), Where: where(s.Source, s.Path, s.Start)})
	}
	if extra := len(c.Signals) - len(lines); extra > 0 {
		lines = append(lines, Line{Label: i18n.T("srv.golden.line.other"), Text: i18n.T("srv.golden.line.more_signals", extra)})
	}
	if n := len(c.Docs.Matches); n > 0 {
		lines = append(lines, Line{Label: i18n.T("srv.golden.line.docs"), Text: i18n.T("srv.golden.line.docs_n", n)})
	}
	return Item{Kind: KindPolicy, Key: c.Key, Ref: ref, Title: c.Title, Lines: lines}
}

// --- impact result files ---

var reasonLabels = map[string]string{"node": "srv.golden.reason.node", "use": "srv.golden.reason.use", "coupled": "srv.golden.reason.coupled"}

func reasonLabel(r string) string {
	if key, ok := reasonLabels[r]; ok {
		return i18n.T(key)
	}
	if strings.HasPrefix(r, "related:") {
		return i18n.T("srv.golden.reason.related")
	}
	return r
}

type impactCand struct {
	seed, runID string
	rank        int
	r           impact.Ranked
}

func drawImpact(ctx context.Context, db *sql.DB, workspaceID string, n int, seed string) ([]Item, string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, graph_json FROM impact_runs WHERE workspace_id = ? AND state = 'done'
		ORDER BY created_at DESC, id DESC`, workspaceID)
	if err != nil {
		return nil, "", fmt.Errorf("golden: impact runs: %w", err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	groups := map[string][]string{} // seed → keys, by rank
	byKey := map[string]impactCand{}
	var seeds []string
	for rows.Next() && len(seeds) < ImpactRuns {
		var runID, graph string
		if err := rows.Scan(&runID, &graph); err != nil {
			return nil, "", err
		}
		var g impact.Graph
		if err := json.Unmarshal([]byte(graph), &g); err != nil {
			continue // a broken stored result is not a sample
		}
		s := seedLabel(g.Seeds)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		ranked := g.Ranked
		if len(ranked) == 0 {
			ranked = impact.Rank(g)
		}
		if len(ranked) == 0 {
			continue
		}
		seeds = append(seeds, s)
		for i, r := range ranked {
			if i >= ImpactTop {
				break
			}
			k := s + " → " + r.Source + ":" + r.Path
			byKey[k] = impactCand{seed: s, runID: runID, rank: i + 1, r: r}
			groups[s] = append(groups[s], k)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if len(seeds) == 0 {
		return nil, i18n.T("srv.golden.empty.impact"), nil
	}
	// One file from each set of changed files in turn (sets in seeded order),
	// so a big result does not fill the sample.
	order := pick(seeds, len(seeds), seed)
	for _, s := range order {
		groups[s] = pick(groups[s], len(groups[s]), seed)
	}
	var out []Item
	for i := 0; len(out) < n; i++ {
		took := false
		for _, s := range order {
			if i < len(groups[s]) && len(out) < n {
				out = append(out, impactItem(groups[s][i], byKey[groups[s][i]]))
				took = true
			}
		}
		if !took {
			break
		}
	}
	return out, "", nil
}

func seedLabel(seeds []impact.Node) string {
	set := map[string]bool{}
	var out []string
	for _, n := range seeds {
		k := n.Source + ":" + n.Path
		if n.Path != "" && !set[k] {
			set[k] = true
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return clip(strings.Join(out, ", "), 400)
}

func impactItem(key string, c impactCand) Item {
	reasons := make([]string, 0, len(c.r.Reasons))
	for _, r := range c.r.Reasons {
		reasons = append(reasons, reasonLabel(r))
	}
	return Item{Kind: KindImpact, Key: key,
		Ref:   Ref{Seed: c.seed, Source: c.r.Source, Path: c.r.Path, Rank: c.rank, RunID: c.runID},
		Title: c.r.Source + ":" + c.r.Path,
		Lines: []Line{
			{Label: i18n.T("srv.golden.line.seed"), Text: c.seed},
			{Label: i18n.T("srv.golden.line.rank"), Text: i18n.T("srv.golden.line.rank_text", c.rank, strings.Join(reasons, " · "))},
		}}
}

// --- answers to the evaluation questions ---

func drawAnswers(ctx context.Context, db *sql.DB, workspaceID string, n int, seed string) ([]Item, string, error) {
	runs, err := eval.List(ctx, db, workspaceID, 50)
	if err != nil {
		return nil, "", err
	}
	var last *eval.Run
	for i := range runs {
		if runs[i].State == eval.StateDone {
			last = &runs[i]
			break
		}
	}
	if last == nil {
		return nil, i18n.T("srv.golden.empty.eval_hint"), nil
	}
	d, err := eval.GetDetail(ctx, db, workspaceID, last.ID)
	if errors.Is(err, eval.ErrNotFound) {
		return nil, i18n.T("srv.golden.empty.eval"), nil
	}
	if err != nil {
		return nil, "", err
	}
	byKey := map[string]eval.Result{}
	var keys []string
	for _, r := range d.Results {
		if r.Error != "" || r.Turn == nil || r.Turn.Answer == nil {
			continue
		}
		k := last.ID + ":" + r.Item.ID
		byKey[k] = r
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return nil, i18n.T("srv.golden.empty.no_answers"), nil
	}
	var out []Item
	for _, k := range pick(keys, n, seed) {
		out = append(out, answerItem(k, last.ID, byKey[k]))
	}
	return out, "", nil
}

func answerItem(key, runID string, r eval.Result) Item {
	lines := []Line{{Label: i18n.T("srv.golden.line.expected"), Text: clip(r.Item.Expected, 600)}}
	if !r.Item.Answerable {
		lines[0].Label = i18n.T("srv.golden.line.expected_trap")
	}
	a := r.Turn.Answer
	switch a.Mode {
	case ask.ModePackOnly:
		lines = append(lines, Line{Label: i18n.T("srv.golden.line.mode"), Text: i18n.T("srv.golden.line.mode_pack")})
	case ask.ModeError:
		lines = append(lines, Line{Label: i18n.T("srv.golden.line.mode"), Text: i18n.T("srv.golden.line.mode_error", a.Reason)})
	}
	for i, c := range a.Claims {
		if i >= answerClaims {
			lines = append(lines, Line{Label: i18n.T("srv.golden.line.other"), Text: i18n.T("srv.golden.line.more_claims", len(a.Claims)-i)})
			break
		}
		lines = append(lines, Line{Label: i18n.T("srv.golden.line.answer", c.Grade), Text: clip(c.Text, 400)})
	}
	if len(a.Unknowns) > 0 {
		lines = append(lines, Line{Label: i18n.T("srv.golden.line.unknowns"), Text: i18n.T("srv.golden.line.unknowns_n", len(a.Unknowns))})
	}
	return Item{Kind: KindAnswer, Key: key, Ref: Ref{RunID: runID, ItemID: r.Item.ID}, Title: r.Item.Question, Lines: lines}
}

// --- small helpers ---

func where(source, path string, line int) string {
	s := path
	if source != "" {
		s = source + ":" + s
	}
	if line > 0 {
		s += fmt.Sprintf(":%d", line)
	}
	return s
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
