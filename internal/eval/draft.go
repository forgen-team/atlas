package eval

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

// DraftJobKind is the jobs.kind of a golden-set draft.
const DraftJobKind = "eval_draft"

// DraftPoint is the usage point draft calls go out on: summarising what a
// ticket, document, thread or PR decided and why is L3's job (결정 이유 요약).
const DraftPoint = llm.L3

// Draft size: default and largest number of questions per draft.
const (
	DefaultDraftMax = 40
	MaxDraftMax     = 200
)

// draftParallel calls run at once; draftCallsPerItem bounds the calls one
// draft may make (max × this) when many questions are thrown away.
const (
	draftParallel     = 3
	draftCallsPerItem = 2
	maxRejectSamples  = 20
)

// ErrNeedsLLM: the provider is none, the draft point is off, or the user has
// not agreed to send data out. Nothing was sent.
var ErrNeedsLLM error = needsLLM{}

type needsLLM struct{}

func (needsLLM) Error() string { return i18n.T("srv.eval.err.needs_llm") }

// DraftOptions are what the user picks (POST …/eval/draft, atlas eval draft).
type DraftOptions struct {
	From []string `json:"from"` // raw_items kinds (DraftKinds); empty = all
	Max  int      `json:"max"`  // questions to add; 0 = DefaultDraftMax
}

// DraftInput is the input of an eval_draft job.
type DraftInput struct {
	WorkspaceID string `json:"workspaceId"`
	DraftOptions
}

// DraftResult is what a draft did (the job result).
type DraftResult struct {
	Candidates int            `json:"candidates"` // items that scored as candidates
	Sent       int            `json:"sent"`       // candidates sent to the model
	Calls      int            `json:"calls"`
	Failed     int            `json:"failed"` // calls that errored or gave no JSON
	Proposed   int            `json:"proposed"`
	Rejected   int            `json:"rejected"`
	Reasons    map[string]int `json:"reasons"`
	Created    int            `json:"created"`
	Items      []DraftedItem  `json:"items"`
	Samples    []DraftReject  `json:"rejectSamples,omitempty"`
	InputTok   int            `json:"inputTokens"`
	OutputTok  int            `json:"outputTokens"`
	CostUSD    float64        `json:"costUsd"`
	Errors     []string       `json:"errors,omitempty"`
}

// DraftedItem is one question that was added.
type DraftedItem struct {
	Type     string `json:"type"`
	Question string `json:"question"`
	Expected string `json:"expected"`
	Ref      string `json:"ref"`
}

// DraftReject is a thrown-away question, kept as a sample for tuning.
type DraftReject struct {
	Ref      string `json:"ref"`
	Type     string `json:"type"`
	Question string `json:"question"`
	Reason   string `json:"reason"`
}

// normalize applies the defaults and checks the kinds and the size.
func (o *DraftOptions) normalize() error {
	if o.Max == 0 {
		o.Max = DefaultDraftMax
	}
	if o.Max < 1 || o.Max > MaxDraftMax {
		return invalid("srv.eval.err.draft_max", MaxDraftMax)
	}
	if len(o.From) == 0 {
		o.From = append([]string{}, DraftKinds...)
	}
	seen := map[string]bool{}
	var kinds []string
	for _, k := range o.From {
		k = strings.TrimSpace(k)
		if !isDraftKind(k) {
			return invalid("srv.eval.err.draft_kind", k, strings.Join(DraftKinds, ", "))
		}
		if !seen[k] {
			seen[k] = true
			kinds = append(kinds, k)
		}
	}
	o.From = kinds
	return nil
}

func isDraftKind(k string) bool {
	for _, d := range DraftKinds {
		if d == k {
			return true
		}
	}
	return false
}

// DraftReady fails with ErrNeedsLLM unless the draft point would send.
func DraftReady(ctx context.Context, db *sql.DB) error {
	s, err := egress.Load(ctx, db)
	if err != nil {
		return err
	}
	if !s.Enabled(DraftPoint) {
		return ErrNeedsLLM
	}
	consent, err := egress.LoadConsent(ctx, db)
	if err != nil {
		return err
	}
	if !consent.Valid(s) {
		return ErrNeedsLLM
	}
	return nil
}

// StartDraft checks the options and the LLM settings, then queues the draft.
func StartDraft(ctx context.Context, db *sql.DB, q Enqueuer, workspaceID string, opt DraftOptions) (jobs.Job, error) {
	if err := opt.normalize(); err != nil {
		return jobs.Job{}, err
	}
	if err := DraftReady(ctx, db); err != nil {
		return jobs.Job{}, err
	}
	j, _, err := q.Enqueue(ctx, DraftJobKind, workspaceID, DraftInput{WorkspaceID: workspaceID, DraftOptions: opt}, "draft:"+id.New())
	return j, err
}

// DraftJobHandler runs eval_draft jobs; client builds the workspace's LLM client.
func DraftJobHandler(client func(db *sql.DB) *egress.Client) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
		var in DraftInput
		if err := json.Unmarshal(job.Input, &in); err != nil {
			return nil, fmt.Errorf("eval draft job input: %w", err)
		}
		return Draft(ctx, db, client(db), in.WorkspaceID, in.DraftOptions)
	}
}

