package review

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/cards"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
)

// Explanation says, in business words, what a review row is about (오늘의
// 확인할 것 · 지식 › 확인할 것 · 카드 상세 머리): a title, what differs
// (two evidence quotes, before → now, or the kind of evidence), why it
// matters and which verdict of the card detail to pick.
type Explanation struct {
	Title  string `json:"title"`
	What   string `json:"what"`
	Why    string `json:"why"`
	Action string `json:"action"`
}

// Verdict guides, in the verdict words of atlas.md §9-2 ([맞아요] [틀려요] ⋯
// 고쳐서 맞아요): catalog keys, Explain puts them in the server language.
const (
	ActionConflict   = "review.action.conflict"
	ActionRecheck    = "review.action.recheck"
	ActionUnreviewed = "review.action.unreviewed"
)

// Explain builds the explanation of a recheck, conflict or unreviewed item.
func Explain(it Item) Explanation {
	ex := Explanation{Title: PlainTitle(it.Card.Kind, it.Card.Title)}
	switch it.Tab {
	case TabConflicts:
		ex.What, ex.Why = conflictWhat(it.Conflicts), conflictWhy(it.Conflicts)
		ex.Action = i18n.T(ActionConflict)
	case TabRecheck:
		ex.What, ex.Why = recheckWhat(it.Recheck), recheckWhy(it.Recheck)
		ex.Action = i18n.T(ActionRecheck)
	default:
		grade := it.Card.Grade
		if it.Claim != nil {
			grade = it.Claim.Grade
		}
		word, why := "", i18n.T("review.unreviewed.unknown")
		if k, ok := gradeKey[grade]; ok {
			word, why = i18n.T("review.grade."+k), i18n.T("review.unreviewed."+k)
		}
		ex.What, ex.Why = i18n.T("review.grade.what", word), why
		ex.Action = i18n.T(ActionUnreviewed)
	}
	return ex
}

// gradeKey: the catalog word of an evidence grade (review.grade.* · review.unreviewed.*).
var gradeKey = map[string]string{evidence.GradeCode: "code", evidence.GradeDoc: "doc", evidence.GradeInferred: "inferred", evidence.GradeUnknown: "unknown"}

var recheckWhyKey = map[string]string{
	cards.ReasonSpanChanged:      "review.recheck.span",
	cards.ReasonDocChanged:       "review.recheck.doc",
	cards.ReasonGradeDropped:     "review.recheck.grade",
	cards.ReasonEvidenceOrphaned: "review.recheck.ev_orphaned",
	cards.ReasonOrphaned:         "review.recheck.orphaned",
}

func recheckWhy(ev *Recheck) string {
	if ev != nil {
		if k, ok := recheckWhyKey[ev.Reason]; ok {
			return i18n.T(k)
		}
	}
	return i18n.T("review.recheck.default")
}

// recheckWhat: the first removed and added line of the diff ("이전 「…」 → 지금 「…」").
func recheckWhat(ev *Recheck) string {
	if ev == nil {
		return SectionTitleOf(SecChanged)
	}
	var before, after string
	for _, line := range strings.Split(ev.Diff, "\n") {
		text := strings.TrimSpace(line[min(2, len(line)):])
		if text == "" {
			continue
		}
		switch {
		case before == "" && strings.HasPrefix(line, "- "):
			before = text
		case after == "" && strings.HasPrefix(line, "+ "):
			after = text
		}
	}
	switch {
	case before != "" && after != "":
		return i18n.T("review.what.diff", quoteShort(before), quoteShort(after))
	case after != "":
		return i18n.T("review.what.new", quoteShort(after))
	case before != "":
		return i18n.T("review.what.gone", quoteShort(before))
	case ev.BeforeRef != "" || ev.AfterRef != "":
		return i18n.T("review.what.diff", or(short(ev.BeforeRef), "—"), or(short(ev.AfterRef), "—"))
	}
	return SectionTitleOf(SecChanged)
}

func short(ref string) string { return ref[:min(7, len(ref))] }

// conflictWhat: "코드 memoWrite.ts:12 「…」 ↔ PR #3422 「…」" — the code side
// first, then the first other side.
func conflictWhat(sides []ConflictSide) string {
	a, b := conflictPair(sides)
	if a == nil {
		return i18n.T("review.what.differ")
	}
	left := sideText(*a)
	if b == nil {
		return left
	}
	return left + " ↔ " + sideText(*b)
}

// conflictWhy: what the other side lacks / says instead ("PR #3422 엔 3 이 없고 13020·930 이 있어요").
func conflictWhy(sides []ConflictSide) string {
	a, b := conflictPair(sides)
	if a == nil || b == nil {
		return i18n.T("review.conflict.why")
	}
	missing := plainLiterals(b.Missing, 2)
	others := plainLiterals(b.OtherNumbers, 3)
	where := sideKindWord(*b)
	switch {
	case len(missing) > 0 && len(others) > 0:
		return i18n.T("review.why.missing_others", where, objectList(missing), objectList(others))
	case len(missing) > 0:
		return i18n.T("review.why.missing", where, objectList(missing))
	case len(others) > 0:
		return i18n.T("review.why.others", where, objectList(others))
	}
	return i18n.T("review.conflict.why")
}

