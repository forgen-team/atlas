// Package narrate is the LLM narration pipeline of DESIGN §6.2 (S15): L1
// filtering of PRs / issues / Slack threads, L2 policy wording, L3 decision
// reasons, L4 component descriptions, L5 term definitions and L8 question
// polishing. Every call goes through egress.Client (consent, masking, caps,
// records); every sentence goes through internal/verify before it reaches a
// card. Narration is idempotent per (point, target): the same input with the
// same model is not sent again, and sentences a person already reviewed are
// kept when the input changes.
package narrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

// PromptVersion is part of every input hash: changing a prompt re-narrates.
const PromptVersion = "narrate-2" // 2: one English template, output language slot

// Points are the usage points this package narrates, in run order (L1
// first: L3 only narrates PRs L1 marked as holding a decision).
var Points = []llm.Point{llm.L1, llm.L2, llm.L3, llm.L4, llm.L5, llm.L8}

// ErrInvalid marks a bad request (unknown point, negative limit).
var ErrInvalid = errors.New("narrate: invalid request")

// Options choose what one run narrates.
type Options struct {
	Points []llm.Point `json:"points"` // empty = all of Points
	Limit  int         `json:"limit"`  // targets per point; 0 = all
}

// PointResult is what one run did for one point.
type PointResult struct {
	Point     llm.Point `json:"point"`
	Disabled  bool      `json:"disabled,omitempty"` // provider none or point off: nothing sent
	Targets   int       `json:"targets"`            // targets considered (after the limit)
	Skipped   int       `json:"skipped"`            // same input and model: not sent again
	Reapplied int       `json:"reapplied"`          // … but its sentences were gone from the card: put back
	Done      int       `json:"done"`
	Failed    int       `json:"failed"`
	Kept      int       `json:"kept"`     // sentences that passed the citation check
	Dropped   int       `json:"dropped"`  // sentences removed by the check (incl. moved to unknowns)
	Unknowns  int       `json:"unknowns"` // question cards made
	Calls     int       `json:"calls"`
	InputTok  int       `json:"inputTokens"`
	OutputTok int       `json:"outputTokens"`
	CostUSD   float64   `json:"costUsd"`
	Errors    []string  `json:"errors,omitempty"` // per target, first few
}

// Result is a run's outcome by point.
type Result struct {
	Points []PointResult `json:"points"`
}

// ParsePoints validates point names ("L2", "l4"); empty means every point.
func ParsePoints(names []string) ([]llm.Point, error) {
	if len(names) == 0 {
		return append([]llm.Point(nil), Points...), nil
	}
	want := map[llm.Point]bool{}
	for _, n := range names {
		p := llm.Point(strings.ToUpper(strings.TrimSpace(n)))
		if specs[p] == nil {
			return nil, fmt.Errorf("%w: point %q is not narrated (L1, L2, L3, L4, L5, L8)", ErrInvalid, n)
		}
		want[p] = true
	}
	var out []llm.Point
	for _, p := range Points {
		if want[p] {
			out = append(out, p)
		}
	}
	return out, nil
}

// Run narrates the chosen points. A provider failure (unavailable, budget,
// consent) stops the run with that error so the job is retried; a model
// answer that fails the schema twice only fails its targets.
func Run(ctx context.Context, db *sql.DB, client *egress.Client, workspaceID string, opt Options) (Result, error) {
	points, err := ParsePoints(pointNames(opt.Points))
	if err != nil {
		return Result{}, err
	}
	if opt.Limit < 0 {
		return Result{}, fmt.Errorf("%w: limit must not be negative", ErrInvalid)
	}
	s, err := egress.Load(ctx, db)
	if err != nil {
		return Result{}, err
	}
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return Result{}, err
	}
	res := Result{Points: []PointResult{}}
	r := &runner{db: db, client: client, ws: workspaceID, lang: lang}
	for _, p := range points {
		pr := PointResult{Point: p, Errors: []string{}}
		if !s.Enabled(p) {
			pr.Disabled = true
			res.Points = append(res.Points, pr)
			continue
		}
		err := r.point(ctx, specs[p], s.Model(p), opt.Limit, &pr)
		res.Points = append(res.Points, pr)
		if err != nil {
			return res, fmt.Errorf("narrate %s: %w", p, err)
		}
	}
	return res, nil
}

func pointNames(ps []llm.Point) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = string(p)
	}
	return out
}

// runner carries one run's handles.
type runner struct {
	db     *sql.DB
	client *egress.Client
	ws     string
	lang   outlang.Lang // output language (system prompt and input hash)
}

// point narrates the pending targets of one point in bundles.
func (r *runner) point(ctx context.Context, sp *spec, model string, limit int, pr *PointResult) error {
	units, err := sp.load(ctx, r.db, limit)
	if err != nil {
		return err
	}
	pr.Targets = len(units)
	pending, err := r.pending(ctx, sp, model, units, pr)
	if err != nil {
		return err
	}
	for i := 0; i < len(pending); i += sp.bundle {
		chunk := pending[i:min(i+sp.bundle, len(pending))]
		if err := r.bundle(ctx, sp, model, chunk, pr); err != nil {
			return err
		}
	}
	return nil
}

// pending hashes each unit and drops those already narrated with the same
// input and model, re-applying stored sentences that went missing.
func (r *runner) pending(ctx context.Context, sp *spec, model string, units []*unit, pr *PointResult) ([]*unit, error) {
	var out []*unit
	for _, u := range units {
		u.hash = inputHash(sp, model, r.lang, u)
		prev, err := loadStored(ctx, r.db, sp.point, u.target)
		if err != nil {
			return nil, err
		}
		u.prev = prev
		if prev == nil || prev.State != stateDone || prev.Hash != u.hash {
			out = append(out, u)
			continue
		}
		pr.Skipped++
		ok, err := present(ctx, r.db, sp, prev)
		if err != nil || ok {
			continue
		}
		if err := r.reapply(ctx, sp, u, prev); err != nil {
			return nil, err
		}
		pr.Reapplied++
	}
	return out, nil
}

// reapply writes a stored, already verified result again (no LLM call).
func (r *runner) reapply(ctx context.Context, sp *spec, u *unit, prev *stored) error {
	w, err := sp.write(ctx, r, u, prev.Result)
	if err != nil {
		return err
	}
	prev.CardID, prev.ClaimIDs, prev.QuestionIDs = w.cardID, w.claimIDs, w.questionIDs
	return saveStored(ctx, r.db, *prev)
}

func addError(pr *PointResult, target, msg string) {
	pr.Failed++
	if len(pr.Errors) < 10 {
		pr.Errors = append(pr.Errors, target+": "+msg)
	}
}

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
