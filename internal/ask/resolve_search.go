package ask

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/forgen-team/atlas/internal/evidence"
	"github.com/forgen-team/atlas/internal/outlang"
)

// 사용처·부재 주장(「X 는 A, B 에서만 쓰인다」「X 는 어디서도 쓰이지 않는다」「X 는 F 에
// 나오지 않는다」)은 서버가 실행한 코드 검색 결과를 근거(검색 근거)로 붙여야 하고, 그
// 결과와 맞을 때만 남는다. 모델은 검색하지 못하고 결과를 지어낼 수도 없다.

// Bounds of the searches of one unknown.
const (
	maxSearchTerms      = 4   // identifiers (or question words) searched
	maxSearchScopeFiles = 3   // files or functions searched one by one (named ones, the evidence's files)
	maxSearchCandidates = 400 // index candidates confirmed word by word; more makes the result incomplete
)

// searchResult is one search the server ran: a name in the whole index of
// the pack's repositories (file "") or in one file.
type searchResult struct {
	term     string
	file     string   // "" = the whole index
	symbol   string   // the function searched within the file ("" = the whole file)
	from, to int      // its lines
	files    []string // paths holding the name as a whole word (whole index)
	lines    []int    // lines holding it (one file)
	complete bool     // every candidate was confirmed
}

func (s searchResult) found() bool { return len(s.files) > 0 || len(s.lines) > 0 }

// quote is the search evidence's text, in the answer's language: what was
// searched, where, and what came back.
func (s searchResult) quote(repos []string, lang outlang.Lang) string {
	ko := lang == outlang.KO
	if s.file != "" {
		where := s.file + " (whole file)"
		if ko {
			where = s.file + " 전체"
		}
		if s.symbol != "" {
			where = fmt.Sprintf(lang.Pick("`%s` (%s lines %d-%d)", "`%s` (%s %d~%d행)"), s.symbol, s.file, s.from, s.to)
		}
		if len(s.lines) == 0 {
			return fmt.Sprintf(lang.Pick("code search `%s` in %s: not found", "코드 검색 `%s` — %s: 찾지 못함"), s.term, where)
		}
		ls := make([]string, len(s.lines))
		for i, l := range s.lines {
			ls[i] = strconv.Itoa(l)
		}
		return fmt.Sprintf(lang.Pick("code search `%s` in %s: found on lines %s", "코드 검색 `%s` — %s: %s행에서 찾음"), s.term, where, strings.Join(ls, ", "))
	}
	scope := fmt.Sprintf(lang.Pick("code search `%s` in every indexed file of %s (tests and generated files left out)", "코드 검색 `%s` — %s 저장소의 색인된 모든 파일(테스트·생성 파일 제외)"), s.term, strings.Join(repos, ", "))
	switch {
	case !s.complete:
		return fmt.Sprintf(lang.Pick("%s: too many places, list not complete: %s …", "%s: 너무 많아 목록이 완전하지 않음: %s …"), scope, strings.Join(s.files, ", "))
	case len(s.files) == 0:
		return scope + lang.Pick(": found in no file", ": 어느 파일에서도 찾지 못함")
	}
	return fmt.Sprintf(lang.Pick("%s: found in %d files: %s", "%s: 파일 %d개에서 찾음: %s"), scope, len(s.files), strings.Join(s.files, ", "))
}

