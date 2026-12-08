package audit

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/policy"
)

// PolicyVersion is the judging version of policySupport. Numbers of
// different versions are not compared.
//   - 1: a candidate counted as backed when any of its specific words —
//     symbol name, constant or column name, error class, value, message —
//     appeared in an outside item, or the policy pass's document check
//     found one there.
//   - 2 (2026-11-30, 엄격판): only the rule's own wording (a message, test
//     title or comment sentence) or a value its condition compares (a code
//     value, a constant value) counts; names never do, the policy pass's
//     matches are not trusted, and common words are left out.
const PolicyVersion = 2

// outsideKinds are the raw items written by people about the work (not code).
var outsideKinds = []string{"issue", "issue_comment", "doc", "slack_msg", "pr", "pr_comment"}

// Probe bases: what of the rule an outside mention says.
const (
	basisPhrase = "문구" // a message, test title or comment sentence of the rule
	basisValue  = "값"  // a value the rule compares or sets
)

// policySample is one checked candidate.
type policySample struct {
	Title    string `json:"title"`
	Probes   int    `json:"probes"`
	Outside  string `json:"outside,omitempty"`  // "kind: probe" of the first outside mention
	Basis    string `json:"basis,omitempty"`    // 문구 | 값 — what the mention says
	RepoDocs bool   `json:"repoDocs,omitempty"` // the policy pass's markdown check found it
}

// probe is one piece of a rule looked for in outside items.
type probe struct {
	text, basis string
}

const probesPerCandidate = 24

// Common-word limits [추정, same idea as the policy pass's backing check]:
// a probe found in more outside items or code files than this says nothing
// about one rule ("관리자에게 문의해 주세요.", "ACTIVE").
const (
	maxProbeItems = 20
	maxProbeFiles = 10
)

// policySupport: share of the top policy candidates whose wording or
// compared values people also wrote down in issues, documents, chat or PR text.
func policySupport(ctx context.Context, e *env) Metric {
	m := Metric{Key: MPolicy, Label: i18n.T("srv.audit.policy.label"), HigherIsBetter: true, Version: PolicyVersion,
		Definition: i18n.T("srv.audit.policy.definition"),
		Condition: i18n.T("srv.audit.policy.condition",
			e.p.PolicyTop, probesPerCandidate, maxProbeUsers, maxProbeItems, maxProbeFiles, PolicyVersion)}
	counts, total, err := outsideCounts(ctx, e.db)
	if err != nil {
		return failed(m, err)
	}
	cands, err := policy.List(ctx, e.db, e.workspaceID, policy.Filter{Kind: policy.KindPolicy, Limit: e.p.PolicyTop})
	if err != nil {
		return failed(m, err)
	}
	if len(cands) == 0 {
		return noData(m, i18n.T("srv.audit.policy.no_cands"))
	}
	var samples []policySample
	hits, repoHits := 0, 0
	byKind, byBasis := map[string]int{}, map[string]int{}
	shared := sharedProbes(cands)
	common := map[string]bool{} // probe → too common (checked once per run)
	for _, c := range cands {
		s := policySample{Title: c.Title}
		for _, d := range c.Docs.Matches {
			if kind, _, ok := strings.Cut(d.Where, ":"); ok && !isOutsideKind(kind) {
				s.RepoDocs = true
			}
		}
		var probes []probe
		for _, p := range candidateProbes(c) {
			if !shared[p.text] {
				probes = append(probes, p)
			}
		}
		s.Probes = len(probes)
		for _, p := range probes {
			if total == 0 {
				break
			}
			kind, n, err := mentioned(ctx, e.db, p.text)
			if err != nil {
				return failed(m, err)
			}
			if kind == "" {
				continue
			}
			isCommon, seen := common[p.text]
			if !seen {
				files, err := codeFiles(ctx, e.db, p.text)
				if err != nil {
					return failed(m, err)
				}
				isCommon = n > maxProbeItems || files > maxProbeFiles
				common[p.text] = isCommon
			}
			if !isCommon {
				s.Outside, s.Basis = kind+": "+p.text, p.basis
				break
			}
		}
		if s.Outside != "" {
			hits++
			kind, _, _ := strings.Cut(s.Outside, ":")
			byKind[kind]++
			byBasis[s.Basis]++
		}
		if s.RepoDocs {
			repoHits++
		}
		samples = append(samples, s)
	}
	extra := map[string]any{"candidates": len(cands), "repoDocs": *ratio(repoHits, len(cands)), "byKind": byKind, "byBasis": byBasis, "outsideItems": counts}
	if total == 0 {
		m = noData(m, i18n.T("srv.audit.policy.no_outside"))
		m.Extra, m.Sample = extra, samples
		return m
	}
	m = okMetric(m, hits, len(cands))
	m.Display += i18n.T("srv.audit.policy.repo_docs", pct(float64(repoHits)/float64(len(cands))))
	m.Extra, m.Sample = extra, samples
	return m
}

