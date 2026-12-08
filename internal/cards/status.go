package cards

import "fmt"

// Review statuses (design §4.5).
const (
	Unreviewed   = "unreviewed"
	Confirmed    = "confirmed"
	Rejected     = "rejected"
	Asked        = "asked"
	NeedsRecheck = "needs_recheck"
	Orphaned     = "orphaned"
	// AutoConfirmed (코드로 확인됨, 자동 — atlas.md §9-2·§9-5, 결정 14): a fact, quote
	// or test claim whose evidence the machine checked (ClassifyForm,
	// autoConfirms). Not a person's confirmation: it is out of the review
	// queue, and re-anchoring sends it to needs_recheck when its evidence changes.
	AutoConfirmed = "auto_confirmed"
)

// transitions is the §4.5 state machine:
//
//	unreviewed → confirmed | rejected | asked | auto_confirmed (stored checked by the machine)
//	auto_confirmed → confirmed | rejected | asked | needs_recheck (a person judged it, or its evidence changed)
//	asked      → confirmed | rejected        (the answer came back)
//	confirmed  → needs_recheck               (re-anchoring found a change)
//	needs_recheck → confirmed | rejected
//	any        → orphaned                    (evidence gone)
//
// Self transitions, and leaving rejected or orphaned, are errors.
var transitions = map[string][]string{
	Unreviewed:    {Confirmed, Rejected, Asked, AutoConfirmed},
	AutoConfirmed: {Confirmed, Rejected, Asked, NeedsRecheck},
	Asked:         {Confirmed, Rejected},
	Confirmed:     {NeedsRecheck},
	NeedsRecheck:  {Confirmed, Rejected},
	Rejected:      {},
	Orphaned:      {},
}

// ErrTransition wraps an invalid status change.
type ErrTransition struct{ From, To string }

func (e ErrTransition) Error() string {
	return fmt.Sprintf("cannot change status from %s to %s", e.From, e.To)
}

// Transition checks a status change (nil when allowed).
func Transition(from, to string) error {
	allowed, ok := transitions[from]
	if !ok {
		return fmt.Errorf("unknown status %q", from)
	}
	if _, ok := transitions[to]; !ok {
		return fmt.Errorf("unknown status %q", to)
	}
	if to == Orphaned && from != Orphaned {
		return nil
	}
	for _, s := range allowed {
		if s == to {
			return nil
		}
	}
	return ErrTransition{From: from, To: to}
}

// Review verdicts (reviews.verdict). unsure is recorded without a status
// change. undo takes back the last verdict (confirmed / rejected / asked)
// while the claim is still in the status it set: the claim returns to the
// status before it (reviews.from_status — unreviewed, asked or
// needs_recheck). It is not a state-machine transition: it reverts one.
const (
	VerdictConfirmed = "confirmed"
	VerdictRejected  = "rejected"
	VerdictAsked     = "asked"
	VerdictUnsure    = "unsure"
	VerdictUndo      = "undo"
)

// cardStatus aggregates claim statuses into the card's: rejected claims are
// ignored (all rejected → rejected); then the first present of
// needs_recheck, orphaned, unreviewed, asked; else confirmed when a person
// confirmed a claim. auto_confirmed claims are not a person's confirmation:
// a card with nothing else is unreviewed. No claims → unreviewed.
func cardStatus(claims []string) string {
	present := map[string]bool{}
	kept := 0
	for _, s := range claims {
		if s != Rejected {
			present[s] = true
			kept++
		}
	}
	if len(claims) > 0 && kept == 0 {
		return Rejected
	}
	for _, s := range []string{NeedsRecheck, Orphaned, Unreviewed, Asked} {
		if present[s] {
			return s
		}
	}
	if !present[Confirmed] {
		return Unreviewed
	}
	return Confirmed
}
