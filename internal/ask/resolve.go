package ask

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/redact"
	"github.com/forgen-team/atlas/internal/verify"
)

// 근거로 확인 못 한 것 중 코드로 확인할 수 있는 것은 사람에게 묻기 전에 한 번 더 읽는다.
// unknown 이 가리키는 곳(다음에 볼 곳, 빠진 것·질문에 적힌 코드 이름)을 색인에서 찾아
// 아직 근거 묶음에 없던 줄을 더 읽고, 모델에게 그 근거로 답할 수 있는 것만 문장으로
// 쓰게 한다. 그 문장도 같은 검증(verify.Check)을 거쳐야 본문 주장이 되고, 하나라도
// 남으면 그 unknown 은 목록에서 빠진다. 의도·정책·운영 데이터처럼 코드가 답하지 못하는
// 것은 그대로 사람에게 묻는 질문으로 남는다.

// Bounds of the resolving step: at most maxResolveRounds extra model calls
// per answer; a later round only takes what the one before left open for
// code, and only after that round settled something.
const (
	maxResolveRounds   = 5
	maxResolveUnknowns = 12   // unknowns tried per round
	maxResolveTargets  = 6    // code names read per unknown
	maxResolveItems    = 144  // code spans added to the pack per round (maxResolveUnknowns × maxUnknownItems)
	maxResolveLines    = 3000 // lines added per round
	maxUnknownItems    = 24   // code spans read for one unknown, following calls included
	maxUnknownLines    = 900  // lines read for one unknown
	maxSitesPerName    = 3    // places one name is read at (one per repository first)
	maxUsageTerms      = 3    // identifiers of one unknown searched for where else they are used
	maxUsageFiles      = 3    // files read per searched identifier
	maxResolveSpan     = 90   // lines of one added span
	resolveContext     = 8    // lines around a matched line
	resolveMaxTokens   = 8192
	maxPagesPerSite    = 4 // ranges read on through one named place per round
	minPageLines       = 3 // a range read on through says this many lines not shown yet
)

// resolveContract is the system prompt of the resolving call.
const resolveContract = `An answer about code left open questions (U1..Un). New code evidence was read for them.
Speak only from the given evidence (E ids).
- For each open question, answer what the evidence shows: sentences of role "behavior", "condition" or "note", each stating one fact and listing at least one evidence id that supports it.
- Put inside backticks only text that appears verbatim in the evidence. Do not invent numbers, identifiers or names.
- Answer as much as the evidence shows, including what the code does not do (a value the payload leaves out, a key a table lacks, a constant's text).
- When the evidence answers only part of a question, write the part it cannot answer as "rest": a shorter question. If more code could answer the rest, name that code (a function, constant, type or file written in the evidence) in backticks in the rest.
- Give each rest a "restKind": "people" when only the people who keep the code can answer it (why it was written so, a policy or business decision, operational data, runtime values, what is planned), "code" when reading more code would answer it.
- Evidence includes the functions the read code calls (and the ones they call): follow them before leaving a rest. With restKind "code", when the evidence shows why code cannot settle it (a call made dynamically, a value from an API or the database, code outside the given repositories), say so in "restWhy", a short phrase in the answer's language.
- Leave a question out (or keep it whole as "rest") when it asks why the code was written so, for a policy or business decision, for operational data or runtime values, or for anything the evidence does not show. Do not guess.
- Evidence whose text starts with "code search" (or "코드 검색") is a search the server ran over the indexed code (what, where, what came back). A sentence about where a name is used, or that it is not used, not in a file, or only in some files, must cite that search and say exactly what it found: name every file it found when you say "only" or "not elsewhere", and nothing beyond it. A list marked "not complete" supports no "only" or "not" sentence.
- Do not number sentences. Do not name people.
{language}
Output: only the JSON schema below.
{"resolved":[{"id":"U1","answer":[{"role":"behavior|condition|note","text":"one sentence","evidenceIds":["E31"],"quote":"optional: part of the evidence text, verbatim"}],"rest":"optional: what is still open, as a question","restKind":"code|people","restWhy":"optional"}]}`

type resolveOutput struct {
	Resolved []resolvedUnknown `json:"resolved"`
}

type resolvedUnknown struct {
	ID       string     `json:"id"`
	Answer   []sentence `json:"answer"`
	Rest     string     `json:"rest"`
	RestKind string     `json:"restKind"`
	RestWhy  string     `json:"restWhy"`
}

// Kinds of a rest (resolvedUnknown.RestKind).
const (
	restCode   = "code"   // more code would answer it
	restPeople = "people" // intent, policy, operational data: a question for people
)

// restForCode: a rest that reading more code would answer (the model's kind;
// with none, a rest naming code counts as such).
func restForCode(kind, rest string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case restCode:
		return true
	case restPeople:
		return false
	}
	return len(codeNames(Unknown{Question: rest})) > 0
}

// toUnseen moves the unknowns still open for code after the last round to
// Unseen ("what this evidence may not have seen"), each with why it was not
// settled: code could answer them, so they are no question for people.
func toUnseen(a *Answer, code map[string]bool, why func(Unknown) string, lang outlang.Lang) {
	if len(code) == 0 {
		return
	}
	left := []Unknown{}
	for _, u := range a.Unknowns {
		if code[u.Question] {
			a.Unseen = append(a.Unseen, u.Question+" "+fmt.Sprintf(lang.Pick("(not settled: %s)", "(못 푼 이유: %s)"), why(u)))
			continue
		}
		left = append(left, u)
	}
	a.Unknowns = left
}

// resolveTask is one unknown tried: its index in Answer.Unknowns and the refs shown for it.
type resolveTask struct {
	idx  int
	refs []string
}

// maxSearchFiles caps the files listed for one identifier in the prompt.
const maxSearchFiles = 8

// reCodeIdent is a code name in any script (the code base names things in
// Hangul: 수금상세결제정보Type, 수금할_수리_목록), a.b.c allowed.
var reCodeIdent = regexp.MustCompile(`^[\p{L}_$][\p{L}\p{N}_$]*(\.[\p{L}_$][\p{L}\p{N}_$]*)*$`)

// reBacktick finds `code` in an unknown's text.
var reBacktick = regexp.MustCompile("`([^`\n]{2,80})`")

