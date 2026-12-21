package terms

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
)

// Gloss thresholds: a pair counts once per document; it is kept when at
// least glossMinDocs documents write it and the identifier glosses this
// word in at least half of its glosses (so "fix(청구)", "fix(수금)" … keep
// none). A word keeps its glossPerWord most written identifiers.
const (
	glossMinDocs = 2
	glossPerWord = 3
)

// glossIgnore: identifiers that gloss a word for another reason — commit
// types ("fix(청구)"), HTTP methods, environments, formats, literals.
var glossIgnore = set("fix feat feature chore docs doc style refactor test tests perf build ci revert wip hotfix release main develop master " +
	"null true false undefined enum html json yaml csv pdf yyyymmdd yyyymm yyyy kst utc llm app prd stg dev prod local api url uri " +
	"get post put patch delete head options http https todo note optional required deprecated beta alpha new old")

// glossIgnoreKo: Korean words too general to be bridged by a gloss.
var glossIgnoreKo = set("기반 필수 선택 현재 기존 신규 공통 기본 예시 예 참고 주의 코드 파일 모드 테스트 질문 답변 설명 내용 결과 원인 " +
	"배경 목적 범위 변경 수정 추가 삭제 확인 처리 사용 적용 구현 문서 항목 값 이름 형식 단계 버전 운영 개발 오늘 내일 당신")

type cached struct {
	stamp string
	x     *Expander
	code  *codeIndex
}

var (
	cacheMu sync.Mutex
	cache   = map[*sql.DB]cached{}
)

// Forget lets go of what was read from db (a closed workspace database).
func Forget(db *sql.DB) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	delete(cache, db)
}

// Load is the workspace's expander: its term cards, the glosses of its
// documents, tickets and PRs (and markdown files of the latest snapshots)
// and the code names of the latest snapshots (romanized words, roman.go).
// Glosses and code names are read again only when those change.
func Load(ctx context.Context, db *sql.DB) (*Expander, error) {
	cards, guessed, err := cardSynonyms(ctx, db)
	if err != nil {
		return nil, err
	}
	stamp, err := textStamp(ctx, db)
	if err != nil {
		return nil, err
	}
	cacheMu.Lock()
	c, ok := cache[db]
	cacheMu.Unlock()
	if !ok || c.stamp != stamp {
		glosses, err := readGlosses(ctx, db)
		if err != nil {
			return nil, err
		}
		code, err := readCodeIndex(ctx, db)
		if err != nil {
			return nil, err
		}
		c = cached{stamp: stamp, x: New(nil, glosses), code: code}
		cacheMu.Lock()
		cache[db] = c
		cacheMu.Unlock()
	}
	// a guessed card's words stay the card's (same terms), said as a gloss
	only := map[string]bool{}
	for w, ids := range guessed {
		if _, sure := cards[w]; !sure {
			only[w] = true
		}
		cards[w] = append(cards[w], ids...)
	}
	x := New(cards, c.x.glosses)
	x.code, x.ctx, x.guessed = c.code, ctx, only
	return x, nil
}

