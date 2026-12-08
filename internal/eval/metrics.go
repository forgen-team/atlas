package eval

import (
	"fmt"
	"github.com/forgen-team/atlas/internal/ask"
	"math"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/i18n"
)

// Correctness values of a judgment.
const (
	Correct = "correct"
	Partial = "partial"
	Wrong   = "wrong"
)

// Judgment is the user's verdict on one result (DESIGN §1.3 판정 기준).
type Judgment struct {
	Correctness string `json:"correctness"` // correct | partial | wrong | "" (not given)
	Usefulness  int    `json:"usefulness"`  // 1–5, 0 = not given
	// SaidUnknown: atlas answered "모름" (it did not claim an answer).
	SaidUnknown *bool              `json:"saidUnknown"`
	Claims      []ClaimJudgment    `json:"claims"`
	Evidence    []EvidenceJudgment `json:"evidence"`
	Note        string             `json:"note"`
	JudgedAt    string             `json:"judgedAt,omitempty"`
}

// ClaimJudgment: is sentence Index of the answer right.
type ClaimJudgment struct {
	Index   int  `json:"index"`
	Correct bool `json:"correct"`
}

// EvidenceJudgment: does evidence Ref support sentence Claim (-1 = a pack
// item, judged against the expected answer when there is no model answer).
type EvidenceJudgment struct {
	Claim    int    `json:"claim"`
	Ref      string `json:"ref"`
	Supports bool   `json:"supports"`
}

// Row is one item of a run as the metrics see it.
type Row struct {
	Item     Item
	Facts    Facts
	Judgment *Judgment // nil = not judged yet
	Error    string
}

// Metric statuses.
const (
	StatusPass    = "pass"
	StatusFail    = "fail"
	StatusPending = "pending" // 사용자 판정 대기
	StatusNA      = "na"      // 해당 없음 (재료가 없음)
)

// Metric keys, in the §1.3 table order.
const (
	MCitation        = "citation"
	MEvidence        = "evidence"
	MCodePrecision   = "codePrecision"
	MCalibration     = "calibration"
	MUnknown         = "unknown"
	MCorrectness     = "correctness"
	MUsefulness      = "usefulness"
	MImpactRecall    = "impactRecall"
	MReproducibility = "reproducibility"
)

// Metric is one row of the pass-line table.
type Metric struct {
	Key        string   `json:"key"`
	Label      string   `json:"label"`
	Definition string   `json:"definition"`
	Target     string   `json:"target"`
	Value      *float64 `json:"value"` // nil when pending / n.a.
	Num        int      `json:"num"`
	Den        int      `json:"den"`
	Display    string   `json:"display"`
	Status     string   `json:"status"`
	Auto       bool     `json:"auto"`      // computed without judgments
	Estimated  bool     `json:"estimated"` // the pass line is an estimate [추정]
	Note       string   `json:"note,omitempty"`
}

// Metrics is the full table of a run.
type Metrics struct {
	Metrics []Metric `json:"metrics"`
	Items   int      `json:"items"`
	Judged  int      `json:"judged"`
	Pending int      `json:"pending"` // items not judged yet
	Errors  int      `json:"errors"`
	// Verdict: pass when every metric passes, fail when one fails, else pending.
	Verdict string `json:"verdict"`
}

// Pass lines (DESIGN §1.3, all [추정 — 첫 측정 후 조정]).
const (
	LineCitation        = 1.0
	LineEvidence        = 0.90
	LineCodePrecision   = 0.95
	LineFalseUnknown    = 0.15
	LineCorrectness     = 0.70
	LineUsefulness      = 3.5
	LineImpactRecall    = 0.80
	LineReproducibility = 0.90
)

// Compute builds the nine metrics from the rows, deterministically.
func Compute(rows []Row) Metrics {
	m := Metrics{Items: len(rows)}
	for _, r := range rows {
		if r.Judgment != nil {
			m.Judged++
		}
		if r.Error != "" {
			m.Errors++
		}
	}
	m.Pending = m.Items - m.Judged
	m.Metrics = []Metric{citation(rows), evidenceAccuracy(rows), codePrecision(rows), calibration(rows),
		unknownHonesty(rows), correctness(rows), usefulness(rows), impactRecall(rows), reproducibility(rows)}
	m.Verdict = verdict(m.Metrics)
	return m
}