// codeNames are the code names an unknown points at: its places to look
// next, then the backticked names of its question, missing line and claim.
func codeNames(u Unknown) []string {
	var out []string
	add := func(s string) {
		s = cleanName(s)
		if s != "" && !contains(out, s) {
			out = append(out, s)
		}
	}
	for _, n := range u.LookNext {
		add(n)
	}
	for _, text := range []string{u.Missing, u.Question, u.FromClaim} {
		for _, m := range reBacktick.FindAllStringSubmatch(text, -1) {
			if reCodeIdent.MatchString(cleanName(m[1])) || strings.ContainsAny(m[1], "/.") {
				add(m[1])
			}
		}
	}
	return out
}

// focusTerms are the identifiers of an unknown to look for inside a file
// (a file name itself is no term to look for).
func focusTerms(names []string) []string {
	var out []string
	for _, n := range names {
		if reCodeIdent.MatchString(n) && !strings.Contains(n, ".") {
			out = append(out, n)
		} else if i := strings.LastIndexByte(n, '.'); i > 0 && reCodeIdent.MatchString(n) && !fileExt[strings.ToLower(n[i+1:])] {
			// a.b.c → c (a method call written with its object)
			out = append(out, n[i+1:])
		}
	}
	return out
}

// fileExt are endings that make a dotted name a file name, not obj.method.
var fileExt = map[string]bool{"ts": true, "tsx": true, "js": true, "jsx": true, "mjs": true, "cjs": true, "vue": true, "svelte": true,
	"go": true, "py": true, "java": true, "kt": true, "rb": true, "php": true, "cs": true, "swift": true, "rs": true, "scala": true,
	"sql": true, "json": true, "yaml": true, "yml": true, "md": true, "html": true, "css": true, "scss": true, "graphql": true, "proto": true}

// codeSite is a place in the index: a whole file (start 0) or a symbol's lines.
type codeSite struct {
	snapshot, path, symbol string
	start, end             int
}

// reader reads code the index has for the resolving step.
type reader struct {
	ctx       context.Context
	db        *sql.DB
	ws        string
	snapshots []string
	files     map[string]string // snapshot+path → content
	nf        *filerole.Filter  // noise (tests, generated files) is not read; nil reads all
	repos     []string          // repository names of the snapshots (searches say their scope)
	known     map[string]bool   // names looked up in the index (bareNames)
	lang      outlang.Lang      // the language search evidence is written in
}

// usages finds files that use an identifier (the full-text code index),
// leaving out noise: where else a value of the unknown is read or set.
func (r *reader) usages(term string) ([]codeSite, error) {
	q := ftsQuery([]string{term})
	if q == "" || len(r.snapshots) == 0 {
		return nil, nil
	}
	in, args := r.in()
	rows, err := r.db.QueryContext(r.ctx, `SELECT f.snapshot_id, f.path, s.source_id FROM code_fts JOIN files f ON f.id = code_fts.rowid JOIN snapshots s ON s.id = f.snapshot_id
		WHERE code_fts MATCH ? AND f.snapshot_id IN (`+in+`) AND f.excluded_reason IS NULL ORDER BY rank, f.path LIMIT 40`, append([]any{q}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("ask: resolve usages %q: %w", term, err)
	}
	defer rows.Close()
	var out []codeSite
	for rows.Next() {
		var s codeSite
		var src string
		if err := rows.Scan(&s.snapshot, &s.path, &src); err != nil {
			return nil, err
		}
		if r.nf != nil && r.nf.Evidence(src, s.path) != "" {
			continue
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *reader) in() (string, []any) {
	args := make([]any, len(r.snapshots))
	for i, s := range r.snapshots {
		args[i] = s
	}
	return placeholders(len(args)), args
}

// sites finds a name as a file (whole path, repo-prefixed path, its tail
// with or without the extension) or as a symbol.
func (r *reader) sites(name string) ([]codeSite, error) {
	if len(r.snapshots) == 0 {
		return nil, nil
	}
	in, args := r.in()
	var out []codeSite
	rows, err := r.db.QueryContext(r.ctx, `SELECT f.snapshot_id, f.path FROM files f JOIN snapshots s ON s.id = f.snapshot_id JOIN sources so ON so.id = s.source_id
		WHERE f.snapshot_id IN (`+in+`) AND f.excluded_reason IS NULL AND (f.path = ? OR so.name || '/' || f.path = ? OR substr(f.path, -length(?) - 1) = '/' || ?
		OR (instr(?, '.') = 0 AND f.path LIKE '%/' || ? || '.%'))
		ORDER BY f.path LIMIT 8`, append(args, name, name, name, name, name, name)...)
	if err != nil {
		return nil, fmt.Errorf("ask: resolve file %q: %w", name, err)
	}
	for rows.Next() {
		var s codeSite
		if err := rows.Scan(&s.snapshot, &s.path); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, s)
	}
	rows.Close()
	if len(out) > 0 || !reCodeIdent.MatchString(name) {
		return out, rows.Err()
	}
	last := name
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		last = name[i+1:]
	}
	rows, err = r.db.QueryContext(r.ctx, `SELECT f.snapshot_id, f.path, y.symbol_path, COALESCE(y.start_line, 0), COALESCE(y.end_line, 0) FROM symbols y JOIN files f ON f.id = y.file_id
		WHERE f.snapshot_id IN (`+in+`) AND f.excluded_reason IS NULL AND (y.name = ? OR y.symbol_path = ? OR substr(y.symbol_path, -length(?) - 1) = '#' || ?)
		ORDER BY f.path, y.start_line LIMIT 8`, append(args, last, name, name, name)...)
	if err != nil {
		return nil, fmt.Errorf("ask: resolve symbol %q: %w", name, err)
	}
	defer rows.Close()
	for rows.Next() {
		var s codeSite
		if err := rows.Scan(&s.snapshot, &s.path, &s.symbol, &s.start, &s.end); err != nil {
			return nil, err
		}
		if s.start > 0 {
			out = append(out, s)
		}
	}
	return out, rows.Err()
}

func (r *reader) content(snapshot, path string) (string, bool, error) {
	k := snapshot + "\x00" + path
	if c, ok := r.files[k]; ok {
		return c, c != "", nil
	}
	c, err := evidence.FileContent(r.ctx, r.db, snapshot, path)
	if errors.Is(err, evidence.ErrNotFound) {
		r.files[k] = ""
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	r.files[k] = c
	return c, true, nil
}

// preferSites keeps maxSitesPerName sites, those in the snapshots of the
// unknown's evidence first, one per repository before a second one of the
// same (the same file is often copied into several repositories as a
// submodule; another repository's copy, say the backend's, is asked about too).
func preferSites(sites []codeSite, snaps map[string]bool) []codeSite {
	sort.SliceStable(sites, func(i, j int) bool { return snaps[sites[i].snapshot] && !snaps[sites[j].snapshot] })
	var out []codeSite
	seen := map[string]bool{}
	for pass := 0; pass < 2 && len(out) < maxSitesPerName; pass++ {
		repo := map[string]bool{}
		for _, s := range out {
			repo[s.snapshot] = true
		}
		for _, s := range sites {
			k := s.path + "#" + s.symbol // one copy of the same place
			if seen[k] || pass == 0 && repo[s.snapshot] {
				continue
			}
			seen[k] = true
			repo[s.snapshot] = true
			out = append(out, s)
			if len(out) == maxSitesPerName {
				break
			}
		}
	}
	return out
}

// Line references in an unknown ("738행", "675~700행", "756행 이후",
// "line 738", "lines 675-700", "after line 756"): the evidence showed the
// code around them only in part.
var (
	reLineRange = regexp.MustCompile(`(?i)(?:lines?\s*)?(\d{1,5})\s*(?:~|-|–)\s*(\d{1,5})\s*(?:행|lines?\b)?`)
	reLineAfter = regexp.MustCompile(`(?i)(\d{1,5})\s*행\s*이후|after\s+line\s+(\d{1,5})`)
	reLineOne   = regexp.MustCompile(`(?i)(\d{1,5})\s*행|\bline\s+(\d{1,5})`)
)

// lineRefs are the line ranges an unknown's text points at.
func lineRefs(u Unknown) []span {
	text := u.Question + "\n" + u.Missing
	var out []span
	for _, m := range reLineAfter.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(m[1] + m[2])
		out = append(out, span{n, n + maxResolveSpan/2})
	}
	text = reLineAfter.ReplaceAllString(text, "")
	for _, m := range reLineRange.FindAllStringSubmatch(text, -1) {
		if !strings.Contains(m[0], "행") && !strings.Contains(strings.ToLower(m[0]), "line") {
			continue
		}
		a, _ := strconv.Atoi(m[1])
		b, _ := strconv.Atoi(m[2])
		if b >= a && b-a < maxResolveSpan {
			out = append(out, span{max(1, a-resolveContext/2), b + resolveContext/2})
		}
	}
	text = reLineRange.ReplaceAllString(text, "")
	for _, m := range reLineOne.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(m[1] + m[2])
		out = append(out, span{max(1, n-resolveContext), n + resolveContext})
	}
	return out
}