// maxProbeUsers: a probe of more of the checked candidates than this is
// shared vocabulary, not evidence for one rule — the same idea as the
// policy pass's shared-constant limit.
const maxProbeUsers = 2

func sharedProbes(cands []policy.Candidate) map[string]bool {
	users := map[string]int{}
	for _, c := range cands {
		for _, p := range candidateProbes(c) {
			users[p.text]++
		}
	}
	out := map[string]bool{}
	for p, n := range users {
		if n > maxProbeUsers {
			out[p] = true
		}
	}
	return out
}

func isOutsideKind(k string) bool {
	for _, x := range outsideKinds {
		if x == k {
			return true
		}
	}
	return false
}

func outsideCounts(ctx context.Context, db *sql.DB) (map[string]int, int, error) {
	rows, err := db.QueryContext(ctx, `SELECT kind, COUNT(*) FROM raw_items GROUP BY kind ORDER BY kind`)
	if err != nil {
		return nil, 0, fmt.Errorf("raw item counts: %w", err)
	}
	defer rows.Close()
	out, total := map[string]int{}, 0
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, 0, err
		}
		if isOutsideKind(k) {
			out[k], total = n, total+n
		}
	}
	return out, total, rows.Err()
}

// candidateProbes are the rule's own wording and compared values — never
// its names (symbol, constant, field, column, error class, function):
// messages first, then values, then test titles and comments.
func candidateProbes(c policy.Candidate) []probe {
	var messages, values, phrases []probe
	seen := map[string]bool{}
	add := func(list *[]probe, text, basis string) {
		if !seen[text] {
			seen[text] = true
			*list = append(*list, probe{text, basis})
		}
	}
	for _, s := range c.Signals {
		for _, p := range rulePhrases(s.Message, true) {
			add(&messages, p, basisPhrase)
		}
	}
	for _, s := range c.Signals {
		for _, v := range signalValues(s) {
			add(&values, v, basisValue)
		}
	}
	for _, s := range c.Signals {
		if s.Kind == policy.SigTest {
			for _, p := range rulePhrases(s.Name, false) {
				add(&phrases, p, basisPhrase)
			}
		}
		for _, p := range rulePhrases(s.Note, false) {
			add(&phrases, p, basisPhrase)
		}
	}
	out := append(append(messages, values...), phrases...)
	if len(out) > probesPerCandidate {
		out = out[:probesPerCandidate]
	}
	return out
}

// phraseBreak splits a message into its literal pieces: template holes,
// lines and sentence ends. Quoted labels stay inside their sentence — a
// label alone ("선택한 쿠폰을 받은 고객") names a screen option, not the rule.
var phraseBreak = regexp.MustCompile("\\$\\{[^}]*\\}|\\n|\\\\n|[.!?](\\s|$)")

const phraseTrim = " \t.,!?:;·…~-*()（）「」『』[]<>\"'`"

// rulePhrases are the pieces of a Korean sentence specific enough to name
// one rule: at least 8 Hangul letters in 3 or more words. With cut, a piece
// of 4 or more words also gives itself without its last word (the ending —
// "…삭제할 수 없습니다" is written "…삭제할 수 없다" or "…삭제할 수 없음").
func rulePhrases(text string, cut bool) []string {
	var out []string
	for _, piece := range phraseBreak.Split(text, -1) {
		piece = strings.Join(strings.Fields(strings.Trim(piece, phraseTrim)), " ")
		if !isPhrase(piece) {
			continue
		}
		out = append(out, piece)
		if words := strings.Fields(piece); cut && len(words) >= 4 {
			if short := strings.Trim(strings.Join(words[:len(words)-1], " "), phraseTrim); isPhrase(short) {
				out = append(out, short)
			}
		}
	}
	return out
}

