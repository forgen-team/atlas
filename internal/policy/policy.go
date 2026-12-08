// Package policy extracts business-rule candidates from code (design §5.5)
// and checks them against documents (§5.6), without an LLM:
//
//   - signals: eight deterministic kinds read from the tree-sitter tree of
//     every TS/JS/Vue file of the latest snapshots — business constants,
//     comparison conditions whose branch throws / returns / assigns / computes,
//     validation schemas (zod·yup·joi·class-validator, drizzle column
//     constraints), state transitions, Korean error / notice messages,
//     permission checks, test names and date-time rules;
//   - candidates: signals sharing a symbol (or a constant) grouped into one
//     policy_candidates row, scored (domain folder + message + test + churn),
//     with a rule-based noise table (logging, UI layout numbers, colors,
//     z-index, animation, fixtures, …);
//   - cards: the top candidates become policy cards (origin extracted) whose
//     claims are template sentences with code_span evidence, graded by the
//     evidence engine; document hits add doc evidence, a different number near
//     the same term flags a conflict, rule sentences only in documents become
//     questions; term candidates (code identifier ↔ Korean document term) and
//     TODO/FIXME/HACK / "do not touch" comments become term and question cards.
//
// Running again is idempotent: candidates are keyed, unchanged ones keep their
// card, and a candidate that changes, disappears or returns records a
// "candidate change" event on its card (§4.5 step 4).
package policy

// Version is the policy extractor version (job input hash).
const Version = "2"

// JobKind is the jobs.kind of a policy job (one workspace).
const JobKind = "policy"

// Signal kinds (design §5.5 table).
const (
	SigConstant   = "constant"
	SigCondition  = "condition"
	SigSchema     = "schema"
	SigTransition = "transition"
	SigMessage    = "message"
	SigPermission = "permission"
	SigTest       = "test"
	SigDateTime   = "datetime"
)

// SignalKinds lists the eight kinds in report order.
var SignalKinds = []string{SigConstant, SigCondition, SigSchema, SigTransition, SigMessage, SigPermission, SigTest, SigDateTime}

// Candidate kinds (policy_candidates.kind).
const (
	KindPolicy   = "policy"
	KindTerm     = "term"
	KindQuestion = "question"
)

// Candidate states (policy_candidates.state).
const (
	StateLive = "live"
	StateGone = "gone"
)

// Signal is one deterministic finding in code.
type Signal struct {
	Kind       string   `json:"kind"`
	Source     string   `json:"source"` // source (repository) name
	SnapshotID string   `json:"snapshotId"`
	Path       string   `json:"path"`
	Start      int      `json:"startLine"`
	End        int      `json:"endLine"`
	Symbol     string   `json:"symbol,omitempty"` // innermost symbol_path covering Start
	Text       string   `json:"text"`             // the code the claim quotes (condition, declaration, call)
	Name       string   `json:"name,omitempty"`   // constant / field / test title
	Value      string   `json:"value,omitempty"`  // constant value, member list, constraint list (display)
	Parts      []string `json:"parts,omitempty"`  // enum members, "key: raw" pairs, array items, schema constraints
	Effect     string   `json:"effect,omitempty"` // throw | assign | return | calc (conditions)
	EffectText string   `json:"effectText,omitempty"`
	Message    string   `json:"message,omitempty"`    // Korean message (message signal, or thrown in the branch)
	Note       string   `json:"note,omitempty"`       // Korean phrase from the comment just above
	From       string   `json:"from,omitempty"`       // transition: state compared before
	To         string   `json:"to,omitempty"`         // transition: state assigned
	Literals   []string `json:"literals"`             // numbers, strings and names the signal states
	Refs       []string `json:"refs,omitempty"`       // constant-like names it reads (grouping)
	Lookup     []string `json:"lookup,omitempty"`     // condition: the fields the record it checks was looked up by ({ username })
	Record     string   `json:"record,omitempty"`     // condition: that record's kind (user)
	Within     string   `json:"within,omitempty"`     // condition: the if it sits in (dto.type === 1 && dto.parentId)
	EnumValues []string `json:"enumValues,omitempty"` // numeric enum: each member's value, as Parts
	StoreKey   string   `json:"storeKey,omitempty"`   // refusal: the key-value store key its value was read from (captcha:*:limit-day)
	Unwritten  bool     `json:"unwritten,omitempty"`  // refusal: no code in the repository writes StoreKey — the check can never trigger
	Owner      string   `json:"owner,omitempty"`      // schema: the variable the schema is declared in (grouping when no symbol)
	Hash       string   `json:"hash"`                 // evidence.SpanHash of Start..End (change detection)
}

// Comment is a TODO/FIXME/HACK or "do not touch" comment (question candidate).
type Comment struct {
	Source, SnapshotID, Path, Symbol string
	Line                             int
	Tag                              string // TODO | FIXME | HACK | XXX | WARN
	Text                             string
	Hash                             string
}