// maxGuessWords caps the question words looked for in a file when the
// unknown names no identifier (the longest first: "세부계산내역서" before "수금").
const maxGuessWords = 3

// reWord is a word of an unknown's text, in any script.
var reWord = regexp.MustCompile(`[\p{L}_$][\p{L}\p{N}_$]*`)

// questionWords are the words of an unknown's question and missing line, longest first.
func questionWords(u Unknown) []string {
	var out []string
	for _, w := range reWord.FindAllString(u.Question+" "+u.Missing, -1) {
		if utf8.RuneCountInString(w) >= 3 && !contains(out, w) {
			out = append(out, w)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return utf8.RuneCountInString(out[i]) > utf8.RuneCountInString(out[j]) })
	return out
}

// wordsIn keeps up to maxGuessWords words that the file has as whole words.
func wordsIn(lines []string, words []string) []string {
	var out []string
	for _, w := range words {
		for _, l := range lines {
			if wordIn(l, w) {
				out = append(out, w)
				break
			}
		}
		if len(out) == maxGuessWords {
			break
		}
	}
	return out
}

// span is a line range of one file.
type span struct{ start, end int }

// windows are the line ranges to read in a site: a symbol's lines; in a
// file, the lines around each focus term, or its head when the file was not
// in the pack at all and no term is in it.
func windows(site codeSite, content string, terms []string, inPack bool) []span {
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	n := len(lines)
	if site.start > 0 {
		start, end := site.start, min(max(site.end, site.start), n)
		if end-start < 2*resolveContext { // a short symbol (a type alias, a constant): what is around it too
			start, end = max(1, start-resolveContext/2), min(end+resolveContext, n)
		}
		if end-start < maxResolveSpan {
			return []span{{start, end}}
		}
		// a long symbol: its head, and the lines of the unknown's terms inside it
		out := []span{{start, start + maxResolveSpan/3}}
		for i := start + maxResolveSpan/3; i < end; i++ {
			for _, t := range terms {
				if wordIn(lines[i], t) {
					out = append(out, span{max(start, i+1-resolveContext), min(end, i+1+resolveContext)})
					break
				}
			}
		}
		return mergeSpans(out)
	}
	var out []span
	for i, l := range lines {
		for _, t := range terms {
			if wordIn(l, t) {
				out = append(out, span{max(1, i+1-resolveContext), min(n, i+1+resolveContext)})
				break
			}
		}
	}
	if len(out) == 0 && !inPack {
		return []span{{1, min(n, maxResolveSpan)}}
	}
	return mergeSpans(out)
}

func wordIn(line, term string) bool {
	i := strings.Index(line, term)
	for i >= 0 {
		before, after := i == 0 || !identByte(line[i-1]), i+len(term) >= len(line) || !identByte(line[i+len(term)])
		if before && after {
			return true
		}
		j := strings.Index(line[i+1:], term)
		if j < 0 {
			return false
		}
		i += 1 + j
	}
	return false
}

func identByte(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

// mergeSpans joins overlapping or touching ranges and caps each at maxResolveSpan lines.
func mergeSpans(list []span) []span {
	sort.Slice(list, func(i, j int) bool { return list[i].start < list[j].start })
	var out []span
	for _, s := range list {
		if k := len(out) - 1; k >= 0 && s.start <= out[k].end+1 && s.end-out[k].start < maxResolveSpan {
			out[k].end = max(out[k].end, s.end)
			continue
		}
		out = append(out, s)
	}
	return out
}

// shownLines are the trimmed lines the pack already shows of each file.
func shownLines(pack Pack) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, it := range pack.Items {
		l := it.Evidence.Locator
		if it.Evidence.Kind != evidence.KindCodeSpan || l.Path == "" {
			continue
		}
		k := l.SnapshotID + "\x00" + l.Path
		if out[k] == nil {
			out[k] = map[string]bool{}
		}
		for _, line := range strings.Split(it.Evidence.Quote, "\n") {
			if t := strings.TrimSpace(line); t != "" {
				out[k][t] = true
			}
		}
	}
	return out
}

