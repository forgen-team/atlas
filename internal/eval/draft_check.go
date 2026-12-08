package eval

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
)

// Limits of one material sent to the model [추정 — 첫 실측 뒤 조정].
const (
	maxBodyRunes     = 8000
	maxReplyRunes    = 1500 // per reply
	maxMaterialRunes = 14000
	maxChangedFiles  = 40
	minQuoteRunes    = 8
)

// material is one candidate as sent: its text (what quotes are checked
// against) and the files its change touched (impact items only).
type material struct {
	candidate
	Text    string
	Changed []string
}

// loadMaterial reads the candidate's replies and, for a PR, the files it
// changed: the merge commit's files when history has them, and the paths of
// inline review comments. Paths are "repo:path" when the PR names its repo.
func loadMaterial(ctx context.Context, db *sql.DB, c candidate) (material, error) {
	m := material{candidate: c}
	var b strings.Builder
	fmt.Fprintf(&b, "제목: %s\n\n%s", c.Title, truncRunes(c.Body, maxBodyRunes))
	rows, err := db.QueryContext(ctx, `SELECT COALESCE(author, ''), body, meta_json FROM raw_items
		WHERE source_id = ? AND parent_external_id = ? AND id <> ? AND kind IN (`+placeholders(len(childKinds))+`)
		ORDER BY COALESCE(created_at, ''), rowid`, append([]any{c.SourceID, c.ExternalID, c.ID}, anyStrings(childKinds)...)...)
	if err != nil {
		return m, fmt.Errorf("eval: draft replies: %w", err)
	}
	defer rows.Close()
	files := map[string]bool{}
	for rows.Next() {
		var author, body, meta string
		if err := rows.Scan(&author, &body, &meta); err != nil {
			return m, err
		}
		if utf8.RuneCountInString(b.String()) < maxMaterialRunes {
			fmt.Fprintf(&b, "\n\n--- 댓글 (%s)\n%s", author, truncRunes(body, maxReplyRunes))
		}
		if p := inlinePath(meta); p != "" {
			files[p] = true
		}
	}
	if err := rows.Err(); err != nil {
		return m, err
	}
	m.Text = truncRunes(b.String(), maxMaterialRunes)
	if c.Kind == DraftKindPR {
		m.Changed, err = changedFiles(ctx, db, c, files)
	}
	return m, err
}

// inlinePath is the file an inline review comment sits on ("" = not inline).
func inlinePath(meta string) string {
	var m struct {
		Inline *struct {
			Path string `json:"path"`
		} `json:"inline"`
	}
	if json.Unmarshal([]byte(meta), &m) != nil || m.Inline == nil {
		return ""
	}
	return m.Inline.Path
}