// Draft picks candidates, asks the model for questions answered in each,
// keeps those grounded in the material, and adds them through Import (same
// type and question are skipped) until opt.Max questions were added.
func Draft(ctx context.Context, db *sql.DB, c *egress.Client, workspaceID string, opt DraftOptions) (DraftResult, error) {
	res := DraftResult{Reasons: map[string]int{}, Items: []DraftedItem{}}
	if err := opt.normalize(); err != nil {
		return res, err
	}
	if err := DraftReady(ctx, db); err != nil {
		return res, err
	}
	seen, drafted, err := existingDrafts(ctx, db, workspaceID)
	if err != nil {
		return res, err
	}
	cands, total, err := pickCandidates(ctx, db, opt.From, opt.Max*draftCallsPerItem, drafted)
	if err != nil {
		return res, err
	}
	res.Candidates = total
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return res, err
	}
	system := draftSystemFor(lang)
	for start := 0; start < len(cands) && res.Created < opt.Max; start += draftParallel {
		batch := cands[start:min(start+draftParallel, len(cands))]
		outs := callBatch(ctx, db, c, system, batch)
		var keep []Item
		for _, o := range outs {
			if o.err != nil && (errors.Is(o.err, llm.ErrDisabled) || errors.Is(o.err, egress.ErrConsentRequired)) {
				return res, errors.Join(ErrNeedsLLM, o.err)
			}
			keep = append(keep, res.take(o, seen, opt.Max-res.Created-len(keep))...)
		}
		if err := res.store(ctx, db, workspaceID, keep); err != nil {
			return res, err
		}
		if err := ctx.Err(); err != nil {
			return res, err
		}
	}
	return res, nil
}

// existingDrafts: the type+question keys already stored, and the refs earlier
// drafts were made from (read back from their note) so they are not sent again.
func existingDrafts(ctx context.Context, db *sql.DB, workspaceID string) (map[string]bool, map[string]bool, error) {
	items, err := ListItems(ctx, db, workspaceID)
	if err != nil {
		return nil, nil, err
	}
	seen, refs := map[string]bool{}, map[string]bool{}
	for _, it := range items {
		seen[it.Type+"\x00"+it.Question] = true
		if rest, ok := strings.CutPrefix(it.Note, draftNoteMarker); ok {
			rest = strings.TrimSuffix(rest, draftNoteTrailer)
			if _, ref, ok := strings.Cut(rest, " "); ok {
				refs[ref] = true
			}
		}
	}
	return seen, refs, nil
}

type callOut struct {
	m    material
	qs   []drafted
	call llm.Call
	err  error
}

// callBatch sends each candidate of the batch at once and returns the
// answers in candidate order (so what is kept does not depend on timing).
func callBatch(ctx context.Context, db *sql.DB, c *egress.Client, system string, batch []candidate) []callOut {
	outs := make([]callOut, len(batch))
	var wg sync.WaitGroup
	for i, cand := range batch {
		m, err := loadMaterial(ctx, db, cand)
		outs[i] = callOut{m: m, err: err}
		if err != nil {
			continue
		}
		wg.Add(1)
		go func(o *callOut) {
			defer wg.Done()
			r, err := c.Complete(ctx, egress.Request{Request: llm.Request{Point: DraftPoint, System: system,
				User: draftUser(o.m), JSON: true, MaxTokens: 2000}})
			o.call, o.err = r.Call, err
			if err == nil {
				o.qs, o.err = parseDrafted(r.Text)
			}
		}(&outs[i])
	}
	wg.Wait()
	return outs
}

// take grounds one answer's questions and returns at most room new items.
func (res *DraftResult) take(o callOut, seen map[string]bool, room int) []Item {
	res.Sent++
	if o.call.ID != "" {
		res.Calls++
		res.InputTok += o.call.InputTokens
		res.OutputTok += o.call.OutputTokens
		res.CostUSD += o.call.CostUSD
	}
	if o.err != nil {
		res.Failed++
		if errors.Is(o.err, llm.ErrNoJSON) {
			res.Reasons[RejectNoJSON]++
		}
		res.Errors = append(res.Errors, o.m.Ref()+": "+o.err.Error())
		return nil
	}
	var keep []Item
	for _, d := range o.qs {
		if len(keep) >= room {
			break // enough questions; the rest is neither kept nor counted
		}
		res.Proposed++
		it, reason := ground(o.m, d)
		if reason == "" && seen[it.Type+"\x00"+it.Question] {
			reason = RejectDuplicate
		}
		if reason != "" {
			res.reject(o.m.Ref(), d, reason)
			continue
		}
		seen[it.Type+"\x00"+it.Question] = true
		keep = append(keep, it)
	}
	return keep
}

func (res *DraftResult) reject(ref string, d drafted, reason string) {
	res.Rejected++
	res.Reasons[reason]++
	if len(res.Samples) < maxRejectSamples {
		res.Samples = append(res.Samples, DraftReject{Ref: ref, Type: d.Type, Question: d.Question, Reason: reason})
	}
}

// store adds the kept items through the import path (one transaction).
func (res *DraftResult) store(ctx context.Context, db *sql.DB, workspaceID string, items []Item) error {
	if len(items) == 0 {
		return nil
	}
	f := File{Version: 1, Items: make([]FileItem, len(items))}
	for i, it := range items {
		f.Items[i] = fileItem(it)
	}
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	ir, err := Import(ctx, db, workspaceID, FormatJSON, data)
	if err != nil {
		return err
	}
	res.Created += ir.Created
	for _, it := range items {
		res.Items = append(res.Items, DraftedItem{Type: it.Type, Question: it.Question, Expected: it.Expected, Ref: it.Refs[0]})
	}
	return nil
}