// newLines counts the lines of a range that say something the pack does not show yet.
func newLines(lines []string, s span, shown map[string]bool) int {
	n := 0
	for i := s.start; i <= s.end && i <= len(lines); i++ {
		t := strings.TrimSpace(lines[i-1])
		if len(t) > 2 && !shown[t] {
			n++
		}
	}
	return n
}

// readMore reads, for the unknowns that point at code, the lines the pack
// does not show yet, as new code items (refs after the pack's). It returns
// the tasks (unknowns with something new to read) and the new items.
// usageFirst puts the unknowns asking where something is used first (a later round).
// Searches maps the refs of the search evidence added to their results.
func readMore(ctx context.Context, db *sql.DB, ws string, pack Pack, unknowns []Unknown, open func(int) bool, usageFirst bool, lang outlang.Lang) ([]resolveTask, []Item, map[string]searchResult, error) {
	nf, err := filerole.ForContext(ctx, db)
	if err != nil {
		return nil, nil, nil, err
	}
	r := &reader{ctx: ctx, db: db, ws: ws, snapshots: splitGroup(pack.SnapshotGroup), files: map[string]string{}, nf: nf, lang: lang}
	shown := shownLines(pack)
	byKey := map[string]string{} // place key of an added item → its ref
	var tasks []resolveTask
	var added []Item
	lines := 0
	next := len(pack.Items) + 1
	searches := map[string]searchResult{}
	repos, err := r.repoNames()
	if err != nil {
		return nil, nil, nil, err
	}
	order := make([]int, len(unknowns))
	for i := range order {
		order[i] = i
	}
	if usageFirst {
		sort.SliceStable(order, func(x, y int) bool {
			return reUsageQuestion.MatchString(unknowns[order[x]].Question) && !reUsageQuestion.MatchString(unknowns[order[y]].Question)
		})
	}
	for _, i := range order {
		u := unknowns[i]
		if len(tasks) >= maxResolveUnknowns || len(added) >= maxResolveItems || lines >= maxResolveLines {
			break
		}
		names := codeNames(u)
		if open(i) {
			bare, err := r.bareNames(u) // names written without backticks that the index has
			if err != nil {
				return nil, nil, nil, err
			}
			names = append(names, bare...)
		}
		var phraseHits []phraseHit // no code named: the files its words are in
		if len(names) == 0 && open(i) {
			if phraseHits, err = r.phraseFiles(u); err != nil {
				return nil, nil, nil, err
			}
		}
		if len(names) == 0 && len(phraseHits) == 0 || !open(i) {
			continue
		}
		snaps := map[string]bool{}
		for _, ref := range u.EvidenceIDs {
			if it, ok := pack.Find(ref); ok && it.Evidence.Locator.SnapshotID != "" {
				snaps[it.Evidence.Locator.SnapshotID] = true
			}
		}
		terms := focusTerms(names)
		task := resolveTask{idx: i, refs: append([]string{}, u.EvidenceIDs...)}
		mine, mineLines := 0, 0 // what this unknown read
		var guessed []string    // question words found in the files read (no identifier named)
		// readSite adds the windows of one place not shown yet; it reports
		// whether any was read and the functions its windows call (shown or not)
		readSite := func(site codeSite, terms []string, head bool) (bool, []string, error) {
			content, ok, err := r.content(site.snapshot, site.path)
			if err != nil || !ok {
				return false, nil, err
			}
			k := site.snapshot + "\x00" + site.path
			all := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
			if len(terms) == 0 && site.start == 0 { // no identifier named: the question's own words the file uses
				terms = wordsIn(all, questionWords(u))
				for _, w := range terms {
					if !contains(guessed, w) {
						guessed = append(guessed, w)
					}
				}
			}
			read, fresh := false, false
			var called []string
			// add reads one range not shown yet; known: the range was added before this round
			add := func(w span) (bool, error) {
				key := fmt.Sprintf("%s:%d-%d", k, w.start, w.end)
				if ref, ok := byKey[key]; ok {
					if !contains(task.refs, ref) {
						task.refs = append(task.refs, ref)
					}
					return true, nil
				}
				size := w.end - w.start + 1
				if newLines(all, w, shown[k]) < 1 || len(added) >= maxResolveItems || lines+size > maxResolveLines ||
					mine >= maxUnknownItems || mineLines+size > maxUnknownLines {
					return false, nil
				}
				ev, err := evidence.CodeSpan(ctx, db, ws, site.snapshot, site.path, w.start, w.end, site.symbol)
				if errors.Is(err, evidence.ErrNotFound) {
					return false, nil
				}
				if err != nil {
					return false, err
				}
				ref := "E" + strconv.Itoa(next)
				next++
				added = append(added, Item{Ref: ref, Source: SourceCode, Matched: terms, Label: egress.Label(ev), Evidence: ev})
				byKey[key] = ref
				task.refs = append(task.refs, ref)
				lines += size
				mine, mineLines = mine+1, mineLines+size
				fresh = true
				return true, nil
			}
			for _, w := range windows(site, content, terms, !head || shown[k] != nil) {
				for _, c := range callees(all, w) {
					if len(called) < maxFollowPerSpan && !contains(called, c) {
						called = append(called, c)
					}
				}
				ok, err := add(w)
				if err != nil {
					return false, nil, err
				}
				read = read || ok
			}
			// named code whose term lines were all shown already: read on through
			// it, the next ranges not shown yet (the rest of a long function or
			// component: its template, its imports), so it is read to its end
			// over the rounds before an unknown about it is given up
			if head && !fresh {
				from, to := 1, len(all)
				if site.start > 0 {
					from, to = site.start, min(max(site.end, site.start), len(all))
				}
				pages := 0
				for at := from; at <= to && pages < maxPagesPerSite; at += maxResolveSpan {
					w := span{at, min(at+maxResolveSpan-1, to)}
					if newLines(all, w, shown[k]) < minPageLines {
						continue
					}
					ok, err := add(w)
					if err != nil {
						return false, nil, err
					}
					if !ok {
						break // over a bound
					}
					read = true
					pages++
					for _, c := range callees(all, w) {
						if len(called) < maxFollowPerSpan && !contains(called, c) {
							called = append(called, c)
						}
					}
				}
			}
			return read, called, nil
		}
		// calls to follow: from the code the unknown names, to depth followDepth
		type call struct {
			name  string
			depth int
			from  codeSite
		}
		var queue []call
		queueCalls := func(names []string, depth int, from codeSite) {
			if depth > followDepth {
				return
			}
			for _, n := range names {
				queue = append(queue, call{n, depth, from})
			}
		}
		// the lines the unknown points at, in a file it names or in its evidence's file holding that line
		if refs := lineRefs(u); len(refs) > 0 {
			var files []codeSite
			for _, name := range names {
				sites, err := r.sites(name)
				if err != nil {
					return nil, nil, nil, err
				}
				for _, site := range preferSites(sites, snaps) {
					if site.start == 0 {
						files = append(files, site)
					}
				}
			}
			for _, ref := range u.EvidenceIDs {
				if it, ok := pack.Find(ref); ok && it.Evidence.Kind == evidence.KindCodeSpan {
					l := it.Evidence.Locator
					for _, w := range refs {
						if l.StartLine <= w.end && w.start <= l.EndLine {
							files = append(files, codeSite{snapshot: l.SnapshotID, path: l.Path})
							break
						}
					}
				}
			}
			done := map[string]bool{}
			for _, f := range files {
				k := f.snapshot + "\x00" + f.path
				if done[k] {
					continue
				}
				done[k] = true
				for _, w := range refs {
					at := codeSite{snapshot: f.snapshot, path: f.path, start: w.start, end: w.end}
					_, called, err := readSite(at, nil, false)
					if err != nil {
						return nil, nil, nil, err
					}
					queueCalls(called, 1, at)
				}
			}
		}
		readFiles := map[string]bool{}
		targets := 0
		for _, name := range names {
			if targets >= maxResolveTargets {
				break
			}
			sites, err := r.sites(name)
			if err != nil {
				return nil, nil, nil, err
			}
			read := false
			for _, site := range preferSites(sites, snaps) {
				readFiles[site.snapshot+"\x00"+site.path] = true
				ok, called, err := readSite(site, terms, true)
				if err != nil {
					return nil, nil, nil, err
				}
				read = read || ok
				queueCalls(called, 1, site)
			}
			if read {
				targets++
			}
		}
		// the files the unknown's words are in: the lines holding them, and
		// where a message file's keys on those lines are used
		for _, h := range phraseHits {
			content, ok, err := r.content(h.site.snapshot, h.site.path)
			if err != nil {
				return nil, nil, nil, err
			}
			if !ok {
				continue
			}
			k := h.site.snapshot + "\x00" + h.site.path
			readFiles[k] = true
			spans, keys := phraseSpans(strings.Split(strings.TrimSuffix(content, "\n"), "\n"), h.phrases, shown[k] != nil)
			for _, w := range spans {
				at := codeSite{snapshot: h.site.snapshot, path: h.site.path, start: w.start, end: w.end}
				_, called, err := readSite(at, nil, false)
				if err != nil {
					return nil, nil, nil, err
				}
				queueCalls(called, 1, at)
			}
			if messageFile(h.site.path) {
				for _, key := range keys {
					if !contains(terms, key) {
						terms = append(terms, key)
					}
				}
			}
		}
		// the functions that code calls, and the ones they call
		followed := map[string]bool{}
		for len(queue) > 0 && len(followed) < maxFollowPerUnknown {
			c := queue[0]
			queue = queue[1:]
			if followed[c.name] {
				continue
			}
			followed[c.name] = true
			defs, err := r.defs(c.name, c.from)
			if err != nil {
				return nil, nil, nil, err
			}
			if len(defs) == 0 {
				continue
			}
			d := defs[0] // the caller's own file or repository first
			if d.snapshot == c.from.snapshot && d.path == c.from.path && d.start <= c.from.start && c.from.start <= d.end {
				continue // a call inside its own definition
			}
			_, called, err := readSite(d, terms, false)
			if err != nil {
				return nil, nil, nil, err
			}
			queueCalls(called, c.depth+1, d)
		}
		// where else the unknown's identifiers are used (a value read or set in another file)
		for n, term := range terms {
			if n >= maxUsageTerms {
				break
			}
			sites, err := r.usages(term)
			if err != nil {
				return nil, nil, nil, err
			}
			files := 0
			for _, site := range preferSites(sites, snaps) {
				if files >= maxUsageFiles || readFiles[site.snapshot+"\x00"+site.path] {
					continue
				}
				readFiles[site.snapshot+"\x00"+site.path] = true
				ok, _, err := readSite(site, []string{term}, false)
				if err != nil {
					return nil, nil, nil, err
				}
				if ok {
					files++
				}
			}
		}
		// the server's searches: each name in the whole index and in the files the unknown is about
		// (only for a question of where or whether something is used: a search answers that, not others)
		var searchTerms []string
		if reUsageQuestion.MatchString(u.Question + " " + u.Missing) {
			searchTerms = append(append(searchTerms, terms...), guessed...)
		}
		if len(searchTerms) > maxSearchTerms {
			searchTerms = searchTerms[:maxSearchTerms]
		}
		var scope []codeSite
		addScope := func(c codeSite) {
			for _, x := range scope {
				if x.snapshot == c.snapshot && x.path == c.path && x.start == c.start {
					return
				}
			}
			if len(scope) < maxSearchScopeFiles {
				scope = append(scope, c)
			}
		}
		for _, name := range names {
			sites, err := r.sites(name)
			if err != nil {
				return nil, nil, nil, err
			}
			for _, site := range preferSites(sites, snaps) {
				addScope(site) // a file, or a function (searched within its lines)
			}
		}
		for _, ref := range u.EvidenceIDs {
			if it, ok := pack.Find(ref); ok && it.Evidence.Kind == evidence.KindCodeSpan {
				addScope(codeSite{snapshot: it.Evidence.Locator.SnapshotID, path: it.Evidence.Locator.Path})
			}
		}
		addSearch := func(res searchResult) {
			ref := "E" + strconv.Itoa(next)
			next++
			ev := searchEvidence(ws, res, repos, lang)
			added = append(added, Item{Ref: ref, Source: SourceCode, Matched: []string{res.term}, Label: lang.Pick("code search ", "코드 검색 ") + res.term, Evidence: ev})
			searches[ref] = res
			task.refs = append(task.refs, ref)
		}
		for _, term := range searchTerms {
			res, err := r.searchIndex(term)
			if err != nil {
				return nil, nil, nil, err
			}
			addSearch(res)
			for _, f := range scope {
				res, ok, err := r.searchFile(f, term)
				if err != nil {
					return nil, nil, nil, err
				}
				if ok {
					addSearch(res)
				}
			}
		}
		if hasNew(task.refs, len(pack.Items)) {
			tasks = append(tasks, task)
		}
	}
	return tasks, added, searches, nil
}