func changedFiles(ctx context.Context, db *sql.DB, c candidate, inline map[string]bool) ([]string, error) {
	paths := map[string]bool{}
	for p := range inline {
		paths[p] = true
	}
	if sha, _ := c.Meta["merge_commit"].(string); len(sha) >= 7 {
		rows, err := db.QueryContext(ctx, `SELECT DISTINCT path FROM commit_files WHERE sha LIKE ? LIMIT ?`, sha+"%", maxChangedFiles)
		if err != nil {
			return nil, fmt.Errorf("eval: draft changed files: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var p string
			if err := rows.Scan(&p); err != nil {
				return nil, err
			}
			paths[p] = true
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	repo, _ := c.Meta["repo"].(string)
	out := make([]string, 0, len(paths))
	for p := range paths {
		if repo != "" {
			p = repo + ":" + p
		}
		out = append(out, p)
	}
	sort.Strings(out)
	if len(out) > maxChangedFiles {
		out = out[:maxChangedFiles]
	}
	return out, nil
}

// draftSystem is the fixed instruction of every draft call: one English
// template, {language} and the example questions filled per language
// (draftFrags). Input labels are quoted as draftUser writes them.
const draftSystem = `You write evaluation questions for a software company: questions a newcomer would ask a senior about what someone 2–3 years in would know.
Read only the single material below and write only questions whose answer is written in that material as it is. At most 2; 0 if the material is not enough.

Types (type):
- flow: system flow and processing order ({flow_example})
- policy: policies, rules, conditions ({policy_example})
- history: reasons and background of a decision ({history_example})
- owner: who was in charge or decided (only when the material names the person as evidence)
- impact: what is affected when it changes — only when a "바뀐 파일" (changed files) list is given. change is one file to change and breaks is one or more files that must change with it, both copied letter for letter from that list.
Do not write trap questions the material cannot answer.

Rules:
- question: name the subject (feature, screen, API or field name) with no material number, title or pointer such as "this PR" or "this document", so it makes sense on its own.
- expected: the gist of the answer in one or two sentences. Add nothing that is not in the material. Numbers and identifiers exactly as written in the material.
- quotes: 1–3 excerpts of the material that support expected. Copy them without changing a single character (at least 8 characters each), in the material's own language.
- answerable: always true.
{language}

Answer with one JSON object only:
{"questions":[{"type":"policy","question":"…","expected":"…","quotes":["…"],"answerable":true,"change":[],"breaks":[]}]}`

// draftFrags are the per-language example questions of draftSystem.
var draftFrags = []string{
	"flow_example", `"what happens, in what order, when A is done?"`, `"A 하면 어떤 순서로 처리되나"`,
	"policy_example", `"what happens under condition X?"`, `"○○ 조건이면 어떻게 되나"`,
	"history_example", `"why was X done this way?"`, `"○○ 은 왜 이렇게 했나"`,
}

func draftSystemFor(l outlang.Lang) string { return l.Fill(draftSystem, draftFrags...) }

func draftUser(m material) string {
	var b strings.Builder
	fmt.Fprintf(&b, "자료 종류: %s\n위치: %s\n", m.Kind, m.Ref())
	if len(m.Changed) > 0 {
		fmt.Fprintf(&b, "바뀐 파일:\n- %s\n", strings.Join(m.Changed, "\n- "))
	}
	b.WriteString("\n=== 자료 ===\n")
	b.WriteString(m.Text)
	return b.String()
}

// drafted is one question as the model writes it.
type drafted struct {
	Type       string   `json:"type"`
	Question   string   `json:"question"`
	Expected   string   `json:"expected"`
	Quotes     []string `json:"quotes"`
	Answerable *bool    `json:"answerable"`
	Change     []string `json:"change"`
	Breaks     []string `json:"breaks"`
}

// Reasons a drafted question is thrown away.
const (
	RejectNoJSON     = "no_json"         // the answer held no {questions:[…]}
	RejectType       = "bad_type"        // trap or unknown type
	RejectNoQuote    = "no_quote"        // no verbatim excerpt given
	RejectQuote      = "quote_not_found" // an excerpt is not in the material
	RejectLiteral    = "literal_missing" // a number or identifier of expected is not in the material
	RejectImpact     = "impact_files"    // change/breaks not taken from the changed files
	RejectInvalid    = "invalid"         // fails the item rules (empty question, …)
	RejectNotAnswer  = "not_answerable"  // the model marked it unanswerable
	RejectDuplicate  = "duplicate"       // same type and question already there
	draftNoteFormat  = "자동 초안 · 출처 %s %s · 사람 확인 전"
	draftNoteMarker  = "자동 초안 · 출처 "
	draftNoteTrailer = " · 사람 확인 전"
)

func parseDrafted(text string) ([]drafted, error) {
	out, err := llm.DecodeJSON[struct {
		Questions []drafted `json:"questions"`
	}](text)
	if err != nil {
		return nil, err
	}
	return out.Questions, nil
}

// ground turns one drafted question into an item, or says why it is thrown
// away: the type must be one a source can answer, every quote must occur in
// the material, every number and identifier of the expected answer must too,
// and an impact item must take change/breaks from the PR's changed files.
func ground(m material, d drafted) (Item, string) {
	if d.Answerable != nil && !*d.Answerable {
		return Item{}, RejectNotAnswer
	}
	switch d.Type {
	case TypeFlow, TypePolicy, TypeHistory, TypeOwner, TypeImpact:
	default:
		return Item{}, RejectType
	}
	if reason := checkQuotes(m.Text, d.Quotes); reason != "" {
		return Item{}, reason
	}
	if !literalsIn(m.Text, d.Expected) {
		return Item{}, RejectLiteral
	}
	if d.Type == TypeImpact && !impactFromChanged(m.Changed, d.Change, d.Breaks) {
		return Item{}, RejectImpact
	}
	it := Item{Type: d.Type, Question: d.Question, Expected: d.Expected, Refs: []string{m.Ref()}, Answerable: true,
		Change: d.Change, Breaks: d.Breaks, Note: fmt.Sprintf(draftNoteFormat, m.Kind, m.Ref())}
	if err := it.Normalize(); err != nil {
		return Item{}, RejectInvalid
	}
	return it, ""
}

func checkQuotes(text string, quotes []string) string {
	n := 0
	for _, q := range quotes {
		if strings.TrimSpace(q) == "" {
			continue
		}
		if utf8.RuneCountInString(strings.TrimSpace(q)) < minQuoteRunes || !evidence.QuoteIn(text, q) {
			return RejectQuote
		}
		n++
	}
	if n == 0 {
		return RejectNoQuote
	}
	return ""
}

// literalsIn: identifiers, code and quoted strings must occur in the text;
// numbers must occur as the same value (1,000 = 1000).
func literalsIn(text, expected string) bool {
	nums := map[string]bool{}
	for _, l := range evidence.ExtractNumbers(text) {
		nums[l.Norm] = true
	}
	flat := strings.Join(strings.Fields(text), " ")
	for _, l := range evidence.ExtractLiterals(expected) {
		if l.Kind == evidence.LitNumber {
			if !nums[l.Norm] {
				return false
			}
			continue
		}
		if !strings.Contains(flat, l.Norm) {
			return false
		}
	}
	return true
}

func impactFromChanged(changed, change, breaks []string) bool {
	if len(changed) == 0 || len(change) == 0 || len(breaks) == 0 {
		return false
	}
	in := map[string]bool{}
	for _, p := range changed {
		in[p] = true
	}
	for _, p := range append(append([]string{}, change...), breaks...) {
		if !in[strings.TrimSpace(p)] {
			return false
		}
	}
	for _, c := range change {
		for _, b := range breaks {
			if strings.TrimSpace(c) == strings.TrimSpace(b) {
				return false
			}
		}
	}
	return true
}

func truncRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "\n…(생략)"
}
