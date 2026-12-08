package ask

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/verify"
)

// Answer modes.
const (
	ModeLLM      = "llm"       // a verified model answer
	ModePackOnly = "pack_only" // no model: the evidence pack is the answer
	ModeError    = "error"     // the model call failed; the pack is still shown
)

// Pack-only reasons (Answer.Reason when Mode is pack_only).
const (
	ReasonNoLLM    = "no_llm"   // the caller asked for no model
	ReasonDisabled = "disabled" // provider none or L6 switched off
	ReasonConsent  = "consent"  // nobody agreed to send data yet
)

// Answer is what the user sees: only verified claims, each graded by the
// engine. Removed lists what the verification dropped and why.
type Answer struct {
	Mode     string    `json:"mode"`
	Reason   string    `json:"reason,omitempty"`
	Claims   []Claim   `json:"claims"`
	Unknowns []Unknown `json:"unknowns"`
	Unseen   []string  `json:"unseen"`
	Removed  []Removed `json:"removed"`
	// RemovedEvidence / RemovedClaims count what the verification dropped.
	RemovedEvidence int             `json:"removedEvidence"`
	RemovedClaims   int             `json:"removedClaims"`
	Model           string          `json:"model,omitempty"`
	CallID          string          `json:"callId,omitempty"`
	Prediction      *PredictionDiff `json:"prediction,omitempty"`
}

// Claim roles (Claim.Role): where the sentence sits in the answer. Answers
// saved before roles have none and are shown as one list.
const (
	RoleAnswer    = "answer"    // the direct answer, 1–3 sentences shown first
	RoleBehavior  = "behavior"  // what normally happens
	RoleCondition = "condition" // conditions, branches and exceptions
	RoleNote      = "note"      // related background
	// Roles of an impact question's places (Pack.Intent IntentImpact).
	RoleChange = "change" // a place that must change with it
	RoleCheck  = "check"  // a place using the same data that may break: check it
	RoleSafe   = "safe"   // a place the evidence shows is not affected
)

// maxAnswerSentences: more "answer" sentences than this are not a short answer; the rest count as behavior.
const maxAnswerSentences = 3

// Claim is one verified sentence of the answer.
type Claim struct {
	Role     string  `json:"role,omitempty"`
	Text     string  `json:"text"`
	Grade    string  `json:"grade"`
	Conflict bool    `json:"conflict"`
	Evidence []Cited `json:"evidence"`
}

// Cited is one pack item a claim cites, with its literal check.
type Cited struct {
	Ref    string                `json:"ref"`
	Verify evidence.Verification `json:"verify"`
}

// Unknown is something the evidence could not confirm: a question to ask
// the people who keep that code. Answers saved before the details have
// only the question and why.
type Unknown struct {
	Question string `json:"question"`
	Why      string `json:"why"`
	// FromClaim is the model sentence that failed verification, if any.
	FromClaim string `json:"fromClaim,omitempty"`
	// EvidenceIDs are the pack refs looked at (checked: sent refs only).
	EvidenceIDs []string `json:"evidenceIds,omitempty"`
	// Missing is the code or branch the evidence did not show.
	Missing string `json:"missing,omitempty"`
	// LookNext are files or functions to read next, each in the pack or the code index.
	LookNext []string `json:"lookNext,omitempty"`
	// AskWho are the people who changed that code lately (history, not the model).
	AskWho []UnknownPerson `json:"askWho,omitempty"`
}

// Removed is one citation or claim the verification dropped (reason in the server's language, for the screen).
type Removed struct {
	Claim  string `json:"claim"`
	Ref    string `json:"ref,omitempty"`
	Reason string `json:"reason"`
}

// reasonText maps internal/verify reason codes to the screen's words.
func reasonText(code string) string {
	switch code {
	case "unknown_id":
		return i18n.T("srv.ask.removed.unknown_id")
	case "not_allowed":
		return i18n.T("srv.ask.removed.not_sent")
	case verify.ReasonLiteralMissing:
		return i18n.T("srv.ask.removed.literal")
	case verify.ReasonQuoteMismatch:
		return i18n.T("srv.ask.removed.quote")
	case verify.ReasonNoEvidence:
		return i18n.T("srv.ask.removed.no_support")
	}
	return i18n.T("srv.ask.removed.location") // orphaned, file_missing, line_range, item_missing, …
}

