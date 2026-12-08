package policy

import (
	"database/sql"
	"strings"
	"testing"
)

// A document rule's value counts only with its topic: topic words and the
// value in the same function → strong, in the same file → weak, else none
// (DESIGN §12.1 "문서 규칙 코드 대조").
func TestDocRuleGrades(t *testing.T) {
	at := func(kind, path, symbol, note string, start int, lits ...string) Signal {
		s := Signal{Kind: kind, Source: "app", Path: path, Symbol: symbol, Note: note, Start: start, End: start, Literals: lits, Hash: path + symbol}
		if kind == SigTest {
			s.Name, s.Text = lits[0], lits[0] // as the scanner keeps a test title
		}
		return s
	}
	sigs := []Signal{
		at(SigConstant, "src/booking/cancel.ts", "src/booking/cancel.ts#CANCEL_DEADLINE", "예약 취소 마감(분)", 2, "CANCEL_DEADLINE", "30"),
		at(SigConstant, "src/booking/refund.ts", "src/booking/refund.ts#REFUND_WINDOW_MS", "결제 후 환불 가능 기간", 2, "REFUND_WINDOW_MS", "604_800"),
		// the value in one function, the topic words in another of the same file
		at(SigCondition, "src/billing/point.ts", "src/billing/point.ts#expire", "", 3, "age > 365"),
		at(SigMessage, "src/billing/point.ts", "src/billing/point.ts#label", "포인트 소멸 안내", 20),
		// a test title states the value with its unit
		at(SigTest, "src/chat/edit.spec.ts", "", "", 5, "메시지 수정은 전송 후 10분까지 된다"),
		at(SigTest, "src/chat/edit.spec.ts", "", "", 40, "메시지 보관은 10일 동안이다"),
		// a number inside a code string is no value; common words name no topic
		at(SigConstant, "src/misc/code.ts", "src/misc/code.ts#ROOM", "다시 확인 방 번호", 1, "ROOM", "'A-45'"),
		at(SigConstant, "src/misc/retry.ts", "src/misc/retry.ts#RETRY", "다시 확인", 1, "RETRY", "3"),
	}
	for i := range 6 {
		sigs = append(sigs, at(SigConstant, "src/other/f"+string(rune('a'+i))+".ts", "", "다시 확인 화면", 1, "X", "1"))
	}
	ix := newCodeIndex(sigs)
	cases := []struct {
		phrase, num, unit, want string
	}{
		{"예약 취소는 주문 30분 전까지만 가능하다.", "30", "분", RuleStrong},
		{"환불은 결제 7일 이내에만 가능하다.", "7", "일", RuleStrong}, // 604,800 seconds
		{"포인트는 적립 후 365일이 지나면 소멸해야 한다.", "365", "일", RuleWeak},
		{"메시지는 전송 후 10분 이내에만 수정할 수 있다.", "10", "분", RuleStrong},
		{"방 번호는 45자 이하여야 한다.", "45", "자", RuleNone},
		{"다시 확인은 3회까지만 가능하다.", "3", "회", RuleNone},
		{"쿠폰은 발급 후 90일이 지나면 만료된다.", "90", "일", RuleNone},
	}
	for _, c := range cases {
		keys := ruleKeys(c.phrase, nil)
		if got := ix.match(c.num, c.unit, "", keys, nil); got.grade != c.want {
			t.Errorf("%q (keys %v): %s %v, want %s", c.phrase, keys, got.grade, got.keys, c.want)
		}
	}
	// the unit must agree in Korean text: "10일" is not "10분"
	if got := ix.match("10", "초", "", ruleKeys("메시지는 전송 후 10초 이내에만 수정할 수 있다.", nil), nil); got.grade == RuleStrong {
		t.Errorf("10초 should not match a 10분 / 10일 test title: %+v", got)
	}
}

func TestRuleValuesAndKeys(t *testing.T) {
	if got := strings.Join(ruleValues("5", "분"), ","); got != "5,300,300000" {
		t.Errorf("5분 → %s", got)
	}
	if got := strings.Join(ruleValues("3", "세"), ","); got != "3,36" {
		t.Errorf("3세 → %s", got)
	}
	keys := ruleKeys("`staleTime` 은 15초마다 다시 받아야 한다", map[string][]string{"다시": {"retry"}})
	for _, k := range []string{"stale", "retry"} {
		if !contains(keys, k) {
			t.Errorf("keys %v should hold %s", keys, k)
		}
	}
	if contains(keys, "time") || contains(keys, "받아야") {
		t.Errorf("generic / predicate words are no topic: %v", keys)
	}
}

