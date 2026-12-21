package ask

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// 코드 이름이 하나도 없는 unknown(「결제 수단 추가 대화상자의 선택지 전체」)은 질문
// 낱말로 화면 파일을 찾는다: 낱말과 붙어 있는 낱말 쌍(띄어 쓴 것·붙여 쓴 것)을 색인
// 전문(템플릿 문구·한국어 주석·i18n 문자열)에서 찾고, 파일 이름은 낱말 풀이(대화상자 →
// Modal·Dialog)로 맞춰 본다. 서로 다른 낱말을 가장 많이 담은 파일 몇 개만 읽는다.

const (
	maxPhraseFiles   = 3    // files read for an unknown that names no code
	maxPhraseQueries = 16   // phrases searched per unknown
	maxPhraseRows    = 60   // files taken per phrase
	maxPhraseSpans   = 4    // ranges read per file (around the phrases)
	minPhraseCover   = 2    // different words of the unknown a file must hold
	phraseRarityCap  = 2000 // files counted for a phrase's rarity
)

// phraseGloss gives the English words a component, file or folder name uses
// for a word of the question (UI and common business words, not a question's own).
var phraseGloss = map[string][]string{
	"대화상자": {"modal", "dialog"}, "모달": {"modal"}, "팝업": {"popup", "modal", "dialog"}, "창": {"modal", "dialog", "window"},
	"화면": {"view", "page", "screen"}, "페이지": {"page", "view"}, "패널": {"panel"}, "탭": {"tab"}, "메뉴": {"menu"},
	"목록": {"list", "table"}, "표": {"table"}, "입력": {"input", "form", "field"}, "양식": {"form"}, "버튼": {"button"},
	"선택": {"select", "picker"}, "선택지": {"option", "select"}, "검색": {"search"}, "설정": {"setting", "config"},
	"추가": {"add", "create", "new"}, "수정": {"edit", "update"}, "삭제": {"delete", "remove"}, "상세": {"detail"},
	"이력": {"history"}, "내역": {"history", "list"}, "요약": {"summary"}, "계산기": {"calculator"}, "계산": {"calc"},
	"결제": {"payment", "pay"}, "수단": {"method"}, "수금": {"payment", "receipt", "checkout"}, "환불": {"refund"},
	"영수증": {"receipt"}, "분리": {"split"}, "합계": {"total", "sum"}, "금액": {"amount", "price"}, "할인": {"discount"},
	"환자": {"patient"}, "예약": {"reservation", "booking"}, "접수": {"visit", "reception"}, "견적": {"quotation"},
}

// screenExt are files that draw a screen: what a question about a dialog or a screen reads first.
var screenExt = map[string]bool{".vue": true, ".tsx": true, ".jsx": true, ".svelte": true}

// proseExt are documents, not code: never read for an unknown about code.
var proseExt = map[string]bool{".md": true, ".mdx": true, ".txt": true, ".rst": true, ".adoc": true}

// reLocaleKey is a key on a line of a message file ("addMethod": "결제 수단 추가").
var reLocaleKey = regexp.MustCompile(`^\s*["']?([A-Za-z_][A-Za-z0-9_.-]*)["']?\s*[:=]`)

// phraseHit is a file found by an unknown's words: the phrases it holds.
type phraseHit struct {
	site    codeSite
	phrases []string
	cover   int     // different words of the unknown it holds
	weight  float64 // how rare the phrases it holds are (and a screen file's bonus)
}

// phraseWords are the stems of an unknown's words, in order, without the
// words every code question uses.
func phraseWords(u Unknown) []string {
	var out []string
	for _, w := range reWord.FindAllString(u.Question+" "+u.Missing, -1) {
		s := stem(w)
		if utf8.RuneCountInString(s) < 2 || scopeStop[s] || reCodeIdent.MatchString(s) && isASCIIWord(s) && len(s) < 3 {
			continue
		}
		out = append(out, s)
	}
	return out
}

// phrases are what to search for: each pair of adjacent words, spaced and
// joined ("결제 수단", "결제수단"), then each word long enough to search alone;
// each with the words it covers.
func phrases(words []string) ([]string, map[string][]string) {
	var list []string
	covers := map[string][]string{}
	add := func(p string, ws ...string) {
		if !ftsable(p) || covers[p] != nil || len(list) >= maxPhraseQueries {
			return
		}
		list = append(list, p)
		covers[p] = ws
	}
	for i := 0; i+1 < len(words); i++ {
		a, b := words[i], words[i+1]
		if a == b {
			continue
		}
		add(a+" "+b, a, b)
		add(a+b, a, b)
	}
	for _, w := range words {
		add(w, w)
	}
	return list, covers
}

