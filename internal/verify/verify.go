package verify

import (
	"context"
	"regexp"
	"strings"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
)

// Sentence is one model sentence: the shape every point's JSON schema uses
// for a claim ({text, evidenceIds[], quote?}).
type Sentence struct {
	Text        string   `json:"text"`
	EvidenceIDs []string `json:"evidenceIds"`
	// Quote is optional: a verbatim excerpt the model says supports Text.
	Quote string `json:"quote,omitempty"`
}

// Unknown is a question instead of a claim (§6.3 "unknowns").
type Unknown struct {
	Question string `json:"question"`
	Why      string `json:"why"`
}

// Options narrow a check.
type Options struct {
	// Allowed limits which references a sentence may cite (e.g. the items of
	// one target in a pack shared by several). nil = every item of the pack.
	Allowed []string
	// Asked is what the person wrote. A literal of it ("포인트" in "수금에
	// 포인트가 들어간다면") is theirs, not made up: a sentence naming the
	// planned value keeps it though no code holds it yet.
	Asked string
	// Names are names atlas itself resolved for a reference, beyond its
	// quote and place: an API route's full path joined from the prefix its
	// router registers ("POST /v2/receipts" for a handler declared as '').
	// A literal found in them is found in that evidence.
	Names map[string][]string
}

// Removal is one cited reference that was taken off a sentence.
type Removal struct {
	Ref    string `json:"ref"`
	Reason string `json:"reason"` // unknown_id | not_allowed | orphaned | file_missing | line_range | item_missing | …
}

// Kept is a sentence that passed, with its graded evidence.
type Kept struct {
	Text        string                  `json:"text"`
	Refs        []string                `json:"refs"`
	EvidenceIDs []string                `json:"evidenceIds"`
	Grade       string                  `json:"grade"`
	Conflict    bool                    `json:"conflict"`
	Checks      []evidence.Verification `json:"checks"`
}

// Entry is the log line of one sentence (§6.4 step 6).
type Entry struct {
	Index    int       `json:"index"`
	Text     string    `json:"text"`
	Status   string    `json:"status"` // kept | dropped | unknown
	Reason   string    `json:"reason,omitempty"`
	Missing  []string  `json:"missing,omitempty"` // literals not found in any cited quote
	Removed  []Removal `json:"removed,omitempty"`
	Grade    string    `json:"grade,omitempty"`
	Conflict bool      `json:"conflict,omitempty"`
	Refs     []string  `json:"refs,omitempty"`
}

// Entry statuses and sentence-level reasons.
const (
	StatusKept    = "kept"
	StatusDropped = "dropped" // removed: fabricated literal or quote
	StatusUnknown = "unknown" // no evidence left: moved to Unknowns

	ReasonEmpty          = "empty"
	ReasonNoEvidence     = "no_evidence"
	ReasonLiteralMissing = "literal_missing"
	ReasonQuoteMismatch  = "quote_mismatch"
)

// Result is the outcome of one Check.
type Result struct {
	Kept     []Kept    `json:"kept"`
	Unknowns []Unknown `json:"unknowns"`
	Log      []Entry   `json:"log"`
}

// Dropped counts sentences that did not pass (dropped or moved to unknowns).
func (r Result) Dropped() int { return len(r.Log) - len(r.Kept) }

// Check verifies sentences against the pack (steps 1–6). The returned error
// is a database failure only; every model mistake ends up in the log.
func Check(ctx context.Context, db evidence.DB, p *Pack, sentences []Sentence, opt Options) (Result, error) {
	res := Result{Kept: []Kept{}, Unknowns: []Unknown{}, Log: []Entry{}}
	loc := &locator{db: db, seen: map[string]string{}}
	allowed := allowSet(opt.Allowed)
	for i, s := range sentences {
		e, kept, err := checkOne(ctx, loc, p, allowed, opt, s)
		if err != nil {
			return res, err
		}
		e.Index = i
		res.Log = append(res.Log, e)
		switch e.Status {
		case StatusKept:
			res.Kept = append(res.Kept, kept)
		case StatusUnknown:
			res.Unknowns = append(res.Unknowns, Unknown{Question: e.Text, Why: "근거 없는 문장(인용 검증에서 근거가 모두 제거됨)"})
		}
	}
	return res, nil
}

func allowSet(refs []string) map[string]bool {
	if refs == nil {
		return nil
	}
	out := map[string]bool{}
	for _, r := range refs {
		out[NormRef(r)] = true
	}
	return out
}

