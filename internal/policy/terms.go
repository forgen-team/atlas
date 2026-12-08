package policy

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/outlang"
)

// genericWords are identifier words too common in code to name a business term.
var genericWords = set("data list item items value values type types info test tests util utils index create update delete remove " +
	"get set find fetch load save handle handler service controller module component request response result error errors config " +
	"option options param params string number boolean true false null undefined function return const export import default async " +
	"await view modal button input form table column user users base main common core model models entity entities repository dto " +
	"schema query mutation store state status props prop emit event events click change submit open close show hide check valid " +
	"name names text label title code codes date time start end next prev current new old use used make build parse format " +
	"init setup props context provider hook hooks route router routes page pages layout style class method field fields key keys " +
	"count total size length max min first last sort filter search select selected detail details target source path file files " +
	"http https json api url id ids uuid map array object promise void any this self then else when with from into")

// termStats counts code-word × Korean-word co-occurrence per document section.
type termStats struct {
	vocab    map[string]bool // code identifier words worth matching
	seen     map[string]bool // section text hashes (copied sections count once)
	sections int
	korDF    map[string]int
	idDF     map[string]int
	pairs    map[[2]string]int
	quotes   map[[2]string]termQuote
}

type termQuote struct {
	h     hit
	token string // the identifier as written in the line
}

func newTermStats(vocab map[string]bool) *termStats {
	return &termStats{vocab: vocab, seen: map[string]bool{}, korDF: map[string]int{}, idDF: map[string]int{}, pairs: map[[2]string]int{}, quotes: map[[2]string]termQuote{}}
}

var reASCIIIdent = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]{2,}`)

func (t *termStats) add(sec section) {
	h := textHash(strings.Join(sec.lines, "\n"))
	if t.seen[h] {
		return
	}
	t.seen[h] = true
	t.sections++
	ids, kors := map[string]bool{}, map[string]bool{}
	for li, line := range sec.lines {
		lineIDs := map[string]string{}
		for _, tok := range reASCIIIdent.FindAllString(line, 40) {
			for _, w := range words(tok) {
				if t.vocab[w] {
					ids[w] = true
					lineIDs[w] = tok
				}
			}
		}
		lineKor := termWords(line)
		for _, k := range lineKor {
			kors[k] = true
		}
		for w, tok := range lineIDs {
			for _, k := range lineKor {
				key := [2]string{w, k}
				if _, ok := t.quotes[key]; !ok {
					t.quotes[key] = termQuote{h: hit{ref: sec.ref, line: lineNo(sec, li), heading: sec.heading, text: line}, token: tok}
				}
			}
		}
	}
	if len(ids) > 30 || len(kors) > 300 {
		return // a glossary or code dump, not one topic
	}
	for w := range ids {
		t.idDF[w]++
		for k := range kors {
			t.pairs[[2]string{w, k}]++
		}
	}
	for k := range kors {
		t.korDF[k]++
	}
}

func lineNo(sec section, i int) int {
	if sec.ref.itemID != "" {
		return 0
	}
	return sec.start + i
}

// termPair is one term candidate.
type termPair struct {
	word, kor string
	count     int
	assoc     float64
	quote     termQuote
}

// best returns the strongest pairs: seen together in ≥ 3 sections, both
// words rare enough to name a topic (≤ 1% of sections), co-occurring at
// least 3× more often than chance (lift), each word / term used once.
func (t *termStats) best(limit int) []termPair {
	maxDF := max(5, t.sections/100)
	var all []termPair
	for key, n := range t.pairs {
		q, ok := t.quotes[key]
		di, dk := t.idDF[key[0]], t.korDF[key[1]]
		if n < 3 || !ok || dk > maxDF || di > maxDF {
			continue
		}
		lift := float64(n) * float64(t.sections) / float64(di*dk)
		if lift < 3 {
			continue
		}
		all = append(all, termPair{word: key[0], kor: key[1], count: n, assoc: math.Round(math.Log2(lift)*100) / 100, quote: q})
	}
	sort.Slice(all, func(a, b int) bool {
		x, y := all[a], all[b]
		if sx, sy := float64(x.count)*x.assoc, float64(y.count)*y.assoc; sx != sy {
			return sx > sy
		}
		return x.word+x.kor < y.word+y.kor
	})
	usedW, usedK := map[string]bool{}, map[string]bool{}
	var out []termPair
	for _, p := range all {
		if usedW[p.word] || usedK[p.kor] || len(out) >= limit {
			continue
		}
		usedW[p.word], usedK[p.kor] = true, true
		out = append(out, p)
	}
	return out
}

// codeVocab: identifier words of the latest snapshots' symbols used at
// least 3 times, 4+ letters, not generic.
func codeVocab(ctx context.Context, db *sql.DB, snaps []snap) (map[string]bool, error) {
	freq := map[string]int{}
	for _, s := range snaps {
		rows, err := db.QueryContext(ctx, `SELECT y.name FROM symbols y JOIN files f ON f.id = y.file_id WHERE f.snapshot_id = ?`, s.id)
		if err != nil {
			return nil, fmt.Errorf("symbol names: %w", err)
		}
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				rows.Close()
				return nil, err
			}
			for _, w := range words(n) {
				freq[w]++
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	out := map[string]bool{}
	for w, n := range freq {
		if n >= 3 && len(w) >= 4 && !genericWords[w] && !uiWords[w] && !isDigits(w) {
			out[w] = true
		}
	}
	return out, nil
}

func isDigits(w string) bool { return strings.Trim(w, "0123456789") == "" }

// verbEndings mark Korean words that are verb / adverb forms, not terms.
var verbEndings = []string{"거나", "하지", "하며", "하고", "하면", "해야", "하게", "지만", "는다", "된다", "있을", "없는", "있는", "때만", "전까지", "에도",
	"으며", "다", "지", "며", "면", "고", "게", "서", "을", "만", "나", "요", "함", "됨", "임"}

// termWords are the noun-like Korean words of a line.
func termWords(line string) []string {
	var out []string
	for _, w := range hangulWords(line) {
		verb := false
		for _, e := range verbEndings {
			if strings.HasSuffix(w, e) {
				verb = true
				break
			}
		}
		if !verb {
			out = append(out, w)
		}
	}
	return out
}

// termClaim is the deterministic sentence of a term candidate.
func termClaim(p termPair, l outlang.Lang) string {
	if l != outlang.KO {
		return "Code " + code(p.quote.token) + " and document term " + quoted(p.kor) + " appear in the same document section"
	}
	return "코드 " + code(p.quote.token) + " 와 문서 용어 " + quoted(p.kor) + " 이 같은 문서 절에 함께 나온다"
}
