package ask

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// addIndexedFile is addCodeFile with the file in the full-text code index too.
func addIndexedFile(t *testing.T, d *sql.DB, path, body string) {
	t.Helper()
	addCodeFile(t, d, path, body, nil)
	if _, err := d.Exec(`INSERT INTO code_fts (rowid, path, content) SELECT id, path, ? FROM files WHERE path = ?`, body, path); err != nil {
		t.Fatal(err)
	}
}

const paymentModal = `<template>
  <Modal title="결제 수단 추가">
    <!-- 결제 수단 선택지: 현금·카드 -->
    <Option v-for="o in PAYMENT_OPTIONS" :key="o" :label="o" />
  </Modal>
</template>
<script setup>
const PAYMENT_OPTIONS = ['현금', '카드']
</script>
`

// addPaymentFiles: the dialog the question means, a file holding only one of
// its words, and a document holding all of them (prose is never read).
func addPaymentFiles(t *testing.T, d *sql.DB) {
	addIndexedFile(t, d, "src/views/billing/PaymentMethodModal.vue", paymentModal)
	addIndexedFile(t, d, "src/utils/money.ts", "// 결제 금액을 원 단위로 맞춘다\nexport const round = (n: number) => Math.round(n)\n")
	addIndexedFile(t, d, "docs/billing.md", "# 결제 수단 추가 대화상자\n선택지는 현금과 카드.\n")
}

func TestPhrases(t *testing.T) {
	words := phraseWords(Unknown{Question: "결제 수단 추가 대화상자의 선택지 전체는 무엇인가요?"})
	if strings.Join(words, " ") != "결제 수단 추가 대화상자 선택지 전체 무엇인가요" && !strings.HasPrefix(strings.Join(words, " "), "결제 수단 추가 대화상자 선택지") {
		t.Fatalf("words %q", words)
	}
	list, covers := phrases(words)
	for _, want := range []string{"결제 수단", "결제수단", "수단 추가", "대화상자"} {
		if covers[want] == nil {
			t.Errorf("phrase %q missing from %q", want, list)
		}
	}
	if covers["결제"] != nil {
		t.Errorf("a 2-letter word is not searched alone (the trigram index cannot): %q", list)
	}
}

// An unknown naming no code finds the screen its words are in: the dialog,
// not a file with one of its words, nor a document.
func TestPhraseFilesFindScreen(t *testing.T) {
	d := openDB(t)
	addPaymentFiles(t, d)
	var snap string
	if err := d.QueryRow(`SELECT id FROM snapshots LIMIT 1`).Scan(&snap); err != nil {
		t.Fatal(err)
	}
	r := &reader{ctx: ctx, db: d, snapshots: []string{snap}, files: map[string]string{}}
	hits, err := r.phraseFiles(Unknown{Question: "결제 수단 추가 대화상자의 선택지 전체는 무엇인가요?"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].site.path != "src/views/billing/PaymentMethodModal.vue" {
		t.Fatalf("hits %+v, want the dialog only", hits)
	}
	// one word the code has and one it has not ("행을"): the one word is enough
	addIndexedFile(t, d, "src/desk/jeju.ts", "// 지역지원금 줄 추가\nexport const addJejuRow = () => 1\n")
	jeju, err := r.phraseFiles(Unknown{Question: "지역지원금 행을 화면에서 만드는 부분"})
	if err != nil {
		t.Fatal(err)
	}
	if len(jeju) != 1 || jeju[0].site.path != "src/desk/jeju.ts" {
		t.Errorf("hits %+v, want the file holding the one word the code has", jeju)
	}
	spans, _ := phraseSpans(strings.Split(paymentModal, "\n"), hits[0].phrases, true)
	if len(spans) == 0 || spans[0].start > 2 {
		t.Errorf("spans %+v must hold the dialog's title line", spans)
	}
}

// A "not seen" entry naming no code is tried from the screen its words are
// in; settled there, it leaves Unseen.
func TestUnseenWithoutCodeNamesIsTried(t *testing.T) {
	d := openDB(t)
	addPaymentFiles(t, d)
	const seen = "결제 수단 추가 대화상자의 선택지 전체"
	e, f := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			code := refIn(user, "token.ts")
			out, _ := json.Marshal(map[string]any{
				"answer":   []any{claim("`createAuthToken` 이 토큰을 만든다.", code)},
				"unknowns": []any{},
				"unseen":   []string{seen, "운영 환경의 토큰 발급 횟수"},
			})
			return string(out)
		}
		if strings.Contains(user, "docs/billing.md") {
			t.Errorf("a document was read for code")
		}
		out, _ := json.Marshal(map[string]any{"resolved": []any{map[string]any{
			"id":     openID(user, seen),
			"answer": []any{map[string]any{"text": "`PAYMENT_OPTIONS` 는 현금과 카드를 둔다.", "evidenceIds": []string{refIn(user, "PaymentMethodModal.vue")}}},
		}}})
		return string(out)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Hits.Load(); got != 2 {
		t.Errorf("calls %d, want 2 (the answer and one round)", got)
	}
	if strings.Join(turn.Answer.Unseen, "|") != "운영 환경의 토큰 발급 횟수" {
		t.Errorf("unseen %q: the screen one is settled, the other stays", turn.Answer.Unseen)
	}
	found := false
	for _, c := range turn.Answer.Claims {
		found = found || strings.Contains(c.Text, "PAYMENT_OPTIONS")
	}
	if !found {
		t.Errorf("the settled entry is a claim: %+v", turn.Answer.Claims)
	}
}

