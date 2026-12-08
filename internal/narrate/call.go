package narrate

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/verify"
)

// errSchema: the answer did not match the schema, also after the retry.
var errSchema = errors.New("output does not match the schema")

// answer is a bundle call's parsed output.
type answer struct {
	items    map[*unit]item
	problems map[*unit]string // targets missing or invalid in the answer
	callIDs  []string
	pack     *verify.Pack
}

// bundle sends one call for units, checks and writes each target's answer.
func (r *runner) bundle(ctx context.Context, sp *spec, model string, units []*unit, pr *PointResult) error {
	ans, err := r.ask(ctx, sp, units, pr)
	if err != nil {
		return err
	}
	var logs []verify.TargetLog
	for _, u := range units {
		it, ok := ans.items[u]
		if !ok {
			msg := ans.problems[u]
			addError(pr, u.target, msg)
			if err := r.saveFailed(ctx, sp, model, u, ans.callIDs, msg); err != nil {
				return err
			}
			continue
		}
		tl, err := r.finish(ctx, sp, model, u, it, ans, pr)
		if err != nil {
			return err
		}
		logs = append(logs, tl...)
	}
	if len(ans.callIDs) == 0 {
		return nil
	}
	return verify.Record(ctx, r.db, ans.callIDs[len(ans.callIDs)-1], logs)
}

// ask calls the model, retrying once when the answer fails the schema.
func (r *runner) ask(ctx context.Context, sp *spec, units []*unit, pr *PointResult) (answer, error) {
	ans := answer{pack: &verify.Pack{}}
	user := prompt(units, ans.pack)
	req := egress.Request{Request: llm.Request{Point: sp.point, System: sp.system(r.lang), User: user, JSON: true,
		MaxTokens: min(1500*len(units)+1000, 8192)}, EvidenceIDs: savedIDs(ans.pack)}
	for attempt := 0; attempt < 2; attempt++ {
		res, err := r.client.Complete(ctx, req)
		if res.Call.ID != "" {
			ans.callIDs = append(ans.callIDs, res.Call.ID)
			pr.Calls++
			pr.InputTok += res.Call.InputTokens
			pr.OutputTok += res.Call.OutputTokens
			pr.CostUSD += res.Call.CostUSD
		}
		if err != nil {
			return ans, err
		}
		var perr error
		ans.items, ans.problems, perr = parse(res.Text, sp, units)
		if perr == nil && len(ans.problems) == 0 {
			return ans, nil
		}
		req.User = user + "\n\n" + retryNote(perr, ans.problems)
	}
	for _, u := range units {
		if _, ok := ans.items[u]; !ok && ans.problems[u] == "" {
			ans.problems[u] = errSchema.Error()
		}
	}
	return ans, nil
}

// savedIDs are the pack's stored evidence ids (L3 chain evidence is saved
// only when a sentence cites it).
func savedIDs(p *verify.Pack) []string {
	var out []string
	for _, id := range p.EvidenceIDs() {
		if id != "" {
			out = append(out, id)
		}
	}
	return out
}

func retryNote(perr error, problems map[*unit]string) string {
	var why []string
	if perr != nil {
		why = append(why, perr.Error())
	}
	for _, p := range problems {
		why = append(why, p)
	}
	return "The previous output did not match the schema (" + strings.Join(why, "; ") + "). Output again only one object of the given JSON schema."
}

// parse decodes the answer and validates each target's item.
func parse(text string, sp *spec, units []*unit) (map[*unit]item, map[*unit]string, error) {
	items, problems := map[*unit]item{}, map[*unit]string{}
	out, err := llm.DecodeJSON[output](text)
	if err != nil {
		return items, problems, err
	}
	byRef := map[string]item{}
	for _, it := range out.Items {
		byRef[strings.ToUpper(strings.TrimSpace(it.Target))] = it
	}
	for i, u := range units {
		it, ok := byRef[targetRef(i)]
		if !ok {
			problems[u] = "target " + targetRef(i) + " missing"
			continue
		}
		if err := sp.valid(it); err != nil {
			problems[u] = targetRef(i) + ": " + err.Error()
			continue
		}
		items[u] = it
	}
	return items, problems, nil
}

// finish checks one target's answer, saves cited chain evidence, writes the
// outcome and records it.
func (r *runner) finish(ctx context.Context, sp *spec, model string, u *unit, it item, ans answer, pr *PointResult) ([]verify.TargetLog, error) {
	o, logs, err := sp.check(ctx, r.db, u, it, ans.pack)
	if err != nil {
		return nil, err
	}
	if err := materialize(ctx, r.db, r.ws, ans.pack, &o); err != nil {
		return nil, err
	}
	w, err := sp.write(ctx, r, u, o)
	if err != nil {
		return nil, fmt.Errorf("write %s: %w", u.target, err)
	}
	pr.Done++
	pr.Kept += o.Kept
	pr.Dropped += o.Dropped
	pr.Unknowns += len(w.questionIDs)
	s := stored{Point: sp.point, Target: u.target, Hash: u.hash, Model: model, State: stateDone, CardID: w.cardID,
		ClaimIDs: w.claimIDs, QuestionIDs: w.questionIDs, CallIDs: ans.callIDs, Result: o}
	for i := range logs {
		logs[i].Target = u.target
	}
	return logs, saveStored(ctx, r.db, s)
}

func (r *runner) saveFailed(ctx context.Context, sp *spec, model string, u *unit, callIDs []string, msg string) error {
	s := stored{Point: sp.point, Target: u.target, Hash: u.hash, Model: model, State: stateFailed, CallIDs: callIDs, Error: msg,
		Result: outcome{Claims: []verify.Kept{}, Unknowns: []verify.Unknown{}}}
	if u.prev != nil { // keep what the last good run wrote
		s.CardID, s.ClaimIDs, s.QuestionIDs, s.Result = u.prev.CardID, u.prev.ClaimIDs, u.prev.QuestionIDs, u.prev.Result
	}
	return saveStored(ctx, r.db, s)
}