func checkOne(ctx context.Context, loc *locator, p *Pack, allowed map[string]bool, opt Options, s Sentence) (Entry, Kept, error) {
	e := Entry{Text: CleanText(s.Text)}
	if e.Text == "" {
		e.Status, e.Reason = StatusDropped, ReasonEmpty
		return e, Kept{}, nil
	}
	items, err := citedItems(ctx, loc, p, allowed, s.EvidenceIDs, &e)
	if err != nil {
		return e, Kept{}, err
	}
	if len(items) == 0 {
		e.Status, e.Reason = StatusUnknown, ReasonNoEvidence
		return e, Kept{}, nil
	}
	read, err := widened(ctx, loc.db, items)
	if err != nil {
		return e, Kept{}, err
	}
	checks := make([]evidence.Verification, len(items))
	for i, it := range read {
		inside, err := enclosingNames(ctx, loc.db, it.Evidence)
		if err != nil {
			return e, Kept{}, err
		}
		names := strings.Join(append([]string{inside}, opt.Names[it.Ref]...), "\n")
		checks[i] = askedLiterals(askedLiterals(Literals(e.Text, it.Evidence), names), opt.Asked)
	}
	if missing := missingLiterals(checks); len(missing) > 0 {
		e.Status, e.Reason, e.Missing = StatusDropped, ReasonLiteralMissing, missing
		return e, Kept{}, nil
	}
	if q := strings.TrimSpace(s.Quote); q != "" && !quoteFound(read, q) {
		e.Status, e.Reason = StatusDropped, ReasonQuoteMismatch
		return e, Kept{}, nil
	}
	return grade(e, items, checks)
}

// citedItems runs steps 1 and 2: the references that exist, are allowed and
// whose location is still in the database. Each removal is logged.
func citedItems(ctx context.Context, loc *locator, p *Pack, allowed map[string]bool, refs []string, e *Entry) ([]Item, error) {
	var out []Item
	seen := map[string]bool{}
	for _, raw := range refs {
		ref := NormRef(raw)
		if seen[ref] {
			continue
		}
		seen[ref] = true
		it, ok := p.Lookup(ref)
		switch {
		case !ok:
			e.Removed = append(e.Removed, Removal{Ref: raw, Reason: "unknown_id"})
			continue
		case allowed != nil && !allowed[ref]:
			e.Removed = append(e.Removed, Removal{Ref: ref, Reason: "not_allowed"})
			continue
		}
		reason, err := loc.check(ctx, it.Evidence)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			e.Removed = append(e.Removed, Removal{Ref: ref, Reason: reason})
			continue
		}
		out = append(out, it)
	}
	return out, nil
}

// missingLiterals: literals of the sentence found in none of the quotes.
// Every check comes from the same sentence, so literal i is the same in each.
// askedLiterals counts a literal the person wrote as found.
func askedLiterals(v evidence.Verification, asked string) evidence.Verification {
	if asked == "" || v.OK {
		return v
	}
	v.Matched, v.Missing = []string{}, []string{}
	for i, l := range v.Literals {
		if !l.Found && foundOne(l.Literal, asked) {
			v.Literals[i].Found = true
		}
		if v.Literals[i].Found {
			v.Matched = append(v.Matched, l.Text)
		} else {
			v.Missing = append(v.Missing, l.Text)
		}
	}
	v.OK = len(v.Missing) == 0
	return v
}

func missingLiterals(checks []evidence.Verification) []string {
	var missing []string
	for i, l := range checks[0].Literals {
		found := false
		for _, c := range checks {
			if i < len(c.Literals) && c.Literals[i].Found {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, l.Text)
		}
	}
	return missing
}

// grade runs step 5 on a sentence whose literals all check out.
func grade(e Entry, items []Item, checks []evidence.Verification) (Entry, Kept, error) {
	graded := make([]evidence.Checked, len(items))
	k := Kept{Text: e.Text, Checks: checks}
	for i, it := range items {
		graded[i] = evidence.Checked{Kind: it.Evidence.Kind, State: it.Evidence.State, Verify: checks[i], Quote: it.Evidence.Quote}
		k.Refs = append(k.Refs, it.Ref)
		k.EvidenceIDs = append(k.EvidenceIDs, it.Evidence.ID)
	}
	k.Grade, k.Conflict = evidence.GradeClaim(graded)
	e.Grade, e.Conflict, e.Refs = k.Grade, k.Conflict, k.Refs
	if k.Grade == evidence.GradeUnknown {
		e.Status, e.Reason = StatusUnknown, ReasonNoEvidence
		return e, Kept{}, nil
	}
	e.Status = StatusKept
	return e, k, nil
}

// reInlineRefs matches citation marks models leave in the text: "(E3)", "[E1, E2]", " E4".
var reInlineRefs = regexp.MustCompile(`\s*[\[(]\s*E[0-9]+(?:\s*[,/·]\s*E[0-9]+)*\s*[\])]|\s+E[0-9]+\b`)

// CleanText trims a sentence and removes inline citation marks (the
// references belong in evidenceIds, and "E3" must not reach a card).
func CleanText(s string) string {
	return strings.TrimSpace(reInlineRefs.ReplaceAllString(s, ""))
}

// Record stores the logs of one call's checks as llm_outputs.verify_log_json
// (egress.SetVerifyLog): a list of {target, log[]} for the settings / eval
// screens ("what the check removed").
func Record(ctx context.Context, db evidence.DB, callID string, logs []TargetLog) error {
	if logs == nil {
		logs = []TargetLog{}
	}
	return egress.SetVerifyLog(ctx, db, callID, logs)
}

// TargetLog is the log of the sentences written for one target of a call
// (a card, an item, a question turn).
type TargetLog struct {
	Target string  `json:"target"`
	Field  string  `json:"field,omitempty"` // which output field (claims, oneLine, why, …)
	Log    []Entry `json:"log"`
}
