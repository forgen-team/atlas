package narrate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/verify"
)

// spec is one usage point: how to find its targets, what to ask, how to
// check the answer and where to write it.
type spec struct {
	point  llm.Point
	bundle int    // targets per call
	task   string // point instructions and output schema (system prompt, after the contract)
	// frags are the task's per-language fragments: name, en, ko triples
	// filling {name} (outlang.Lang.Fill).
	frags []string
	// count is SQL counting every target of the point (runs, preview).
	count string
	load  func(ctx context.Context, db *sql.DB, limit int) ([]*unit, error)
	// valid checks the point's required output fields (schema check).
	valid func(it item) error
	// check runs the citation check on one target's output.
	check func(ctx context.Context, db *sql.DB, u *unit, it item, p *verify.Pack) (outcome, []verify.TargetLog, error)
	// write stores a checked outcome (also when re-applying a stored one).
	write func(ctx context.Context, r *runner, u *unit, o outcome) (written, error)
	// present overrides the generic "is the stored result still there" test.
	present func(ctx context.Context, db *sql.DB, s *stored) (bool, error)
}

// specs is filled by the l*.go files.
var specs = map[llm.Point]*spec{}

func register(s *spec) { specs[s.point] = s }

// unit is one target: what is sent about it and the evidence it may cite.
type unit struct {
	target   string // card id or raw item id
	cardID   string // card the narration lands on ("" = none yet)
	label    string // what the target is, one line
	context  string // reference text the model may read but not cite
	evidence []evidence.Evidence
	when     string // L3: when the PR was opened
	hash     string
	prev     *stored
	refs     []string // the pack references of evidence (set when packed)
}

// item is one target of the model's answer; each point uses some fields.
type item struct {
	Target       string            `json:"target"`
	HasDecision  *bool             `json:"hasDecision,omitempty"`
	HasPolicy    *bool             `json:"hasPolicy,omitempty"`
	Topics       []string          `json:"topics,omitempty"`
	Title        string            `json:"title,omitempty"`
	Name         string            `json:"name,omitempty"`
	OneLine      *verify.Sentence  `json:"oneLine,omitempty"`
	What         *verify.Sentence  `json:"what,omitempty"`
	Why          *verify.Sentence  `json:"why,omitempty"`
	Alternatives []verify.Sentence `json:"alternatives,omitempty"`
	Definition   *verify.Sentence  `json:"definition,omitempty"`
	Identifiers  []string          `json:"identifiers,omitempty"`
	Question     *verify.Sentence  `json:"question,omitempty"`
	Claims       []verify.Sentence `json:"claims,omitempty"`
	Unknowns     []verify.Unknown  `json:"unknowns,omitempty"`
}

type output struct {
	Items []item `json:"items"`
}

// outcome is a checked answer for one target (stored as result_json).
type outcome struct {
	Title        string           `json:"title,omitempty"`
	Name         string           `json:"name,omitempty"`
	OneLine      *verify.Kept     `json:"oneLine,omitempty"`
	What         *verify.Kept     `json:"what,omitempty"`
	Why          *verify.Kept     `json:"why,omitempty"`
	Alternatives []verify.Kept    `json:"alternatives,omitempty"`
	Definition   *verify.Kept     `json:"definition,omitempty"`
	Identifiers  []string         `json:"identifiers,omitempty"`
	Question     *verify.Kept     `json:"question,omitempty"`
	Claims       []verify.Kept    `json:"claims"`
	Unknowns     []verify.Unknown `json:"unknowns"`
	Flags        *flags           `json:"flags,omitempty"`
	Kept         int              `json:"kept"`
	Dropped      int              `json:"dropped"`
}

// kept lists every checked sentence of the outcome.
func (o *outcome) kept() []*verify.Kept {
	var out []*verify.Kept
	for _, k := range []*verify.Kept{o.OneLine, o.What, o.Why, o.Definition, o.Question} {
		if k != nil {
			out = append(out, k)
		}
	}
	for i := range o.Alternatives {
		out = append(out, &o.Alternatives[i])
	}
	for i := range o.Claims {
		out = append(out, &o.Claims[i])
	}
	return out
}

// flags is the L1 answer.
type flags struct {
	HasDecision bool     `json:"hasDecision"`
	HasPolicy   bool     `json:"hasPolicy"`
	Topics      []string `json:"topics"`
}

// written is where an outcome landed.
type written struct {
	cardID      string
	claimIDs    []string
	questionIDs []string
}

// contract is the common system instruction of DESIGN §6.3 (cache prefix:
// contract, then the point's task and schema; targets and evidence follow
// in the user message). {language} is the output-language directive.
const contract = `Speak only from the given evidence (E1..En).
- Each sentence states one fact and lists at least one evidence id that supports it in evidenceIds. Do not write markers like "(E1)" inside the sentence.
- Do not invent numbers, identifiers, periods or names that are not in the evidence. If one is needed but missing, leave the sentence out and write it as a question in unknowns.
- Wrap code identifiers in backticks (` + "`" + `) exactly as written in the evidence. Write numbers exactly as in the evidence (no unit conversion).
- When pieces of evidence disagree, do not pick one: state both.
- Say "why" only when the evidence text itself gives the reason.
- Do not assign grades (the system computes them).
- For each target (T1, T2, …) cite only the evidence listed under that target.
- Text under "Reference (do not cite)" is meta information for reading only: never cite it.
{language}
Output: one object of the JSON schema below.`

// system is the fixed system prompt of a point in language l.
func (sp *spec) system(l outlang.Lang) string { return l.Fill(contract+"\n\n"+sp.task, sp.frags...) }

// targetRef is how the prompt names the i-th target of a bundle.
func targetRef(i int) string { return fmt.Sprintf("T%d", i+1) }

// prompt is the user message of a bundle; it adds each unit's evidence to
// the pack and records the unit's references.
func prompt(units []*unit, p *verify.Pack) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d target(s).\n", len(units))
	for i, u := range units {
		u.refs = nil
		fmt.Fprintf(&b, "\n### %s — %s\n", targetRef(i), u.label)
		if u.context != "" {
			b.WriteString("Reference (do not cite):\n")
			b.WriteString(u.context)
			b.WriteString("\n")
		}
		if len(u.evidence) == 0 {
			continue
		}
		b.WriteString("Evidence:\n")
		for _, ev := range u.evidence {
			ref := p.Add(ev)
			u.refs = append(u.refs, ref)
			it, _ := p.Lookup(ref)
			b.WriteString(verify.FormatItem(it))
			b.WriteString("\n")
		}
	}
	return b.String()
}

// inputHash identifies what would be sent for u: prompt version, point,
// model, output language, system prompt and the unit rendered alone (local
// E numbering). Changing the output language narrates again.
func inputHash(sp *spec, model string, l outlang.Lang, u *unit) string {
	if l == outlang.KO {
		if h, ok := legacyKoInputHash(sp, model, u); ok {
			return h // legacy_ko.go: Korean workspaces keep their narrate-1 keys
		}
	}
	text := prompt([]*unit{u}, &verify.Pack{})
	u.refs = nil
	sum := sha256.Sum256([]byte(strings.Join([]string{PromptVersion, string(sp.point), model, string(l), sp.system(l), text}, "\x00")))
	return hex.EncodeToString(sum[:])
}