// hasNew: a task cited at least one ref added after the pack's n items.
func hasNew(refs []string, n int) bool {
	for _, ref := range refs {
		if k, err := strconv.Atoi(strings.TrimPrefix(ref, "E")); err == nil && k > n {
			return true
		}
	}
	return false
}

// resolvePrompt renders the open questions and the evidence read for them.
func resolvePrompt(pack Pack, a Answer, tasks []resolveTask, deny redact.Denylist) (string, []string) {
	var b strings.Builder
	fmt.Fprintf(&b, "Question: %s\n\nOpen questions:\n", pack.Question)
	var refs []string
	for n, t := range tasks {
		u := a.Unknowns[t.idx]
		fmt.Fprintf(&b, "U%d: %s\n", n+1, u.Question)
		if u.Missing != "" {
			fmt.Fprintf(&b, "  missing: %s\n", u.Missing)
		}
		fmt.Fprintf(&b, "  evidence: %s\n", strings.Join(t.refs, ", "))
		for _, ref := range t.refs {
			if !contains(refs, ref) {
				refs = append(refs, ref)
			}
		}
	}
	b.WriteString("\nEvidence:\n")
	var sent []string
	for _, it := range pack.Items {
		if !contains(refs, it.Ref) {
			continue
		}
		entry := verify.FormatItem(verify.Item{Ref: it.Ref, Evidence: it.Evidence})
		if _, _, err := redact.Outbound(entry, deny); err != nil {
			continue
		}
		b.WriteString(entry)
		b.WriteString("\n")
		sent = append(sent, it.Ref)
	}
	return b.String(), sent
}