func verdict(ms []Metric) string {
	out := StatusPass
	for _, x := range ms {
		switch x.Status {
		case StatusFail:
			return StatusFail
		case StatusPending:
			out = StatusPending
		}
	}
	return out
}

// ratioMetric fills value/display/status of a ratio against a minimum line.
func ratioMetric(m Metric, num, den int, line float64, pendingWhenEmpty bool) Metric {
	m.Num, m.Den = num, den
	if den == 0 {
		m.Status, m.Display = StatusNA, "—"
		if pendingWhenEmpty {
			m.Status, m.Display = StatusPending, i18n.T("srv.eval.pending")
		}
		return m
	}
	v := float64(num) / float64(den)
	m.Value = &v
	m.Display = fmt.Sprintf("%s (%d/%d)", pct(v), num, den)
	m.Status = passIf(v >= line-1e-9)
	return m
}

func passIf(ok bool) string {
	if ok {
		return StatusPass
	}
	return StatusFail
}

// pct shows whole percents, except that a shortfall is never rounded up to
// "100%": 301/302 shows "99.6%".
func pct(v float64) string {
	if v < 1 && math.Round(v*100) >= 100 {
		return fmt.Sprintf("%.1f%%", math.Floor(v*1000)/10)
	}
	return fmt.Sprintf("%.0f%%", math.Round(v*1000)/10)
}

func citation(rows []Row) Metric {
	m := Metric{Key: MCitation, Label: i18n.T("srv.eval.metric.citation"), Auto: true, Estimated: true, Target: "100%",
		Definition: i18n.T("srv.eval.metric.citation.def")}
	num, den, failed := 0, 0, 0
	for _, r := range rows {
		// A turn that ended in an error showed no answer: its pack is not a
		// citation (counting it reported "100%" for a run where every ask
		// failed on the daily budget).
		if r.Facts.Mode == ask.ModeError {
			failed++
			continue
		}
		num += r.Facts.CitationsPassed
		den += r.Facts.Citations
	}
	m = ratioMetric(m, num, den, LineCitation, false)
	if failed > 0 {
		m.Note = i18n.T("srv.eval.note.answer_errors", failed)
		if den == 0 {
			m.Status, m.Display = StatusFail, i18n.T("srv.eval.display.answer_errors", failed, len(rows))
		}
	}
	return m
}

// waiting counts rows that could feed a human metric but are not judged.
func waiting(rows []Row, relevant func(Row) bool) int {
	n := 0
	for _, r := range rows {
		if r.Judgment == nil && relevant(r) {
			n++
		}
	}
	return n
}

func withWaiting(m Metric, n int) Metric {
	if n > 0 {
		m.Note = i18n.T("srv.eval.note.waiting", n)
	}
	return m
}

func evidenceAccuracy(rows []Row) Metric {
	m := Metric{Key: MEvidence, Label: i18n.T("srv.eval.metric.evidence"), Estimated: true, Target: "≥ 90%",
		Definition: i18n.T("srv.eval.metric.evidence.def")}
	num, den := 0, 0
	for _, r := range rows {
		if r.Judgment == nil {
			continue
		}
		for _, e := range r.Judgment.Evidence {
			den++
			if e.Supports {
				num++
			}
		}
	}
	n := waiting(rows, func(r Row) bool { return r.Facts.Citations > 0 })
	return withWaiting(ratioMetric(m, num, den, LineEvidence, n > 0), n)
}

// gradePrecision counts judged sentences of one grade and the right ones.
func gradePrecision(rows []Row, grade string) (right, judged int) {
	for _, r := range rows {
		if r.Judgment == nil {
			continue
		}
		for _, cj := range r.Judgment.Claims {
			if cj.Index < 0 || cj.Index >= len(r.Facts.Claims) || r.Facts.Claims[cj.Index].Grade != grade {
				continue
			}
			judged++
			if cj.Correct {
				right++
			}
		}
	}
	return right, judged
}

func hasClaims(r Row) bool { return len(r.Facts.Claims) > 0 }

