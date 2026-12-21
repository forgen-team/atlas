package ask

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/redact"
	"github.com/forgen-team/atlas/internal/verify"
)

// LLMTimeout bounds one L6 call including its retry.
const LLMTimeout = 170 * time.Second

// answerMaxTokens caps the answer: a feature that takes a dozen inputs and
// refuses in ten ways runs past 30 sentences, and the hero block repeats
// them as rows.
const answerMaxTokens = 12288

// contract is the fixed system prompt (design §6.3) plus the L6 schema; it
// stays first so providers can cache it. {language} is the output-language
// directive (contractFor).
const contract = `Speak only from the given evidence (E1..En).
- Each sentence states one fact and lists at least one evidence id that supports it.
- Do not invent numbers, identifiers, periods or names that are not in the evidence. If one is needed but missing, leave the sentence out and write it as a question in unknowns.
- When pieces of evidence disagree, do not pick one: state both and mark it as a conflict.
- Say "why" only when the evidence text itself gives the reason.
- Do not assign grades (the system computes them).
- Wrap code identifiers in backticks (e.g. ` + "`createToken`" + `).
- When the evidence lists refusals, inputs or values the server sets, leave none of them out: cover each, several in one sentence when there are many.
- An input that is a list or a record (a list of items, an object of options): when the evidence shows the fields of one element (its type, the object built for it, the defaults given to it), cover those fields too, as values of that input. When it does not, ask for them in unknowns, naming in lookNext the element's type or the code that builds it.
- Do not number sentences or their parts ("(1)", "1.").
- Put inside backticks only text that appears verbatim in the evidence. Say calculations, ratios and paths joined from several places in words instead of quoting them.
- Give each sentence a role. Start with 1 to 3 sentences of role "answer" that answer the question directly. Then "behavior" for what normally happens, "condition" for conditions, branches and exceptions, "note" for related background. Order sentences by role in that order.
- "answer" sentences are for a person who does not read code: use the business words of the evidence (screen names, button labels, table names written in words, messages) and no code identifiers, file names, paths, HTTP methods or column names; say what changes for the user and what is kept or recorded. Code identifiers belong only in "behavior", "condition" and "note" sentences.
- When a call chain is given, the "answer" sentences say in business words where it starts (the screen or action) and what it ends up changing or recording, and "behavior" sentences follow the chain's order, naming the code.
- unknowns are what the evidence could not confirm, as questions for the people who keep that code (not for the reader). For each: the evidence ids you looked at, what is missing (the code, branch or value the evidence does not show), and up to 3 files or functions to read next, named exactly as they appear in the evidence. Do not name people.
{language}
- When a call chain is given, give in "names" a short business name for each evidence id that is a step of the chain (a screen, an API, a function) or one of the other screens sending the same request: two to four words in the answer language, no code identifiers or file names, such as "order screen", "save order", "refund API".
Output: only the JSON schema below.
{"names":{"E1":"a short business name of that chain step"},
 "answer":[{"role":"answer|behavior|condition|note","text":"one sentence","evidenceIds":["E1"],"quote":"optional: part of the evidence text, verbatim"}],
 "unknowns":[{"question":"a question to ask the people who keep this code","evidenceIds":["E1"],"missing":"the code or branch the evidence does not show","lookNext":["a file or function named in the evidence"]}],
 "unseen":["what this evidence pack may not have seen"]}`

// impactContract is added to the contract for an impact question (Pack.Intent
// IntentImpact): the answer is the reach of the change, sorted by what to do
// with each place, not a walk through today's flow.
const impactContract = `
This question asks what a change would reach or break (impact). Answer with places, not with today's flow:
- The "answer" sentences say in business words how far the change reaches: which screens, services, records and outputs.
- Then one sentence per place, naming its repository and file or function: role "change" for a place that must change with it (where the data is defined, migrated, stored, accepted as input or typed), role "check" for a place that uses the same data and may break or must be checked (other entry points, services, screens, outputs, events), role "safe" only when the evidence shows the place is not affected.
- Use the impact map given after the evidence: every place listed there with an evidence id gets a "change" or "check" sentence citing that id. A place listed without an evidence id, or a place the evidence does not show, goes into unknowns (lookNext names it), never into a sentence.
- At most 2 "behavior" sentences about the current flow; leave out "condition" and "note" unless they decide whether a place breaks.
- Order sentences: answer, change, check, safe, behavior.`

// contractFor is the L6 system prompt in language l; impact adds the rules
// of an impact question.
func contractFor(l outlang.Lang, impact bool) string {
	c := contract
	if impact {
		c = strings.Replace(contract, "\n{language}", impactContract+"\n{language}", 1)
	} else {
		c = withHero(c)
	}
	return l.Fill(c)
}