const (
	cancelCode = "// 예약 취소 마감(분)\nexport const CANCEL_DEADLINE_MIN = 30\n"
	refundCode = "// 결제 후 환불 가능 기간(초)\nexport const REFUND_WINDOW_SEC = 604_800\n"
	bookingDoc = "# 예약\n예약 취소는 주문 30분 전까지만 가능하다.\n환불은 결제 7일 이내에만 가능하다.\n쿠폰은 발급 후 90일 지나면 사용할 수 없다.\n"
)

func explainLinks(t *testing.T, db *sql.DB, cardID string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM links WHERE rel = 'explains' AND to_kind = 'card' AND to_id = ?`, cardID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Strong rules link to the policy card stating their value (a card a person
// reviewed is left alone); the rest become "구현 확인 안 됨" questions.
func TestDocRulesBackPolicyCards(t *testing.T) {
	db := openDB(t)
	app := addSource(t, db, "app")
	putSnapshot(t, db, app, "c1", map[string]string{"src/booking/cancel.ts": cancelCode, "src/booking/refund.ts": refundCode},
		[]sym{{"src/booking/cancel.ts", "CANCEL_DEADLINE_MIN", 2, 2}, {"src/booking/refund.ts", "REFUND_WINDOW_SEC", 2, 2}})
	run(t, db)
	cancel, refund := candidateBy(t, db, "#CANCEL_DEADLINE_MIN"), candidateBy(t, db, "#REFUND_WINDOW_SEC")
	if cancel.CardID == "" || refund.CardID == "" {
		t.Fatalf("policy cards first: %+v %+v", cancel, refund)
	}
	mustExec(t, db, `UPDATE cards SET status = 'confirmed' WHERE id = ?`, cancel.CardID) // a person checked it

	specs := addSource(t, db, "specs")
	putSnapshot(t, db, specs, "d1", map[string]string{"docs/booking.md": bookingDoc}, nil)
	res := run(t, db)
	if res.DocRuleGrades[RuleStrong] != 2 || res.DocRuleGrades[RuleNone] != 1 || res.DocRules != 1 || res.Cards.RuleLinks != 1 {
		t.Fatalf("grades %v, questions %d, links %d", res.DocRuleGrades, res.DocRules, res.Cards.RuleLinks)
	}
	if n := explainLinks(t, db, refund.CardID); n != 1 {
		t.Errorf("refund card should get the document rule: %d links", n)
	}
	if n := explainLinks(t, db, cancel.CardID); n != 0 {
		t.Errorf("a reviewed card is not touched: %d links", n)
	}
	refund = candidateBy(t, db, "#REFUND_WINDOW_SEC")
	if len(refund.Docs.Matches) != 1 || refund.Docs.Matches[0].Kind != "rule" || refund.Docs.Matches[0].Value != "7" {
		t.Errorf("refund candidate docs: %+v", refund.Docs)
	}
	qs, err := List(ctx, db, ws, Filter{Kind: KindQuestion})
	if err != nil {
		t.Fatal(err)
	}
	if len(qs) != 1 || !strings.Contains(qs[0].Title, "쿠폰") || qs[0].CardID == "" {
		t.Fatalf("only the coupon rule is a question: %+v", qs)
	}
	if q := card(t, db, qs[0].CardID); !strings.Contains(string(q.Body), "함께 나오지 않음") {
		t.Errorf("question says why: %s", q.Body)
	}

	// idempotent: no second link, no second match
	if res := run(t, db); res.Cards.RuleLinks != 0 {
		t.Errorf("rerun linked again: %d", res.Cards.RuleLinks)
	}
	if n := explainLinks(t, db, refund.CardID); n != 1 {
		t.Errorf("rerun: %d links", n)
	}
	if c := candidateBy(t, db, "#REFUND_WINDOW_SEC"); len(c.Docs.Matches) != 1 {
		t.Errorf("rerun docs: %+v", c.Docs)
	}
}

// The code text settles rules the signals miss — an options object, a
// comment longer than the scanner keeps, a constant name, a file name — and
// still rejects a contradicting comparison and a small number near a topic
// word (DESIGN §12.1 "문서 규칙 코드 대조", 코드 전문).
func TestDocRulesFromCodeText(t *testing.T) {
	db := openDB(t)
	app := addSource(t, db, "app")
	putSnapshot(t, db, app, "c1", map[string]string{
		"src/photo/usePhotoQuery.ts": "export function usePhotoRequests() {\n  return useQuery({\n    queryKey: ['photoRequests'],\n    refetchInterval: 15_000,\n    staleTime: 0,\n    retry: 2,\n  })\n}\n",
		"src/app/socket.ts":          "// 페이지 가시성 변경 시 소켓 연결 상태를 관리한다. 짧은 전환은 그대로 두고,\n// 긴 전환(30초 이상)에서는 소켓을 다시 붙여 토큰을 갱신한다.\nexport const FORCE_RECONNECT_THRESHOLD = 30_000\n",
		"src/kids/eligibility.ts":  "export const KIDS_COUPON_MIN_MONTHS = 36\n",
		"src/desk/tvPresence.ts":     "// 켜짐 알림 주기(초)\nexport const NOTICE_SEC = 60\n",
		"src/billing/discount.ts":    "export function discountRate(age: number) {\n  // 할인 적용 나이\n  if (age < 18) return 0.1\n  return 0\n}\n",
		"src/misc/a.ts":              "export const A = 1\n",
		"src/misc/b.ts":              "export const B = 1\n",
	}, nil)
	specs := addSource(t, db, "specs")
	putSnapshot(t, db, specs, "d1", map[string]string{"docs/rules.md": "# 규칙\n" +
		"화면이 열려 있으면 `photoRequests` 목록은 15초마다 새로 받고 `staleTime` 은 0 이어야 한다.\n" +
		"창을 30초 이상 비우면 소켓을 다시 붙이고 토큰을 갱신한다.\n" +
		"어린이 쿠폰(kids coupon)는 만 3세 미만이면 열 수 없다.\n" +
		"TV 켜짐(presence)이 꺼지면 60초마다 다시 확인한다.\n" +
		"할인은 만 18세 이상이면 적용한다.\n" +
		"사진 요청(`photoRequests`)은 `staleTime` 과 상관없이 한 번에 2개 초과로 올릴 수 없다.\n"}, nil)
	snaps, err := latestSnapshots(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	res := Result{Signals: map[string]int{}, Noise: map[string]int{}}
	sc, err := scanAll(ctx, db, snaps, &res)
	if err != nil {
		t.Fatal(err)
	}
	_, rules, err := sc.readDocs(ctx, db, newCorpus(db, snaps), Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"photoRequests` 목록": true, "소켓을 다시": true, "어린이 쿠폰": true, "TV 켜짐": true, "할인은": false, "2개 초과": false}
	seen := 0
	for _, r := range rules {
		for part, strong := range want {
			if strings.Contains(r.phrase, part) {
				seen++
				if part == "photoRequests` 목록" && r.match.at == "" {
					t.Errorf("an options object has no signal: the code text should find it: %+v", r.match)
				}
				if (r.match.grade == RuleStrong) != strong {
					t.Errorf("%q: %s %v at %s (keys %v), want strong=%v", r.phrase, r.match.grade, r.match.keys, r.match.at, r.keys, strong)
				}
			}
		}
	}
	if seen != len(want) {
		t.Fatalf("rules %d of %d: %+v", seen, len(want), rules)
	}

	// the word index is made once per snapshot and kept for the next run
	first := map[string]*snapText{}
	for _, s := range snaps {
		first[s.id] = cachedText(s.id)
	}
	if _, err := scanAll(ctx, db, snaps, &res); err != nil {
		t.Fatal(err)
	}
	for _, s := range snaps {
		if st := cachedText(s.id); st == nil || st != first[s.id] {
			t.Errorf("snapshot %s: index rebuilt or dropped", s.id)
		}
	}
	if st := first[snaps[0].id]; st.n == 0 && first[snaps[1].id].n == 0 {
		t.Error("code files counted in the word index")
	}
}

func TestTopicWeightAndCodeNumbers(t *testing.T) {
	w := func(string) float64 { return 2 }
	if got, groups := topicWeight([]string{"해시", "hash", "서명"}, map[string]string{"hash": "해시"}, w); got != 4 || groups != 2 {
		t.Errorf("a Korean word and its code word are one topic word: %v %d", got, groups)
	}
	got := strings.Join(codeNumbers("const T = 5 * 60 * 1000, H = 0x3c, E = 15e3, U = 15_000"), ",")
	for _, n := range []string{"300000", "60", "15000"} {
		if !strings.Contains(","+got+",", ","+n+",") {
			t.Errorf("code numbers %s should hold %s", got, n)
		}
	}
	if !contradicts("ge", "if (age < 18) return", map[string]bool{"18": true}) || contradicts("ge", "if (age >= 18) return", map[string]bool{"18": true}) ||
		!contradicts("lt", "18 <= age", map[string]bool{"18": true}) {
		t.Error("comparison direction")
	}
}