func isPhrase(p string) bool {
	if n := utf8.RuneCountInString(p); n > 80 || len(strings.Fields(p)) < 3 {
		return false
	}
	hangul := 0
	for _, r := range p {
		if unicode.Is(unicode.Hangul, r) {
			hangul++
		}
	}
	return hangul >= 8
}

// signalValues are the values a signal compares or sets: quoted literals of
// a condition, states of a transition, members and values of a constant.
func signalValues(s policy.Signal) []string {
	var raw []string
	switch s.Kind {
	case policy.SigCondition, policy.SigPermission, policy.SigTransition, policy.SigDateTime:
		for _, l := range s.Literals {
			if len(l) >= 2 && strings.ContainsRune(`'"`+"`", rune(l[0])) && l[len(l)-1] == l[0] {
				raw = append(raw, l[1:len(l)-1])
			}
		}
		raw = append(raw, s.From, s.To)
	case policy.SigConstant, policy.SigSchema:
		raw = append(raw, s.Value)
		for _, part := range s.Parts {
			if _, after, ok := strings.Cut(part, ": "); ok {
				part = after
			}
			raw = append(raw, part)
		}
	}
	var out []string
	for _, v := range raw {
		if v = strings.Trim(strings.TrimSpace(v), "'\"`"); isValue(v) {
			out = append(out, v)
		}
	}
	return out
}

// isValue keeps code values that are not names: a Hangul code word
// ("자기문서미송신", "횟수차감형") or an upper-case constant of 5+ letters
// ("TERMINATE"). camelCase, snake_case, PascalCase (functions, columns,
// error classes), numbers and short tokens are left out.
func isValue(v string) bool {
	if v == "" || utf8.RuneCountInString(v) > 40 {
		return false
	}
	hangul, upper := 0, 0
	for _, r := range v {
		switch {
		case unicode.Is(unicode.Hangul, r):
			hangul++
		case r >= 'A' && r <= 'Z':
			upper++
		case r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}
	switch {
	case hangul > 0:
		return hangul >= 3 && upper == 0
	default:
		return upper >= 5
	}
}

// mentioned returns the kind of the first outside item (by kind, then id)
// that contains p as a whole word, and how many outside items do (counted
// among the first 200 full-text hits).
func mentioned(ctx context.Context, db *sql.DB, p string) (string, int, error) {
	if utf8.RuneCountInString(p) < 3 {
		return "", 0, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT r.kind, COALESCE(r.title,''), r.body FROM raw_items r
		WHERE r.rowid IN (SELECT rowid FROM raw_items_fts WHERE raw_items_fts MATCH ? LIMIT 200)
		AND r.kind IN ('issue','issue_comment','doc','slack_msg','pr','pr_comment') ORDER BY r.kind, r.id`, ftsPhrase(p))
	if err != nil {
		return "", 0, fmt.Errorf("search outside items: %w", err)
	}
	defer rows.Close()
	first, n := "", 0
	for rows.Next() {
		var kind, title, body string
		if err := rows.Scan(&kind, &title, &body); err != nil {
			return "", 0, err
		}
		if wordIn(title+"\n"+body, p) {
			if first == "" {
				first = kind
			}
			n++
		}
	}
	return first, n, rows.Err()
}

// codeFiles counts the code files (latest snapshots) holding p, up to maxProbeFiles+1.
func codeFiles(ctx context.Context, db *sql.DB, p string) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT rowid FROM code_fts WHERE code_fts MATCH ? LIMIT ?)`,
		ftsPhrase(p), maxProbeFiles+1).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("search code: %w", err)
	}
	return n, nil
}

func ftsPhrase(p string) string { return `"` + strings.ReplaceAll(p, `"`, `""`) + `"` }

// wordIn: p occurs with no letter, digit or underscore on either side.
func wordIn(text, p string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], p)
		if j < 0 {
			return false
		}
		a, b := i+j, i+j+len(p)
		before, _ := utf8.DecodeLastRuneInString(text[:a])
		after, _ := utf8.DecodeRuneInString(text[b:])
		if (a == 0 || !isWordRune(before)) && (b == len(text) || !isWordRune(after)) {
			return true
		}
		i = a + 1
	}
}

func isWordRune(r rune) bool {
	return r == '_' || r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

// lastName is the last part of a symbol path (pay.calcDiscount → calcDiscount).
func lastName(sym string) string {
	if i := strings.LastIndexAny(sym, ".#"); i >= 0 {
		return sym[i+1:]
	}
	return sym
}