// prompt renders the question and the sendable pack items in the shared
// §6.3 format (internal/verify). Items the do-not-send list refuses are left
// out, so citing them is removed by the check.
func prompt(pack Pack, deny redact.Denylist) (user string, sent []string) {
	var b strings.Builder
	fmt.Fprintf(&b, "Question: %s\n\nEvidence:\n", pack.Question)
	for _, it := range pack.Items {
		entry := verify.FormatItem(verify.Item{Ref: it.Ref, Evidence: it.Evidence})
		if _, _, err := redact.Outbound(entry, deny); err != nil {
			continue
		}
		b.WriteString(entry)
		b.WriteString("\n")
		sent = append(sent, it.Ref)
	}
	b.WriteString(flowPrompt(pack.Flow))
	b.WriteString(impactPrompt(pack.Impact))
	return b.String(), sent
}

// generate asks the model (one retry when the output is not the JSON
// schema), calls verifying, and verifies the result. Pack-only reasons come back as such;
// other failures are returned as errors.
// The unknowns that point at code are then tried once more on the code read
// for them (resolveUnknowns); the pack returned holds what was read.
// drafted gets the first answer before code is read for what it left open
// (only when something is left open): the screen shows it while the rounds run.
func generate(ctx context.Context, db *sql.DB, client *egress.Client, ws string, pack Pack, verifying func(), drafted func(Answer)) (Answer, Pack, error) {
	a, err := generateAnswer(ctx, db, client, pack, verifying)
	if err != nil || a.Mode != ModeLLM {
		return a, pack, err
	}
	if drafted != nil && len(a.Unknowns)+len(a.Unseen) > 0 {
		drafted(a)
	}
	settings, err := egress.Load(ctx, db)
	if err != nil {
		return Answer{}, pack, err
	}
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return Answer{}, pack, err
	}
	ext, err := resolveUnknowns(ctx, db, client, ws, pack, &a, outlang.ForQuestion(pack.Question, lang), settings.Denylist())
	if err != nil {
		return Answer{}, pack, err
	}
	// the code read for the unknowns may show a list's elements the first pack did not
	listElemFields(a.Hero, ext.Items)
	for i := range a.Faces {
		listElemFields(&a.Faces[i], ext.Items)
	}
	return a, ext, nil
}

func generateAnswer(ctx context.Context, db *sql.DB, client *egress.Client, pack Pack, verifying func()) (Answer, error) {
	settings, err := egress.Load(ctx, db)
	if err != nil {
		return Answer{}, err
	}
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return Answer{}, err
	}
	user, sent := prompt(pack, settings.Denylist())
	req := egress.Request{Request: llm.Request{Point: llm.L6, System: contractFor(outlang.ForQuestion(pack.Question, lang), pack.Intent == IntentImpact), User: user, JSON: true, MaxTokens: answerMaxTokens, Timeout: LLMTimeout},
		EvidenceIDs: labels(only(pack.Items, sent))}
	var res llm.Result
	var out modelOutput
	tm := timerFrom(ctx)
	for attempt := 0; attempt < 2; attempt++ {
		res, err = client.Complete(ctx, req)
		tm.mark("answer.llm")
		if reason := packOnlyReason(err); reason != "" {
			return packOnly(reason), nil
		}
		if err != nil {
			return Answer{}, err
		}
		if out, err = llm.DecodeJSON[modelOutput](res.Text); err == nil {
			break
		}
	}
	if err != nil {
		return Answer{}, fmt.Errorf("ask: the model did not return the answer schema: %w", err)
	}
	verifying()
	a, log, err := Verify(ctx, db, pack, sent, out)
	if err != nil {
		return Answer{}, err
	}
	a.Model, a.CallID = res.Call.Model, res.Call.ID
	if err := verify.Record(ctx, db, res.Call.ID, []verify.TargetLog{{Target: "ask", Field: "answer", Log: log}}); err != nil {
		return Answer{}, err
	}
	tm.mark("answer.verify")
	tm.note("unknowns", len(a.Unknowns)+len(a.Unseen))
	return a, nil
}

func packOnlyReason(err error) string {
	switch {
	case errors.Is(err, llm.ErrDisabled):
		return ReasonDisabled
	case errors.Is(err, egress.ErrConsentRequired):
		return ReasonConsent
	}
	return ""
}

func packOnly(reason string) Answer {
	return Answer{Mode: ModePackOnly, Reason: reason, Claims: []Claim{}, Unknowns: []Unknown{}, Unseen: []string{}, Removed: []Removed{}}
}

func only(items []Item, refs []string) []Item {
	out := []Item{}
	for _, it := range items {
		if contains(refs, it.Ref) {
			out = append(out, it)
		}
	}
	return out
}

// labels names the sent items for egress_log (saved id, else the place).
func labels(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Evidence.ID
		if out[i] == "" {
			out[i] = it.Ref + " " + it.Label
		}
	}
	return out
}