// objectList joins literals with "·" (Korean: and adds 이/가).
func objectList(items []string) string {
	s := strings.Join(items, "·")
	if !korean() {
		return s
	}
	return s + josa(s, "이", "가")
}

// conflictPair: the code side and the first non-code side (else the first two).
func conflictPair(sides []ConflictSide) (*ConflictSide, *ConflictSide) {
	var code, other *ConflictSide
	for i := range sides {
		if sides[i].Location.Kind == evidence.KindCodeSpan {
			if code == nil {
				code = &sides[i]
			}
		} else if other == nil {
			other = &sides[i]
		}
	}
	switch {
	case code != nil:
		return code, other
	case len(sides) >= 2:
		return &sides[0], &sides[1]
	case len(sides) == 1:
		return &sides[0], nil
	}
	return nil, nil
}

// sideKindWord names an evidence's source in a word.
func sideKindWord(s ConflictSide) string {
	switch s.Location.Kind {
	case evidence.KindCodeSpan:
		return i18n.T("review.side.code")
	case evidence.KindCommit:
		return i18n.T("review.side.commit")
	case evidence.KindPR, evidence.KindPRComment:
		return i18n.T("review.side.pr")
	case evidence.KindIssue, evidence.KindIssueComment:
		return i18n.T("review.side.ticket")
	case evidence.KindSlackThread:
		return i18n.T("review.side.chat")
	case evidence.KindHuman:
		return i18n.T("review.side.human")
	}
	return i18n.T("review.side.doc")
}

var (
	reCodeLabel = regexp.MustCompile(`([^/]+):(\d+)-(\d+)(@\w+)?$`)
	rePRNumber  = regexp.MustCompile(`#(\d+)$`)
)

// plainLiterals: the literals a person reads (numbers, words) — code
// expressions and names are left to the quotes — at most n.
func plainLiterals(list []string, n int) []string {
	var out []string
	for _, l := range bare(list, 0) {
		if LooksLikeCode(l) || strings.ContainsAny(l, "()[]{}") {
			continue
		}
		out = append(out, l)
		if len(out) == n {
			break
		}
	}
	return out
}

// sideText: "<where> 「<the line that holds the claim's literal>」".
func sideText(s ConflictSide) string {
	line, idx := pickLine(s)
	where := s.Location.Label
	if s.Location.Kind == evidence.KindCodeSpan {
		if m := reCodeLabel.FindStringSubmatch(where); m != nil {
			start, _ := strconv.Atoi(m[2])
			where = i18n.T("review.where.code", m[1], start+idx)
		}
	} else if k := sideKindWord(s); strings.HasPrefix(where, s.Location.Kind+" ") {
		where = k // no better label than the kind and an id
	} else if isPR(s.Location.Kind) && rePRNumber.MatchString(where) {
		where = "PR #" + rePRNumber.FindStringSubmatch(where)[1]
	} else if !strings.HasPrefix(where, k) && sideIsNamed(s.Location.Kind) {
		where = k + " " + where
	}
	where = clipText(where, 40)
	if line == "" {
		return where
	}
	return where + " " + quoteShort(line)
}

// pickLine: the quote line holding a matched literal (code literals first,
// comment-only lines last), with its index in the quote.
func pickLine(s ConflictSide) (string, int) {
	lines := strings.Split(s.Quote, "\n")
	lits := bare(s.Matched, 0)
	best, bestIdx, bestScore := "", 0, -1
	for i, raw := range lines {
		line := cleanLine(raw)
		if line == "" {
			continue
		}
		score := 0
		for j, lit := range lits {
			if strings.Contains(line, lit) {
				score += len(lits) - j + 1
			}
		}
		if isCommentLine(raw) {
			score--
		}
		if score > bestScore {
			best, bestIdx, bestScore = line, i, score
		}
	}
	return best, bestIdx
}

func isCommentLine(s string) bool {
	t := strings.TrimSpace(s)
	return strings.HasPrefix(t, "//") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "#")
}

// cleanLine trims list / table / comment marks.
func cleanLine(s string) string {
	t := strings.TrimSpace(s)
	for _, p := range []string{"/**", "/*", "*/", "//", "*", "- ", "|", "#"} {
		t = strings.TrimSpace(strings.TrimPrefix(t, p))
	}
	t = strings.TrimSpace(strings.TrimSuffix(t, "*/"))
	return oneLine(strings.Trim(t, "|"))
}

// bare strips the claim-literal quotes / backticks (`X` 'X' → X), at most n (0 = all).
func bare(list []string, n int) []string {
	var out []string
	for _, l := range list {
		l = strings.Trim(l, "`'\"「」")
		if l == "" {
			continue
		}
		out = append(out, l)
		if n > 0 && len(out) == n {
			break
		}
	}
	return out
}

func isPR(kind string) bool { return kind == evidence.KindPR || kind == evidence.KindPRComment }

// sideIsNamed: a source whose word goes before its label (not a document,
// whose label is already its name).
func sideIsNamed(kind string) bool {
	switch kind {
	case evidence.KindCodeSpan, evidence.KindCommit, evidence.KindPR, evidence.KindPRComment,
		evidence.KindIssue, evidence.KindIssueComment, evidence.KindSlackThread, evidence.KindHuman:
		return true
	}
	return false
}

func quoteShort(s string) string { return "「" + clipText(oneLine(s), 40) + "」" }