// searchIndex finds the files of the pack's snapshots holding term as a
// whole word: the trigram index gives candidates, each one is confirmed on
// its text (so a longer name holding the term does not count).
func (r *reader) searchIndex(term string) (searchResult, error) {
	res := searchResult{term: term, complete: true}
	if len(r.snapshots) == 0 || len([]rune(term)) < 3 {
		res.complete = false
		return res, nil
	}
	in, args := r.in()
	rows, err := r.db.QueryContext(r.ctx, `SELECT f.snapshot_id, f.path, s.source_id FROM code_fts JOIN files f ON f.id = code_fts.rowid JOIN snapshots s ON s.id = f.snapshot_id
		WHERE code_fts MATCH ? AND f.snapshot_id IN (`+in+`) AND f.excluded_reason IS NULL ORDER BY f.path LIMIT ?`,
		append(append([]any{ftsQuery([]string{term})}, args...), maxSearchCandidates+1)...)
	if err != nil {
		return res, fmt.Errorf("ask: code search %q: %w", term, err)
	}
	var cands []codeSite
	for rows.Next() {
		var s codeSite
		var src string
		if err := rows.Scan(&s.snapshot, &s.path, &src); err != nil {
			rows.Close()
			return res, err
		}
		if r.nf != nil && r.nf.Evidence(src, s.path) != "" {
			continue
		}
		cands = append(cands, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return res, err
	}
	if len(cands) > maxSearchCandidates {
		cands, res.complete = cands[:maxSearchCandidates], false
	}
	for _, c := range cands {
		if contains(res.files, c.path) {
			continue
		}
		content, ok, err := r.content(c.snapshot, c.path)
		if err != nil {
			return res, err
		}
		if ok && len(linesWith(content, term)) > 0 {
			res.files = append(res.files, c.path)
		}
	}
	sort.Strings(res.files)
	if len(res.files) > maxSearchFiles {
		res.files, res.complete = res.files[:maxSearchFiles], false
	}
	return res, nil
}

// searchFile finds term as a whole word in one file, or within one
// function of it (a site with lines: "not in the payload that function builds").
func (r *reader) searchFile(site codeSite, term string) (searchResult, bool, error) {
	content, ok, err := r.content(site.snapshot, site.path)
	if err != nil || !ok {
		return searchResult{}, false, err
	}
	res := searchResult{term: term, file: site.path, complete: true}
	if site.start <= 0 {
		res.lines = linesWith(content, term)
		return res, true, nil
	}
	_, res.symbol, _ = strings.Cut(site.symbol, "#")
	if res.symbol == "" {
		res.symbol = site.symbol
	}
	res.from, res.to = site.start, max(site.end, site.start)
	for _, l := range linesWith(content, term) {
		if l >= res.from && l <= res.to {
			res.lines = append(res.lines, l)
		}
	}
	return res, true, nil
}

func linesWith(content, term string) []int {
	var out []int
	for i, l := range strings.Split(content, "\n") {
		if wordIn(l, term) {
			out = append(out, i+1)
		}
	}
	return out
}

// searchEvidence is a search result as pack evidence (a computed fact, like
// the impact map's).
func searchEvidence(ws string, s searchResult, repos []string, lang outlang.Lang) evidence.Evidence {
	return evidence.Evidence{WorkspaceID: ws, Kind: evidence.KindMetric, Quote: s.quote(repos, lang), DerivedFrom: "search", State: evidence.StateLive}
}

// repoNames are the repositories of the pack's snapshots.
func (r *reader) repoNames() ([]string, error) {
	if r.repos != nil || len(r.snapshots) == 0 {
		return r.repos, nil
	}
	in, args := r.in()
	rows, err := r.db.QueryContext(r.ctx, `SELECT DISTINCT so.name FROM snapshots s JOIN sources so ON so.id = s.source_id WHERE s.id IN (`+in+`) ORDER BY so.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	r.repos = []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		r.repos = append(r.repos, n)
	}
	return r.repos, rows.Err()
}

// --- checking a claim that cites a search ---

var (
	// reFileName is a file name written in a sentence.
	reFileName = regexp.MustCompile(`[\p{L}\p{N}_@.\-/]+\.(?:ts|tsx|js|jsx|mjs|cjs|vue|svelte|go|py|java|kt|rb|php|cs|swift|rs|scala|sql|json|ya?ml|graphql|proto)\b`)
	// reExclusive marks "only in / nowhere but": the sentence claims the whole result.
	reExclusive = regexp.MustCompile(`(?i)에서만|에만|뿐|외에|외에서는|말고|밖에|\bonly\b|\bexcept\b|\bother than\b|\belse\b`)
	// reClauseBreak splits a sentence into its parts: "A 에서만 쓰이고 B 에는 없다",
	// "used only in A, but not in B" (a list "A, B" stays one part).
	reClauseBreak = regexp.MustCompile(`(?i)(?:고|며|지만|으나|는데)\s+|;\s*|,?\s+(?:but|while|whereas)\s+`)
	// reAbsent marks "not used / not in / none".
	reAbsent = regexp.MustCompile(`(?i)없|않|\bno\b|\bnot\b|\bnowhere\b|\bnone\b|\bnever\b`)
	// reFileCount is "N개 파일" / "N files".
	reFileCount = regexp.MustCompile(`(?i)(\d+)\s*(?:개\s*(?:의\s*)?파일|files?\b)`)
	// reLineList is "92, 353, 415행" / "lines 92, 353 and 415".
	reLineList = regexp.MustCompile(`(?i)((?:\d+\s*(?:,|와|과|및|and)\s*)*\d+)\s*(?:번째\s*)?(?:행|줄)|\blines?\s+((?:\d+\s*(?:,|and)\s*)*\d+)`)
	reNumber   = regexp.MustCompile(`\d+`)
)

// sameFile: a file name of a sentence names path (whole path, a tail of it, or its base name).
func sameFile(name, path string) bool {
	name = strings.TrimPrefix(name, "./")
	return name == path || strings.HasSuffix(path, "/"+name)
}

// lineNumbers are the line numbers a sentence states.
func lineNumbers(text string) []int {
	var out []int
	for _, m := range reLineList.FindAllStringSubmatch(text, -1) {
		for _, n := range reNumber.FindAllString(m[1]+" "+m[2], -1) {
			v, _ := strconv.Atoi(n)
			out = append(out, v)
		}
	}
	return out
}

func hasInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// searchMismatch tells why a sentence does not match the searches it cites
// ("" when it does):
//   - every file it names was found by a cited search (a searched file that
//     did not have the name may be named only in a "not" sentence);
//   - every line number it states was found; a file count is the number found;
//   - "only / nowhere else" over the index needs a complete list and names
//     exactly the files found; "not used" names exactly those (none when
//     nothing was found);
//   - "not in this file" needs the search of that file to find nothing, and
//     "only on these lines" names every line found;
//   - a plain "is used" sentence needs a search that found something.
func searchMismatch(text string, cited []searchResult) string {
	if len(cited) == 0 {
		return ""
	}
	named := reFileName.FindAllString(text, -1)
	exclusive, absent := reExclusive.MatchString(text), reAbsent.MatchString(text)
	negative := exclusive || absent
	// each part on its own: a file named in a "not in" part (no "only") was
	// searched and the name was not found there; in any other part, it was found
	for _, part := range reClauseBreak.Split(text, -1) {
		notIn := reAbsent.MatchString(part) && !reExclusive.MatchString(part)
		for _, n := range reFileName.FindAllString(part, -1) {
			if why := fileMismatch(n, notIn, cited); why != "" {
				return why
			}
		}
	}
	for _, m := range reFileCount.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.Atoi(m[1])
		match := false
		for _, s := range cited {
			if s.file == "" && s.complete && len(s.files) == n {
				match = true
			}
		}
		if !match {
			return "a file count the search did not give: " + m[0]
		}
	}
	lines := lineNumbers(text)
	var foundLines []int
	foundIn := 0
	for _, s := range cited {
		foundLines = append(foundLines, s.lines...)
		if s.file != "" && s.found() {
			foundIn++
		}
	}
	for _, l := range lines {
		if !hasInt(foundLines, l) {
			return "a line the search did not give: " + strconv.Itoa(l)
		}
	}
	if !negative {
		for _, s := range cited {
			if s.found() {
				return ""
			}
		}
		return "the search found nothing"
	}
	for _, s := range cited {
		if !s.complete {
			return "the search list is not complete"
		}
		if s.file != "" {
			switch {
			case s.found() && !exclusive:
				return "the search found it in " + s.file
			case s.found() && len(lines) > 0 && foundIn == 1:
				for _, l := range s.lines {
					if !hasInt(lines, l) {
						return "the search also found it on line " + strconv.Itoa(l)
					}
				}
			}
			continue
		}
		for _, f := range s.files {
			hit := false
			for _, n := range named {
				if sameFile(n, f) {
					hit = true
				}
			}
			if !hit {
				return "the search also found it in " + f
			}
		}
	}
	return ""
}

// fileMismatch tells why a file named in a sentence part does not match the
// searches: a "not in" part needs a search covering the file that did not
// find the name there; any other part needs a search that found it there.
func fileMismatch(name string, notIn bool, cited []searchResult) string {
	covered, found := false, false
	for _, s := range cited {
		if s.file != "" && sameFile(name, s.file) {
			covered = true
			found = found || s.found()
		}
		if s.file == "" && s.complete {
			covered = true
		}
		for _, f := range s.files {
			if sameFile(name, f) {
				covered, found = true, true
			}
		}
	}
	switch {
	case notIn && found:
		return "the search found it in " + name
	case notIn && !covered:
		return "no search of " + name
	case !notIn && !found:
		return "a file the search did not find: " + name
	}
	return ""
}

// usageQuestion: an unknown that asks where something is used or whether it is.
var reUsageQuestion = regexp.MustCompile(`(?i)어디|쓰이|쓰나|사용|있나|있는지|없나|채우는 곳|처리하는|where|used|uses|any other|anywhere`)