// resolveUnknowns tries to answer the answer's unknowns from code read for
// them, in up to maxResolveRounds rounds (the second only for what the first
// left open). It returns the pack with the items read added; a failed call
// leaves the answer as it was (the unknowns stay questions).
func resolveUnknowns(ctx context.Context, db *sql.DB, client *egress.Client, ws string, pack Pack, a *Answer, lang outlang.Lang, deny redact.Denylist) (Pack, error) {
	if client == nil {
		return pack, nil
	}
	open := func(int) bool { return true }
	codeOpen := map[string]bool{} // rests that more code would answer, still open
	st := &resolveState{whys: map[string]string{}, origin: map[string]map[string]bool{}, outScope: map[string]bool{}, common: questionStems(pack.Question)}
	capped := false                     // the rounds ended at maxResolveRounds, not for want of anything to read or settle
	spent := spentOn(ctx, db, a.CallID) // the question's cost so far (its answer), and each round's added
	var last llmSpend                   // the latest round's cost: what the next one is taken to cost
	overCost := false                   // the rounds ended at the cost cap
	overTime := false                   // the rounds ended at the time cap
	var lastDur time.Duration           // the latest round's time: what the next one is taken to take
	why := func(u Unknown) string {     // why a code rest was not settled
		if st.outScope[u.Question] {
			return lang.Pick("outside the original question, not read further", "원래 질문 밖이라 더 읽지 않음")
		}
		if overCost || overTime {
			out := lang.Pick("cost limit reached", "비용 한도에 닿음")
			if overTime {
				out = lang.Pick("time limit reached", "시간 한도에 닿음")
			}
			if w := strings.TrimSpace(st.whys[u.Question]); w != "" {
				out += "; " + w
			}
			return out
		}
		if names := codeNames(Unknown{Question: u.Question}); len(names) > 0 { // what the rest itself names
			var missing []string
			for _, n := range names {
				ok, err := inIndex(ctx, db, pack, n)
				if err != nil {
					break
				}
				if ok {
					continue
				}
				missing = append(missing, "`"+n+"`")
			}
			if len(missing) > 0 { // what it names that no file or symbol has
				return fmt.Sprintf(lang.Pick("not in the index: %s", "색인에 없음: %s"), strings.Join(missing, ", "))
			}
		}
		out := lang.Pick("read the code it names and the calls in it (depth 2); none answers it", "가리킨 코드와 그 호출(깊이 2)까지 읽었지만 답하는 코드가 없음")
		if capped {
			out = fmt.Sprintf(lang.Pick("reading limit reached (%d rounds)", "읽기 한도(%d라운드)에 닿음"), maxResolveRounds)
		}
		if w := strings.TrimSpace(st.whys[u.Question]); w != "" {
			out += "; " + w
		}
		return out
	}
	tm := timerFrom(ctx)
	finish := func(p Pack, err error) (Pack, error) {
		tm.mark("resolve.wait") // the work since the last step's mark
		if err == nil {
			toUnseen(a, codeOpen, why, lang)
		}
		tm.mark("resolve.finish")
		tm.note("usd", fmt.Sprintf("%.2f", spent.usd))
		return p, err
	}
	// the answer's own "not seen" entries that name code are code questions too
	var notCode []string
	nf, err := filerole.ForContext(ctx, db)
	if err != nil {
		return pack, err
	}
	look := &reader{ctx: ctx, db: db, snapshots: splitGroup(pack.SnapshotGroup), files: map[string]string{}, nf: nf}
	for _, q := range a.Unseen {
		u := Unknown{Question: q}
		bare, err := look.bareNames(u)
		if err != nil {
			return pack, err
		}
		var hits []phraseHit // no code named: a screen its words are in
		if len(codeNames(u)) == 0 && len(bare) == 0 {
			if hits, err = look.phraseFiles(u); err != nil {
				return pack, err
			}
		}
		if len(codeNames(u)) == 0 && len(bare) == 0 && len(hits) == 0 || codeOpen[q] {
			notCode = append(notCode, q)
			continue
		}
		a.Unknowns = append(a.Unknowns, u)
		codeOpen[q] = true
	}
	a.Unseen = notCode
	for _, u := range a.Unknowns { // what each unknown is about: its rests must stay on it
		st.origin[u.Question] = scopeOf(u, st.common)
	}
	searches := map[string]searchResult{}
	tm.mark("resolve.classify")
	for round := 0; round < maxResolveRounds && len(a.Unknowns) > 0; round++ {
		if spent.over(last) { // the question reached its cost cap, or the next round would pass the ceiling
			overCost = true
			return finish(pack, nil)
		}
		if tm.overTime(lastDur) { // the question has run its time, or the next round would end past the ceiling
			overTime = true
			return finish(pack, nil)
		}
		roundStart := tm.ran()
		tasks, added, found, err := readMore(ctx, db, ws, pack, a.Unknowns, open, round > 0, lang)
		tm.mark(fmt.Sprintf("r%d.read", round+1))
		tm.note(fmt.Sprintf("r%d.tasks", round+1), fmt.Sprintf("%d/%d", len(tasks), len(added)))
		for ref, res := range found {
			searches[ref] = res
		}
		if err != nil || len(tasks) == 0 {
			return finish(pack, err)
		}
		ext := pack
		ext.Items = append(append([]Item{}, pack.Items...), added...)
		// the round's questions go out in up to resolveParallel calls at once,
		// each with its own questions and their evidence: the same reading,
		// answered in the time of the longest part instead of the whole
		parts := make([]resolvePart, 0, resolveParallel)
		var sentAll []string
		for _, g := range splitTasks(ext, tasks, resolveParallel) {
			user, sent := resolvePrompt(ext, *a, g, deny)
			parts = append(parts, resolvePart{tasks: g, user: user, sent: sent})
			sentAll = append(sentAll, sent...)
		}
		if !hasNew(sentAll, len(pack.Items)) {
			return finish(pack, nil)
		}
		var wg sync.WaitGroup
		for i := range parts {
			wg.Add(1)
			go func(p *resolvePart) {
				defer wg.Done()
				req := egress.Request{Request: llm.Request{Point: llm.L6, System: lang.Fill(resolveContract), User: p.user, JSON: true, MaxTokens: resolveMaxTokens, Timeout: LLMTimeout},
					EvidenceIDs: labels(only(ext.Items, p.sent))}
				p.res, p.err = client.Complete(ctx, req)
				if p.err == nil {
					p.out, p.err = llm.DecodeJSON[resolveOutput](p.res.Text)
				}
			}(&parts[i])
		}
		wg.Wait()
		tm.mark(fmt.Sprintf("r%d.llm", round+1))
		lastDur = tm.ran() - roundStart
		last = llmSpend{}
		failed, used := false, false
		again := map[string]bool{}
		drop := map[int]bool{}
		var outTokens []string
		for _, p := range parts {
			if p.res.Call.ID != "" && p.res.Call.OK {
				last = last.add(llmSpend{usd: p.res.Call.CostUSD, tokens: p.res.Call.InputTokens})
				outTokens = append(outTokens, strconv.Itoa(p.res.Call.OutputTokens))
			}
			if p.err != nil {
				failed = true // what the other parts settled stands; these stay questions
				continue
			}
			log, u, ag, dr, err := applyResolved(ctx, db, ext, p.sent, p.tasks, p.out, a, round > 0, searches, st)
			if err != nil {
				return pack, err
			}
			if err := verify.Record(ctx, db, p.res.Call.ID, []verify.TargetLog{{Target: "ask", Field: "resolve", Log: log}}); err != nil {
				return pack, err
			}
			used = used || u
			for q, code := range ag {
				again[q] = again[q] || code
			}
			for i := range dr {
				drop[i] = true
			}
		}
		spent = spent.add(last)
		tm.note(fmt.Sprintf("r%d.out", round+1), strings.Join(outTokens, "+"))
		dropUnknowns(a, drop)
		tm.mark(fmt.Sprintf("r%d.apply", round+1))
		for q, code := range again { // a rest keeps its kind until a later round settles or rewrites it
			codeOpen[q] = code || st.outScope[q] // a rest off the question: code, but not read further
		}
		if used {
			pack = ext
		}
		if !used || failed {
			return finish(pack, nil)
		}
		open = func(i int) bool { return again[a.Unknowns[i].Question] }
		capped = round == maxResolveRounds-1
	}
	return finish(pack, nil)
}