// No round starts once the question has cost the cap, nor one that would
// pass the ceiling; what is left says the cost limit was reached.
func TestCostCapStopsRounds(t *testing.T) {
	defer func(c, x float64) { resolveCostCap, resolveCostCeiling = c, x }(resolveCostCap, resolveCostCeiling)
	// a fake call costs 1000 input and 200 output opus tokens: $0.008
	for _, c := range []struct {
		name      string
		cap, ceil float64
		calls     int32
	}{
		{"cap reached after two rounds ($0.024 ≥ $0.02)", 0.02, 1, 3},
		{"the next round would pass the ceiling ($0.016 + $0.008 > $0.015)", 1, 0.015, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := openDB(t)
			e, f := chainEngine(t, d, func(int) bool { return true })
			resolveCostCap, resolveCostCeiling = c.cap, c.ceil
			turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
			if err != nil {
				t.Fatal(err)
			}
			if got := f.Hits.Load(); got != c.calls {
				t.Errorf("calls %d, want %d (the answer's cost counts)", got, c.calls)
			}
			if len(turn.Answer.Unseen) != 1 || !strings.Contains(turn.Answer.Unseen[0], "못 푼 이유: 비용 한도에 닿음") {
				t.Errorf("unseen %q must say the cost limit was reached", turn.Answer.Unseen)
			}
		})
	}
}

func TestLLMSpendOver(t *testing.T) {
	if (llmSpend{usd: resolveCostCap - 0.01}).over(llmSpend{}) || !(llmSpend{usd: resolveCostCap}).over(llmSpend{}) ||
		!(llmSpend{tokens: resolveTokenCap}).over(llmSpend{}) || !(llmSpend{usd: 2}).over(llmSpend{usd: resolveCostCeiling - 1.9}) {
		t.Error("over: at the cap in USD or in input tokens, or past the ceiling with the next call")
	}
}

// No round starts once the question has run its time, nor one that would end
// past the ceiling; what is left says the time ran out. The first answer goes
// out as a draft before the rounds, then the verified one.
func TestTimeCapStopsRounds(t *testing.T) {
	defer func(c, x, f time.Duration, s func(time.Time) time.Duration) {
		resolveTimeCap, resolveTimeCeiling, resolveFirstRound, askSince = c, x, f, s
	}(resolveTimeCap, resolveTimeCeiling, resolveFirstRound, askSince)
	for _, c := range []struct {
		name             string
		cap, ceil, first time.Duration
		calls            int32
		timeUp           bool
	}{
		// each call is taken to take a minute
		{"time cap reached after two rounds (3m ≥ 3m)", 3 * time.Minute, time.Hour, time.Minute, 3, true},
		{"the next round would end past the ceiling (2m + 1m > 2m30s)", time.Hour, 150 * time.Second, time.Minute, 2, true},
		{"time enough: the rounds run", time.Hour, 2 * time.Hour, time.Minute, 6, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := openDB(t)
			e, f := chainEngine(t, d, func(int) bool { return true })
			resolveTimeCap, resolveTimeCeiling, resolveFirstRound = c.cap, c.ceil, c.first
			askSince = func(time.Time) time.Duration { return time.Duration(f.Hits.Load()) * time.Minute }
			var events []string
			turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(ev Event) {
				name := ev.Type
				if ev.Type == EventStatus {
					name += ":" + ev.Data.(map[string]string)["phase"]
				}
				events = append(events, name)
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := f.Hits.Load(); got != c.calls {
				t.Errorf("calls %d, want %d", got, c.calls)
			}
			timeUp := len(turn.Answer.Unseen) == 1 && strings.Contains(turn.Answer.Unseen[0], "못 푼 이유: 시간 한도에 닿음")
			if timeUp != c.timeUp {
				t.Errorf("unseen %q: time limit said %v, want %v", turn.Answer.Unseen, timeUp, c.timeUp)
			}
			got := strings.Join(events, " ")
			if !strings.Contains(got, "draft status:reading") || strings.Index(got, "draft") > strings.Index(got, EventVerified) {
				t.Errorf("events %q: the draft and the reading phase come before the verified answer", got)
			}
		})
	}
}