// cardSynonyms reads term cards (label, aliases → codeIdentifiers). A card
// the extractor proposed from co-occurrence alone and no one has confirmed
// (용어 후보: 부도 ↔ appointments — 부도 is said near appointments, it does
// not name them) is a guess like a document gloss: it is returned apart, in
// guessed. Its words still give the card's code names; a word only such
// cards hold is said to come from a gloss (Expander.guessed).
func cardSynonyms(ctx context.Context, db *sql.DB) (out, guessed map[string][]string, err error) {
	rows, err := db.QueryContext(ctx, `SELECT body_json, status, origin FROM cards WHERE kind = 'term' AND archived_at IS NULL AND status <> 'rejected' ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out, guessed = map[string][]string{}, map[string][]string{}
	for rows.Next() {
		var raw, status, origin string
		if err := rows.Scan(&raw, &status, &origin); err != nil {
			return nil, nil, err
		}
		var body struct {
			Term         *termBody `json:"term"`
			Cooccurrence *float64  `json:"cooccurrence"`
			termBody
		}
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			log.Printf("terms: term card body is not JSON, its synonyms are skipped: %v", err)
			continue
		}
		t := body.termBody
		if body.Term != nil {
			t = *body.Term
		}
		dst := out
		if body.Cooccurrence != nil && status != "confirmed" && origin == "extracted" {
			dst = guessed
		}
		for _, name := range append([]string{t.Label}, t.Aliases...) {
			if name = strings.TrimSpace(name); name != "" && len(t.CodeIdentifiers) > 0 {
				dst[name] = append(dst[name], t.CodeIdentifiers...)
			}
		}
	}
	return out, guessed, rows.Err()
}

type termBody struct {
	Label           string   `json:"label"`
	Aliases         []string `json:"aliases"`
	CodeIdentifiers []string `json:"codeIdentifiers"`
}

// docFiles are the markdown files of the latest done snapshot of each source.
const docFiles = `SELECT b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
	WHERE f.excluded_reason IS NULL AND (lower(f.path) LIKE '%.md' OR lower(f.path) LIKE '%.mdx')
	AND f.snapshot_id IN (SELECT s.id FROM snapshots s WHERE s.status = 'done' AND s.id = (SELECT s2.id FROM snapshots s2
		WHERE s2.source_id = s.source_id AND s2.status = 'done' ORDER BY s2.taken_at DESC, s2.id DESC LIMIT 1))`

// textStamp changes when the texts glosses are read from change.
func textStamp(ctx context.Context, db *sql.DB) (string, error) {
	var items, maxItem int64
	var latest string
	err := db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(rowid), 0) FROM raw_items`).Scan(&items, &maxItem)
	if err == nil {
		err = db.QueryRowContext(ctx, `SELECT COALESCE(group_concat(id), '') FROM (SELECT id FROM snapshots WHERE status = 'done' ORDER BY id)`).Scan(&latest)
	}
	if err != nil {
		return "", fmt.Errorf("terms: stamp: %w", err)
	}
	return fmt.Sprintf("%d/%d/%s", items, maxItem, latest), nil
}

// readGlosses counts "한글(ident)" and "ident(한글)" pairs over the texts.
func readGlosses(ctx context.Context, db *sql.DB) (map[string][]string, error) {
	g := newGlossCount()
	for _, q := range []string{`SELECT COALESCE(title, '') || char(10) || body FROM raw_items ORDER BY rowid`, docFiles} {
		rows, err := db.QueryContext(ctx, q)
		if err != nil {
			return nil, fmt.Errorf("terms: glosses: %w", err)
		}
		for rows.Next() {
			var text string
			if err := rows.Scan(&text); err != nil {
				rows.Close()
				return nil, err
			}
			g.add(text)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return g.pairs(), nil
}

type glossCount struct {
	docs  map[[2]string]int // (Korean word, lower identifier) → documents
	perID map[string]int    // lower identifier → glosses of any word
	name  map[string]string // lower identifier → first spelling seen
}

func newGlossCount() *glossCount {
	return &glossCount{docs: map[[2]string]int{}, perID: map[string]int{}, name: map[string]string{}}
}

// add counts the glosses of one text, each pair once.
func (g *glossCount) add(text string) {
	seen := map[[2]string]bool{}
	scanGlosses(text, func(ko, id string) {
		low := strings.ToLower(id)
		if glossIgnore[low] || glossIgnoreKo[ko] || stopwords[ko] || isHexHash(low) {
			return
		}
		k := [2]string{ko, low}
		if seen[k] {
			return
		}
		seen[k] = true
		g.docs[k]++
		g.perID[low]++
		if _, ok := g.name[low]; !ok {
			g.name[low] = id
		}
	})
}

// pairs keeps the glosses above the thresholds: word → identifiers, most written first.
func (g *glossCount) pairs() map[string][]string {
	type cand struct {
		id   string
		docs int
	}
	byWord := map[string][]cand{}
	for k, n := range g.docs {
		if n >= glossMinDocs && 2*n >= g.perID[k[1]] {
			byWord[k[0]] = append(byWord[k[0]], cand{g.name[k[1]], n})
		}
	}
	out := map[string][]string{}
	for word, list := range byWord {
		sort.Slice(list, func(i, j int) bool {
			if list[i].docs != list[j].docs {
				return list[i].docs > list[j].docs
			}
			return list[i].id < list[j].id
		})
		for _, c := range list[:min(len(list), glossPerWord)] {
			out[word] = append(out[word], c.id)
		}
	}
	return out
}