type modelOutput struct {
	Answer   []sentence     `json:"answer"`
	Unknowns []modelUnknown `json:"unknowns"`
	Unseen   []string       `json:"unseen"`
}

// sentence is one model sentence: the shared check's sentence plus its role in the answer.
type sentence struct {
	verify.Sentence
	Role string `json:"role,omitempty"`
}

func (o modelOutput) sentences() []verify.Sentence {
	out := make([]verify.Sentence, len(o.Answer))
	for i, s := range o.Answer {
		out[i] = s.Sentence
	}
	return out
}

// roleOf keeps the roles this screen knows; anything else (or none) is "".
func roleOf(raw string) string {
	switch r := strings.ToLower(strings.TrimSpace(raw)); r {
	case RoleAnswer, RoleBehavior, RoleCondition, RoleNote, RoleChange, RoleCheck, RoleSafe:
		return r
	}
	return ""
}

// verifyPack is the pack in internal/verify form: the same items under the
// same refs (E1…), so the model's citations and ours agree.
func verifyPack(pack Pack) (*verify.Pack, error) {
	vp := &verify.Pack{}
	for _, it := range pack.Items {
		if ref := vp.Add(it.Evidence); ref != it.Ref {
			return nil, fmt.Errorf("ask: pack ref %s became %s", it.Ref, ref)
		}
	}
	return vp, nil
}

// docRepoRefs maps each code evidence ref of the pack to whether its file
// lies in a doc or config repository (filerole): such a file is a document.
func docRepoRefs(ctx context.Context, db *sql.DB, pack Pack) (map[string]bool, error) {
	nf, err := filerole.LoadFilter(ctx, db)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, it := range pack.Items {
		l := it.Evidence.Locator
		if it.Evidence.Kind == evidence.KindCodeSpan {
			out[it.Ref] = nf.RepoRole(nf.SnapshotSource(l.SnapshotID)) != filerole.RepoCode
		}
	}
	return out, nil
}

// docRepoGrade lowers a code grade to doc when every code evidence of the
// claim lies in a doc repository ("문서 저장소는 문서 근거로만").
func docRepoGrade(grade string, refs []string, docRefs map[string]bool) string {
	if grade != evidence.GradeCode {
		return grade
	}
	inDocRepo := false
	for _, r := range refs {
		doc, isCode := docRefs[r]
		if isCode && !doc {
			return grade
		}
		inDocRepo = inDocRepo || doc
	}
	if inDocRepo {
		return evidence.GradeDoc
	}
	return grade
}

// Verify runs the shared §6.4 check (internal/verify) on the model output.
// sent are the refs that were in the prompt (citing another is removed).
// Claims that do not pass become unknowns (questions); the result keeps the
// check's log for verify.Record.
func Verify(ctx context.Context, db *sql.DB, pack Pack, sent []string, out modelOutput) (Answer, []verify.Entry, error) {
	vp, err := verifyPack(pack)
	if err != nil {
		return Answer{}, nil, err
	}
	res, err := verify.Check(ctx, db, vp, out.sentences(), verify.Options{Allowed: sent})
	if err != nil {
		return Answer{}, nil, err
	}
	docRefs, err := docRepoRefs(ctx, db, pack)
	if err != nil {
		return Answer{}, nil, err
	}
	a := Answer{Mode: ModeLLM, Claims: []Claim{}, Unknowns: []Unknown{}, Unseen: cleanStrings(out.Unseen), Removed: []Removed{}}
	kept := keptIndexes(res.Log)
	answers := 0
	for n, k := range res.Kept {
		role := roleOf(out.Answer[kept[n]].Role)
		if role == RoleAnswer {
			if answers++; answers > maxAnswerSentences {
				role = RoleBehavior
			}
		}
		c := Claim{Role: role, Text: k.Text, Grade: docRepoGrade(k.Grade, k.Refs, docRefs), Conflict: k.Conflict, Evidence: make([]Cited, len(k.Refs))}
		for i, ref := range k.Refs {
			c.Evidence[i] = Cited{Ref: ref, Verify: k.Checks[i]}
		}
		a.Claims = append(a.Claims, c)
	}
	for _, e := range res.Log {
		a.note(e, out.Answer[e.Index].Sentence, sent)
	}
	uc := newUnknownCheck(ctx, db, pack, sent)
	for i := range a.Unknowns { // the failed sentences: who changed the code they cited
		if err := uc.people(&a.Unknowns[i]); err != nil {
			return Answer{}, nil, err
		}
	}
	if err := uc.add(&a, out.Unknowns); err != nil {
		return Answer{}, nil, err
	}
	if len(a.Claims) == 0 && len(a.Unknowns) == 0 {
		a.Unknowns = append(a.Unknowns, Unknown{Question: pack.Question, Why: i18n.T("srv.ask.why.no_answer")})
	}
	return a, res.Log, nil
}