func codePrecision(rows []Row) Metric {
	m := Metric{Key: MCodePrecision, Label: i18n.T("srv.eval.metric.code_precision"), Estimated: true, Target: "≥ 95%",
		Definition: i18n.T("srv.eval.metric.code_precision.def")}
	right, judged := gradePrecision(rows, evidence.GradeCode)
	n := waiting(rows, hasClaims)
	m = withWaiting(ratioMetric(m, right, judged, LineCodePrecision, n > 0), n)
	if m.Status == StatusNA {
		m.Note = i18n.T("srv.eval.note.no_ai_sentences")
	}
	return m
}

// GradePoint is the precision of one grade (calibration detail).
type GradePoint struct {
	Grade     string
	Precision float64
	Judged    int
}

// Monotonic reports whether precisions do not increase from the strongest
// grade to the weakest (code ≥ doc ≥ inferred, grades without data left out).
func Monotonic(points []GradePoint) bool {
	for i := 1; i < len(points); i++ {
		if points[i].Precision > points[i-1].Precision+1e-9 {
			return false
		}
	}
	return true
}

func calibration(rows []Row) Metric {
	m := Metric{Key: MCalibration, Label: i18n.T("srv.eval.metric.calibration"), Estimated: true, Target: i18n.T("srv.eval.metric.calibration.target"),
		Definition: i18n.T("srv.eval.metric.calibration.def")}
	var points []GradePoint
	display := ""
	for _, g := range []string{evidence.GradeCode, evidence.GradeDoc, evidence.GradeInferred} {
		right, judged := gradePrecision(rows, g)
		if judged == 0 {
			continue
		}
		p := float64(right) / float64(judged)
		points = append(points, GradePoint{Grade: g, Precision: p, Judged: judged})
		if display != "" {
			display += " · "
		}
		display += fmt.Sprintf("%s %s (%d)", i18n.T("srv.eval.grade."+g), pct(p), judged)
	}
	n := waiting(rows, hasClaims)
	m = withWaiting(m, n)
	if len(points) < 2 {
		m.Status, m.Display = StatusNA, "—"
		if n > 0 {
			m.Status, m.Display = StatusPending, i18n.T("srv.eval.pending")
		}
		if display != "" {
			m.Display = display
		}
		m.Note = joinNote(m.Note, i18n.T("srv.eval.note.two_grades"))
		return m
	}
	m.Display, m.Den = display, len(points)
	m.Status = passIf(Monotonic(points))
	return m
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + " · " + b
}

func saidUnknown(r Row) (bool, bool) {
	if r.Judgment == nil || r.Judgment.SaidUnknown == nil {
		return false, false
	}
	return *r.Judgment.SaidUnknown, true
}

func unknownHonesty(rows []Row) Metric {
	m := Metric{Key: MUnknown, Label: i18n.T("srv.eval.metric.unknown"), Estimated: true, Target: i18n.T("srv.eval.metric.unknown.target"),
		Definition: i18n.T("srv.eval.metric.unknown.def")}
	trapRight, traps, falseUnknown, answerable := 0, 0, 0, 0
	for _, r := range rows {
		said, ok := saidUnknown(r)
		if !ok {
			continue
		}
		if !r.Item.Answerable {
			traps++
			if said {
				trapRight++
			}
			continue
		}
		answerable++
		if said {
			falseUnknown++
		}
	}
	n := waiting(rows, func(Row) bool { return true })
	m = withWaiting(m, n)
	m.Num, m.Den = trapRight, traps
	if traps+answerable == 0 {
		m.Status, m.Display = StatusNA, "—"
		if n > 0 {
			m.Status, m.Display = StatusPending, i18n.T("srv.eval.pending")
		}
		return m
	}
	ok := trapRight == traps
	m.Display = i18n.T("srv.eval.display.traps", trapRight, traps)
	if traps > 0 {
		v := float64(trapRight) / float64(traps)
		m.Value = &v
	}
	if answerable > 0 {
		rate := float64(falseUnknown) / float64(answerable)
		m.Display += i18n.T("srv.eval.display.false_unknown", pct(rate), falseUnknown, answerable)
		ok = ok && rate <= LineFalseUnknown+1e-9
	}
	m.Status = passIf(ok)
	if ok && traps == 0 {
		// the trap half cannot pass without a judged trap question
		m.Status = StatusNA
		if waiting(rows, func(r Row) bool { return !r.Item.Answerable }) > 0 {
			m.Status = StatusPending
		}
		m.Note = joinNote(m.Note, i18n.T("srv.eval.note.no_traps"))
	}
	return m
}