// The cost cap of one question (its answer and every round): no round starts
// once the question has cost the cap, nor one that, costing what the last
// one did, would pass the ceiling. Tokens count for a model without a price.
var (
	resolveCostCap      = 2.5     // USD
	resolveCostCeiling  = 3.0     // USD
	resolveTokenCap     = 600_000 // input tokens (≈ $2.5 of opus input)
	resolveTokenCeiling = 720_000 // input tokens (≈ $3)
)

// The time cap of one question: no reading round starts once the question
// has run resolveTimeCap, nor one that, taking as long as the last round
// (the first is taken to take resolveFirstRound), would end past
// resolveTimeCeiling. The first answer is on the screen by then (EventDraft);
// the rounds only add to it, and what they leave says the time ran out.
var (
	resolveTimeCap     = 240 * time.Second
	resolveTimeCeiling = 300 * time.Second
	resolveFirstRound  = 60 * time.Second
)

// llmSpend is the cost of calls: USD and input tokens.
type llmSpend struct {
	usd    float64
	tokens int
}

func (s llmSpend) add(o llmSpend) llmSpend {
	return llmSpend{s.usd + o.usd, s.tokens + o.tokens}
}

// over: the cap is reached, or another call costing next would pass the ceiling.
func (s llmSpend) over(next llmSpend) bool {
	return s.usd >= resolveCostCap || s.tokens >= resolveTokenCap ||
		s.usd+next.usd > resolveCostCeiling || s.tokens+next.tokens > resolveTokenCeiling
}

// spentOn is what a recorded call cost (nothing when it is not recorded).
func spentOn(ctx context.Context, db *sql.DB, callID string) llmSpend {
	var s llmSpend
	if callID == "" {
		return s
	}
	_ = db.QueryRowContext(ctx, `SELECT COALESCE(cost_usd, 0), COALESCE(input_tokens, 0) FROM llm_calls WHERE id = ?`, callID).Scan(&s.usd, &s.tokens)
	return s
}

// resolveState is what the rounds carry: the model's reason for each code
// rest, what each question is about (its original unknown's scope), the
// rests that left it, and the words of the user's question.
type resolveState struct {
	whys     map[string]string
	origin   map[string]map[string]bool
	outScope map[string]bool
	common   map[string]bool
}