// keptIndexes: the model sentence index of each kept sentence (Check appends
// Kept in log order).
func keptIndexes(log []verify.Entry) []int {
	out := []int{}
	for _, e := range log {
		if e.Status == verify.StatusKept {
			out = append(out, e.Index)
		}
	}
	return out
}

// note records one log entry: removed refs, and for a sentence that did not
// pass, the refs it lost and a question for a person.
func (a *Answer) note(e verify.Entry, s verify.Sentence, sent []string) {
	for _, r := range e.Removed {
		a.Removed = append(a.Removed, Removed{Claim: e.Text, Ref: r.Ref, Reason: reasonText(r.Reason)})
		a.RemovedEvidence++
	}
	if e.Status == verify.StatusKept || e.Text == "" {
		return
	}
	reasons := []string{}
	for _, r := range a.Removed {
		if r.Claim == e.Text && !contains(reasons, r.Reason) {
			reasons = append(reasons, r.Reason)
		}
	}
	if e.Status == verify.StatusDropped {
		why := reasonText(e.Reason)
		for _, ref := range stillCited(s.EvidenceIDs, e.Removed) {
			a.Removed = append(a.Removed, Removed{Claim: e.Text, Ref: ref, Reason: why})
			a.RemovedEvidence++
		}
		if !contains(reasons, why) {
			reasons = append(reasons, why)
		}
	}
	a.Removed = append(a.Removed, Removed{Claim: e.Text, Reason: i18n.T("srv.ask.removed.no_support")})
	a.RemovedClaims++
	why := i18n.T("srv.ask.why.unsupported")
	if len(reasons) > 0 {
		why = failedWhy(reasons)
	}
	var seen []string // the evidence the sentence cited that the location steps kept
	for _, ref := range stillCited(s.EvidenceIDs, e.Removed) {
		if contains(sent, ref) {
			seen = append(seen, ref)
		}
	}
	a.Unknowns = append(a.Unknowns, Unknown{Question: asQuestion(e.Text), Why: why, Missing: claimMissing(reasons, e.Text), FromClaim: e.Text, EvidenceIDs: seen})
}

// stillCited: the cited refs that the location steps kept (a dropped sentence loses them too).
func stillCited(cited []string, removed []verify.Removal) []string {
	var out []string
	gone := map[string]bool{}
	for _, r := range removed {
		gone[verify.NormRef(r.Ref)] = true
	}
	for _, raw := range cited {
		if ref := verify.NormRef(raw); ref != "" && !gone[ref] && !contains(out, ref) {
			out = append(out, ref)
		}
	}
	return out
}

// asQuestion turns an unsupported sentence into a question for a person,
// the tail in the sentence's own language.
func asQuestion(text string) string {
	return strings.TrimRight(text, " .。") + questionTail(text)
}

// questionTail is " — 맞나요?" after a sentence with Hangul in it, " — is
// that right?" otherwise: the answer is written in the question's language
// (outlang.ForQuestion), not the screen's.
func questionTail(text string) string {
	m, _ := i18n.Lookup("srv.ask.question_tail")
	if outlang.ForQuestion(text, outlang.EN) == outlang.KO {
		return m.Ko
	}
	return m.En
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func cleanStrings(in []string) []string {
	out := []string{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