// phraseFiles finds the files an unknown naming no code is about: those
// holding the most of its different words (in their text, or in their name
// through phraseGloss), screen files first; at most maxPhraseFiles.
func (r *reader) phraseFiles(u Unknown) ([]phraseHit, error) {
	words := phraseWords(u)
	distinct := map[string]bool{}
	for _, w := range words {
		distinct[w] = true
	}
	if len(distinct) == 0 || len(r.snapshots) == 0 {
		return nil, nil
	}
	list, covers := phrases(words)
	in, args := r.in()
	type found struct {
		site    codeSite
		words   map[string]float64 // word → the rarity of the rarest phrase holding it here
		phrases []string
	}
	byPath := map[string]*found{} // one copy of a path (a submodule copied into several repositories)
	var order []string
	inCode := map[string]bool{} // words some phrase of the code holds (a word no code has is no measure of a file)
	for _, p := range list {
		var n int // files holding the phrase in the whole index (up to phraseRarityCap): its rarity
		q := ftsQuery([]string{p})
		if err := r.db.QueryRowContext(r.ctx, `SELECT count(*) FROM (SELECT 1 FROM code_fts WHERE code_fts MATCH ? LIMIT ?)`, q, phraseRarityCap).Scan(&n); err != nil {
			return nil, fmt.Errorf("ask: resolve phrase %q: %w", p, err)
		}
		if n == 0 {
			continue
		}
		for _, w := range covers[p] {
			inCode[w] = true
		}
		rarity := math.Log(1 + float64(phraseRarityCap)/float64(n))
		rows, err := r.db.QueryContext(r.ctx, `SELECT f.snapshot_id, f.path, s.source_id FROM code_fts JOIN files f ON f.id = code_fts.rowid JOIN snapshots s ON s.id = f.snapshot_id
			WHERE code_fts MATCH ? AND f.snapshot_id IN (`+in+`) AND f.excluded_reason IS NULL ORDER BY rank, f.path LIMIT ?`,
			append(append([]any{q}, args...), maxPhraseRows)...)
		if err != nil {
			return nil, fmt.Errorf("ask: resolve phrase %q: %w", p, err)
		}
		for rows.Next() {
			var s codeSite
			var src string
			if err := rows.Scan(&s.snapshot, &s.path, &src); err != nil {
				rows.Close()
				return nil, err
			}
			if proseExt[strings.ToLower(path.Ext(s.path))] || r.nf != nil && r.nf.Evidence(src, s.path) != "" {
				continue
			}
			f := byPath[s.path]
			if f == nil {
				f = &found{site: s, words: map[string]float64{}}
				byPath[s.path] = f
				order = append(order, s.path)
			}
			for _, w := range covers[p] {
				f.words[w] = max(f.words[w], rarity)
			}
			if !contains(f.phrases, p) {
				f.phrases = append(f.phrases, p)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	need := min(minPhraseCover, len(inCode))
	var hits []phraseHit
	for _, p := range order {
		f := byPath[p]
		base := strings.ToLower(path.Base(p))
		for w := range distinct { // the file's own name says the word (PaymentMethodModal: 결제·수단·대화상자)
			for _, g := range phraseGloss[w] {
				if strings.Contains(base, g) {
					f.words[w] = max(f.words[w], 1)
					break
				}
			}
		}
		if len(f.words) < need {
			continue
		}
		weight := 0.0
		for _, x := range f.words {
			weight += x
		}
		if screenExt[strings.ToLower(path.Ext(p))] {
			weight += 0.5
		}
		hits = append(hits, phraseHit{site: f.site, phrases: f.phrases, cover: len(f.words), weight: weight})
	}
	// the most of the unknown's words first; among as many, the rarest phrases
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].cover != hits[j].cover {
			return hits[i].cover > hits[j].cover
		}
		return hits[i].weight > hits[j].weight
	})
	if len(hits) > maxPhraseFiles {
		hits = hits[:maxPhraseFiles]
	}
	return hits, nil
}

// phraseSpans are the ranges of a file around the lines holding the phrases
// (its head too, when nothing of it was shown), and the message keys on those
// lines (a key is then looked for where the screen uses it).
func phraseSpans(lines []string, phrases []string, shownBefore bool) ([]span, []string) {
	var out []span
	var keys []string
	n := len(lines)
	if !shownBefore {
		out = append(out, span{1, min(n, maxResolveSpan/3)})
	}
	for i, l := range lines {
		low := strings.ToLower(l)
		for _, p := range phrases {
			if strings.Contains(low, strings.ToLower(p)) {
				out = append(out, span{max(1, i+1-resolveContext), min(n, i+1+resolveContext)})
				if m := reLocaleKey.FindStringSubmatch(l); m != nil {
					k := m[1]
					if j := strings.LastIndexByte(k, '.'); j >= 0 {
						k = k[j+1:]
					}
					if utf8.RuneCountInString(k) >= 3 && !contains(keys, k) {
						keys = append(keys, k)
					}
				}
				break
			}
		}
	}
	out = mergeSpans(out)
	if len(out) > maxPhraseSpans {
		out = out[:maxPhraseSpans]
	}
	return out, keys
}

// reMessagePath is a file of UI messages (i18n): its keys are what screens use.
var reMessagePath = regexp.MustCompile(`(?i)(^|/)(locales?|i18n|lang|langs|messages|translations?)(/|\.)`)

// messageFile: a file of UI messages, whose keys a screen uses in place of the text.
func messageFile(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".json", ".yaml", ".yml", ".properties":
		return true
	}
	return reMessagePath.MatchString(p)
}