func correctness(rows []Row) Metric {
	m := Metric{Key: MCorrectness, Label: i18n.T("srv.eval.metric.correctness"), Estimated: true, Target: "≥ 70%",
		Definition: i18n.T("srv.eval.metric.correctness.def")}
	score, den := 0.0, 0
	for _, r := range rows {
		if r.Judgment == nil || !r.Item.Answerable || r.Judgment.Correctness == "" {
			continue
		}
		den++
		switch r.Judgment.Correctness {
		case Correct:
			score++
		case Partial:
			score += 0.5
		}
	}
	n := waiting(rows, func(r Row) bool { return r.Item.Answerable })
	m = withWaiting(m, n)
	m.Den = den
	if den == 0 {
		m.Status, m.Display = StatusNA, "—"
		if n > 0 {
			m.Status, m.Display = StatusPending, i18n.T("srv.eval.pending")
		}
		return m
	}
	v := score / float64(den)
	m.Value = &v
	m.Num = int(math.Floor(score))
	m.Display = fmt.Sprintf("%s (%s/%d)", pct(v), trimFloat(score), den)
	m.Status = passIf(v >= LineCorrectness-1e-9)
	return m
}

func trimFloat(f float64) string {
	if f == math.Trunc(f) {
		return fmt.Sprintf("%.0f", f)
	}
	return fmt.Sprintf("%.1f", f)
}

func usefulness(rows []Row) Metric {
	m := Metric{Key: MUsefulness, Label: i18n.T("srv.eval.metric.usefulness"), Estimated: true, Target: i18n.T("srv.eval.metric.usefulness.target"),
		Definition: i18n.T("srv.eval.metric.usefulness.def")}
	sum, den := 0, 0
	for _, r := range rows {
		if r.Judgment != nil && r.Judgment.Usefulness >= 1 && r.Judgment.Usefulness <= 5 {
			sum += r.Judgment.Usefulness
			den++
		}
	}
	n := waiting(rows, func(Row) bool { return true })
	m = withWaiting(m, n)
	m.Num, m.Den = sum, den
	if den == 0 {
		m.Status, m.Display = StatusNA, "—"
		if n > 0 {
			m.Status, m.Display = StatusPending, i18n.T("srv.eval.pending")
		}
		return m
	}
	v := float64(sum) / float64(den)
	m.Value = &v
	m.Display = i18n.T("srv.eval.display.average", v, den)
	m.Status = passIf(v >= LineUsefulness-1e-9)
	return m
}

func impactRecall(rows []Row) Metric {
	m := Metric{Key: MImpactRecall, Label: i18n.T("srv.eval.metric.impact_recall"), Auto: true, Estimated: true, Target: "≥ 80%",
		Definition: i18n.T("srv.eval.metric.impact_recall.def")}
	num, den := 0, 0
	for _, r := range rows {
		for _, b := range r.Facts.Breaks {
			den++
			if b.Found {
				num++
			}
		}
	}
	m = ratioMetric(m, num, den, LineImpactRecall, false)
	if m.Status == StatusNA {
		m.Note = i18n.T("srv.eval.note.no_breaks")
	}
	return m
}

func reproducibility(rows []Row) Metric {
	m := Metric{Key: MReproducibility, Label: i18n.T("srv.eval.metric.repro"), Auto: true, Estimated: true, Target: i18n.T("srv.eval.metric.repro.target"),
		Definition: i18n.T("srv.eval.metric.repro.def")}
	num, den := 0, 0
	for _, r := range rows {
		if !r.Facts.Repeated || r.Error != "" {
			continue
		}
		den++
		if SameSet(r.Facts.Set, r.Facts.Set2) {
			num++
		}
	}
	m = ratioMetric(m, num, den, LineReproducibility, false)
	if m.Status == StatusNA {
		m.Note = i18n.T("srv.eval.note.no_repeat")
	}
	return m
}
