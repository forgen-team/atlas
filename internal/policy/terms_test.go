package policy

import (
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// refTermStats is termStats as it was before pairs were keyed by word
// numbers: a map entry and a full quote per pair. The test keeps it to show
// the compact version picks the same terms with the same quotes.
type refTermStats struct {
	vocab    map[string]bool
	seen     map[string]bool
	sections int
	korDF    map[string]int
	idDF     map[string]int
	pairs    map[[2]string]int
	quotes   map[[2]string]termQuote
}

func (t *refTermStats) add(sec section) {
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
		return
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

func (t *refTermStats) best(limit int) []termPair {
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

// termSections makes document sections on many small topics (a code word
// and a Korean noun seen together in a few sections) with common words,
// copied sections and a few glossary-sized ones mixed in.
func termSections(r *rand.Rand) ([]section, map[string]bool) {
	letters, syl := "abcdefghijklmnopqrstuvwxyz", []rune("바사아자차카타파하라마")
	const topics = 150
	ident := func(i int) string { return "term" + string(letters[i%26]) + string(letters[i/26%26]) }
	kor := func(i int) string { return string(syl[i%11]) + string(syl[i/11%11]) + "록" }
	vocab := map[string]bool{}
	for i := range topics {
		vocab[ident(i)] = true
	}
	common := []string{"reservationSlot", "환자메모", "공지"}
	for _, w := range words(common[0]) {
		vocab[w] = true
	}
	var secs []section
	for i := range 1500 {
		topic := r.Intn(topics)
		var lines []string
		for range 1 + r.Intn(4) {
			parts := []string{ident(topic), kor(topic)}
			if r.Intn(10) == 0 {
				parts = append(parts, ident(r.Intn(topics)), kor(r.Intn(topics)))
			}
			if r.Intn(4) == 0 {
				parts = append(parts, common[r.Intn(len(common))])
			}
			r.Shuffle(len(parts), func(a, b int) { parts[a], parts[b] = parts[b], parts[a] })
			lines = append(lines, strings.Join(parts, " "))
		}
		if i%97 == 0 { // glossary: too many words to be one topic
			for j := range 40 {
				lines = append(lines, ident(j)+" "+kor(j+1))
			}
		}
		if i%50 == 1 && len(secs) > 0 {
			lines = secs[len(secs)-1].lines // a copied section counts once
		}
		ref := docRef{source: "docs", path: fmt.Sprintf("d%d.md", i%40)}
		secs = append(secs, section{ref: ref, heading: fmt.Sprintf("h%d", i), start: 1 + i, lines: lines})
	}
	return secs, vocab
}

func TestTermStatsMatchesPerPairMaps(t *testing.T) {
	for seed := range int64(5) {
		secs, vocab := termSections(rand.New(rand.NewSource(seed)))
		got, want := newTermStats(vocab), &refTermStats{vocab: vocab, seen: map[string]bool{}, korDF: map[string]int{}, idDF: map[string]int{}, pairs: map[[2]string]int{}, quotes: map[[2]string]termQuote{}}
		for _, s := range secs {
			got.add(s)
			want.add(s)
		}
		g, w := got.best(500), want.best(500)
		if len(w) < 20 {
			t.Fatalf("seed %d: the reference found %d terms; the corpus does not exercise best", seed, len(w))
		}
		if !reflect.DeepEqual(g, w) {
			t.Fatalf("seed %d: terms differ\n got %+v\nwant %+v", seed, g, w)
		}
	}
}

func TestTermStatsQuoteDoesNotPinSection(t *testing.T) {
	text := strings.Repeat("patientMemo 환자메모 기록\n", 50)
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	ts := newTermStats(map[string]bool{"patient": true, "memo": true})
	ts.add(section{ref: docRef{path: "a.md"}, start: 1, lines: lines})
	if len(ts.lines) != 1 {
		t.Fatalf("one line holds every pair's quote, got %d lines", len(ts.lines))
	}
	l := ts.lines[0]
	if pointsInto(l.h.text, text) {
		t.Errorf("quoted line points into the section text")
	}
	for _, tk := range l.tokens {
		if pointsInto(tk.tok, text) {
			t.Errorf("token %q points into the section text", tk.tok)
		}
	}
}