// inIndex: a code name is a file, a symbol or a word of the pack's repositories' code.
func inIndex(ctx context.Context, db *sql.DB, pack Pack, name string) (bool, error) {
	r := &reader{ctx: ctx, db: db, snapshots: splitGroup(pack.SnapshotGroup), files: map[string]string{}}
	sites, err := r.sites(name)
	if err != nil || len(sites) > 0 {
		return len(sites) > 0, err
	}
	used, err := r.usages(name)
	return len(used) > 0, err
}

// applyResolved verifies the sentences written for each task with the same
// check as the answer; kept ones become claims and their unknown is settled
// (or keeps only its rest). It reports whether any claim was added, each rest
// with its kind (true: more code would answer it, worth another round) and the
// settled unknowns' indexes, which the caller drops (dropUnknowns) once every
// part of the round is applied.
// narrow: a later round, whose rest may only shorten the question (not ask again what was settled).
// A sentence citing a search must also match its result (searchMismatch).
// st gets the model's reason for each code rest it leaves, and the rests
// that share nothing with their original unknown (not read further).
func applyResolved(ctx context.Context, db *sql.DB, pack Pack, sent []string, tasks []resolveTask, out resolveOutput, a *Answer, narrow bool, searches map[string]searchResult, st *resolveState) ([]verify.Entry, bool, map[string]bool, map[int]bool, error) {
	again := map[string]bool{}
	vp, err := verifyPack(pack)
	if err != nil {
		return nil, false, again, nil, err
	}
	docRefs, err := docRepoRefs(ctx, db, pack)
	if err != nil {
		return nil, false, again, nil, err
	}
	var all []verify.Entry
	drop := map[int]bool{}
	used := false
	for _, r := range out.Resolved {
		n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(r.ID), "U"))
		if err != nil || n < 1 || n > len(tasks) || len(r.Answer) == 0 {
			continue
		}
		t := tasks[n-1]
		ss := make([]verify.Sentence, len(r.Answer))
		for i, s := range r.Answer {
			ss[i] = s.Sentence
		}
		res, err := verify.Check(ctx, db, vp, ss, verify.Options{Allowed: sent, Names: routeNames(pack)})
		if err != nil {
			return nil, false, again, nil, err
		}
		kept := keptIndexes(res.Log)
		keptN := 0
		var citedRefs []string // the evidence the kept sentences stand on
		for k, c := range res.Kept {
			var cited []searchResult
			for _, ref := range c.Refs {
				if sr, ok := searches[ref]; ok {
					cited = append(cited, sr)
				}
			}
			if why := searchMismatch(c.Text, cited); why != "" {
				for j := range res.Log {
					if res.Log[j].Index == kept[k] {
						res.Log[j].Status, res.Log[j].Reason, res.Log[j].Missing = verify.StatusDropped, verify.ReasonNoEvidence, []string{why}
					}
				}
				continue
			}
			keptN++
			for _, ref := range c.Refs {
				if !contains(citedRefs, ref) {
					citedRefs = append(citedRefs, ref)
				}
			}
			role := roleOf(r.Answer[kept[k]].Role)
			if role == "" || role == RoleAnswer {
				role = RoleBehavior
			}
			grade := docRepoGrade(c.Grade, c.Refs, docRefs)
			if len(cited) > 0 && grade == evidence.GradeInferred {
				grade = evidence.GradeCode // the server's search read the code itself, and the sentence matches what it found
			}
			claim := Claim{Role: role, Text: c.Text, Grade: grade, Conflict: c.Conflict, Evidence: make([]Cited, len(c.Refs))}
			for i, ref := range c.Refs {
				claim.Evidence[i] = Cited{Ref: ref, Verify: c.Checks[i]}
			}
			a.insertClaim(claim)
			used = true
		}
		all = append(all, res.Log...)
		for _, e := range res.Log {
			for _, rm := range e.Removed {
				a.Removed = append(a.Removed, Removed{Claim: e.Text, Ref: rm.Ref, Reason: reasonText(rm.Reason)})
				a.RemovedEvidence++
			}
			if e.Status != verify.StatusKept && e.Text != "" {
				a.Removed = append(a.Removed, Removed{Claim: e.Text, Reason: reasonText(e.Reason)})
				a.RemovedClaims++
			}
		}
		if keptN == 0 {
			continue
		}
		if rest := strings.TrimSpace(r.Rest); rest != "" {
			u := &a.Unknowns[t.idx]
			origin := st.origin[u.Question]
			if !narrow || utf8.RuneCountInString(rest) <= utf8.RuneCountInString(u.Question) {
				u.Question, u.FromClaim = rest, ""
			}
			code := restForCode(r.RestKind, u.Question) // false: only people answer it, no more rounds
			if origin != nil {
				st.origin[u.Question] = origin
				if code && !staysOn(scopeOf(Unknown{Question: u.Question}, st.common), origin) {
					code, st.outScope[u.Question] = false, true // the rest asks about other code: not read further
				}
			}
			again[u.Question] = code
			st.whys[u.Question] = r.RestWhy
			for _, ref := range citedRefs { // what the settled part stands on stays with it for the next round
				if !contains(u.EvidenceIDs, ref) {
					u.EvidenceIDs = append(u.EvidenceIDs, ref)
				}
			}
		} else {
			drop[t.idx] = true
		}
	}
	return all, used, again, drop, nil
}

// dropUnknowns removes the settled unknowns (indexes into a.Unknowns).
func dropUnknowns(a *Answer, drop map[int]bool) {
	if len(drop) == 0 {
		return
	}
	left := []Unknown{}
	for i, u := range a.Unknowns {
		if !drop[i] {
			left = append(left, u)
		}
	}
	a.Unknowns = left
}

// roleRank orders claims the way the answer reads.
func roleRank(role string) int {
	switch role {
	case RoleAnswer:
		return 0
	case RoleChange:
		return 1
	case RoleCheck:
		return 2
	case RoleSafe:
		return 3
	case RoleBehavior:
		return 4
	case RoleCondition:
		return 5
	case RoleNote:
		return 6
	}
	return 7
}

// insertClaim puts a claim after the last claim of its role or an earlier one.
func (a *Answer) insertClaim(c Claim) {
	at := len(a.Claims)
	for i := len(a.Claims) - 1; i >= 0; i-- {
		if roleRank(a.Claims[i].Role) <= roleRank(c.Role) {
			at = i + 1
			break
		}
		at = i
	}
	a.Claims = append(a.Claims, Claim{})
	copy(a.Claims[at+1:], a.Claims[at:])
	a.Claims[at] = c
}
