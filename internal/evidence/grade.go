package evidence

// Grades (design §4.4), from strongest to weakest.
const (
	GradeCode     = "code"
	GradeDoc      = "doc"
	GradeInferred = "inferred"
	GradeUnknown  = "unknown"
)

var gradeRank = map[string]int{GradeUnknown: 0, GradeInferred: 1, GradeDoc: 2, GradeCode: 3}

// GradeRank orders grades: unknown 0 < inferred 1 < doc 2 < code 3.
func GradeRank(g string) int { return gradeRank[g] }

// MinGrade is the weakest of the grades (a card's grade is its weakest
// claim's); no grades gives unknown.
func MinGrade(grades ...string) string {
	if len(grades) == 0 {
		return GradeUnknown
	}
	out := grades[0]
	for _, g := range grades[1:] {
		if gradeRank[g] < gradeRank[out] {
			out = g
		}
	}
	return out
}

// Tier of an evidence kind for grading.
func tier(kind string) string {
	switch kind {
	case KindCodeSpan:
		return GradeCode
	case KindDocSection, KindIssue, KindIssueComment, KindPR, KindPRComment, KindCommit, KindSlackThread:
		return GradeDoc
	}
	return GradeInferred // metric, human: interpretation
}

// Checked is one evidence of a claim with its literal check.
type Checked struct {
	Kind   string
	State  string
	Verify Verification
	// Quote is the evidence line Verify checked: a quote that shares one
	// plain word of the claim only (WordOnly) is not about the same thing.
	Quote string
}

// GradeClaim computes a claim's grade and conflict flag from its checked
// evidence, deterministically (never from model confidence):
//   - unknown: no evidence left that is not orphaned;
//   - code: every literal of the claim is found in the union of its code_span quotes;
//   - doc: otherwise every literal is found in the union of its document /
//     ticket / PR / commit / Slack quotes, and the evidence does not conflict;
//   - inferred: anything else (no literals to check, failed checks, metric/human).
//
// conflict: a number of the claim is in one quote while another quote that
// is about the same thing (it matches the claim's other literals, if any)
// lacks it and states a different number — e.g. doc "30분" vs code "= 60".
// A quote that shares one plain word of the claim and says no value for it
// (WordOnly: "‘정규화’ 낱말만 같은" document) is an unrelated citation, not
// the other side of a conflict.
func GradeClaim(items []Checked) (grade string, conflict bool) {
	var live []Checked
	for _, it := range items {
		if it.State != StateOrphaned {
			live = append(live, it)
		}
	}
	if len(live) == 0 {
		return GradeUnknown, false
	}
	conflict = hasConflict(live)
	switch {
	case covers(live, GradeCode):
		return GradeCode, conflict
	case !conflict && covers(live, GradeDoc):
		return GradeDoc, conflict
	}
	return GradeInferred, conflict
}

// covers: the claim has literals and each one is found in some quote of the tier.
func covers(items []Checked, t string) bool {
	var found []bool
	for _, it := range items {
		if tier(it.Kind) != t {
			continue
		}
		if found == nil {
			found = make([]bool, len(it.Verify.Literals))
		}
		for i, l := range it.Verify.Literals {
			if i < len(found) && l.Found {
				found[i] = true
			}
		}
	}
	if len(found) == 0 {
		return false
	}
	for _, f := range found {
		if !f {
			return false
		}
	}
	return true
}

func hasConflict(items []Checked) bool {
	for _, a := range items {
		for i, l := range a.Verify.Literals {
			if l.Kind != LitNumber || !l.Found {
				continue
			}
			for _, b := range items {
				if i < len(b.Verify.Literals) && !b.Verify.Literals[i].Found && len(b.Verify.OtherNumbers) > 0 && sameSubject(b.Verify) &&
					!WordOnly(b.Verify, b.Quote) {
					return true
				}
			}
		}
	}
	return false
}

// sameSubject: the quote matches at least one non-number literal of the
// claim, or the claim has none (then being cited for it is enough).
func sameSubject(v Verification) bool {
	others := false
	for _, l := range v.Literals {
		if l.Kind == LitNumber {
			continue
		}
		others = true
		if l.Found {
			return true
		}
	}
	return !others
}
