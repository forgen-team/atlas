package review

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/forgen-team/atlas/internal/i18n"
)

// 안내 문장의 [버튼 이름]은 실제 버튼 이름과 같은 낱말이어야 한다(정책 31 G8, atlas #125 qa:
// 영어 안내는 "[Fix, then confirm]" 인데 상세 버튼은 "Right after fixing").
func TestActionHintsUseButtonWords(t *testing.T) {
	label := func(key string) i18n.Msg {
		m, ok := i18n.Lookup(key)
		if !ok {
			t.Fatalf("no message %s", key)
		}
		return m
	}
	buttons := []i18n.Msg{label("review.act.right"), label("review.act.wrong"), label("review.act.fix")}
	bracket := regexp.MustCompile(`\[([^\]]+)\]`)
	for _, key := range []string{"review.action.recheck", "review.action.unreviewed"} {
		hint := label(key)
		for _, lang := range []struct {
			name string
			text string
			pick func(i18n.Msg) string
		}{{"en", hint.En, func(m i18n.Msg) string { return m.En }}, {"ko", hint.Ko, func(m i18n.Msg) string { return m.Ko }}} {
			for _, m := range bracket.FindAllStringSubmatch(lang.text, -1) {
				found := false
				for _, b := range buttons {
					if lang.pick(b) == m[1] {
						found = true
					}
				}
				if !found {
					t.Errorf("%s %s: [%s] is not a button label", key, lang.name, m[1])
				}
			}
		}
	}
}

// 맞는지 볼 것 행(근거 바뀜 포함)의 맞다 버튼은 카드 상세·안내와 같은 [맞아요] 다 — 행은 "Still right", 상세는 "Right" 로 갈렸다(#125 qa). 영어 낱말은 Correct (#130 qa).
func TestJudgeRowConfirmWordIsCorrect(t *testing.T) {
	for _, key := range []string{"review.act.still"} {
		if _, ok := i18n.Lookup(key); ok {
			t.Errorf("%s: 판단 행 맞다 버튼은 review.act.right 하나로 쓴다", key)
		}
	}
}

// 서버 판단 행 버튼·안내와 웹 카드 상세 버튼(웹 사전)이 같은 낱말이다 — 영어 판에서 "Correct" 와 "[Right]" 로 갈렸다(#125 qa).
func TestServerAndWebVerdictWordsMatch(t *testing.T) {
	web := map[string]string{"review.act.right": "common.verdict.confirmed", "review.act.wrong": "common.verdict.rejected", "review.act.fix": "knowledge.claim.fix"}
	files := []string{"common.ts", "knowledge.ts"}
	var src string
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "shared", "i18n", "dict", f))
		if err != nil {
			t.Fatal(err)
		}
		src += string(b)
	}
	for server, key := range web {
		// 사전은 영어 묶음이 먼저, 한국어 묶음이 뒤에 있다
		vals := regexp.MustCompile(`"`+regexp.QuoteMeta(key)+`":\s*"([^"]*)"`).FindAllStringSubmatch(src, -1)
		if len(vals) != 2 {
			t.Fatalf("%s: want en+ko entries, got %d", key, len(vals))
		}
		m, _ := i18n.Lookup(server)
		if vals[0][1] != m.En || vals[1][1] != m.Ko {
			t.Errorf("%s (web %q/%q) != %s (server %q/%q)", key, vals[0][1], vals[1][1], server, m.En, m.Ko)
		}
	}
}
