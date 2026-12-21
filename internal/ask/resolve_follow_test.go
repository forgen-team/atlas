package ask

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/ask/asktest"
	"github.com/forgen-team/atlas/internal/evidence"
)

// addCodeFile puts a file and its function symbols ("name" → its lines) into the seeded snapshot.
func addCodeFile(t *testing.T, d *sql.DB, path, body string, syms map[string][2]int) {
	t.Helper()
	var snap string
	if err := d.QueryRow(`SELECT id FROM snapshots LIMIT 1`).Scan(&snap); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(body))
	hash := hex.EncodeToString(sum[:])
	if _, err := d.Exec(`INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, body); err != nil {
		t.Fatal(err)
	}
	res, err := d.Exec(`INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, 'typescript', ?, ?)`, snap, path, strings.Count(body, "\n"), hash)
	if err != nil {
		t.Fatal(err)
	}
	fid, _ := res.LastInsertId()
	for name, l := range syms {
		if _, err := d.Exec(`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, 'function', ?, ?, ?, ?, 1, '')`,
			fid, name, path+"#"+name, l[0], l[1]); err != nil {
			t.Fatal(err)
		}
	}
}

// functionsFile lays functions out far apart (so one read window never
// holds two of them) and gives each one's lines.
func functionsFile(bodies [][2]string) (string, map[string][2]int) {
	var b strings.Builder
	syms := map[string][2]int{}
	line := 1
	for _, f := range bodies {
		lines := strings.Split(f[1], "\n")
		syms[f[0]] = [2]int{line, line + len(lines) - 1}
		for _, l := range lines {
			b.WriteString(l + "\n")
			line++
		}
		for i := 0; i < 24; i++ {
			fmt.Fprintf(&b, "// spacer %d of %s\n", i, f[0])
			line++
		}
	}
	return b.String(), syms
}

func TestCallees(t *testing.T) {
	lines := []string{
		`  if (rows.length) { await sendReceipt(rows.map((r) => toRow(r))); }`,
		`  const total = this.calc.sumAmounts(rows, JSON.stringify(opts));`,
		`  return 재집계수금공제금액(total) + Math.round(total);`,
		`  sendReceipt(again);`,
	}
	got := callees(lines, span{1, len(lines)})
	want := []string{"sendReceipt", "toRow", "sumAmounts", "재집계수금공제금액"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("callees %q, want %q (keywords and builtins left out, each once)", got, want)
	}
}

// The functions an unknown's code calls are read too, and theirs (depth 2), not deeper.
func TestFollowCallsToDepthTwo(t *testing.T) {
	d := openDB(t)
	addRefreshFile(t, d)
	body, syms := functionsFile([][2]string{
		{"sign", "export function sign(payload: object, days: number) {\n  return encode(payload, days * DAY_MS);\n}"},
		{"encode", "export function encode(payload: object, ttl: number) {\n  return seal(JSON.stringify(payload), ttl);\n}"},
		{"seal", "export function seal(text: string, ttl: number) {\n  return text + ttl;\n}"},
	})
	addCodeFile(t, d, "src/auth/sign.ts", body, syms)
	var prompt string
	e, _ := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			return firstAnswer(user)
		}
		if prompt == "" {
			prompt = user
		}
		return `{"resolved":[]}`
	}, true)
	if _, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "return encode(payload") {
		t.Errorf("the called function (depth 1) is read:\n%s", prompt)
	}
	if !strings.Contains(prompt, "return seal(JSON.stringify") {
		t.Errorf("the function it calls (depth 2) is read:\n%s", prompt)
	}
	if strings.Contains(prompt, "return text + ttl") {
		t.Errorf("depth 3 is not read:\n%s", prompt)
	}
}

// chainEngine asks for step1; round N answers stepN (correctly when settle
// says so) and leaves stepN+1 open for code.
func chainEngine(t *testing.T, d *sql.DB, settle func(round int) bool) (*Engine, *asktest.Fake) {
	t.Helper()
	var bodies [][2]string
	for i := 1; i <= 8; i++ {
		bodies = append(bodies, [2]string{fmt.Sprintf("step%d", i), fmt.Sprintf("export function step%d() {\n  return %d;\n}", i, 100+i)})
	}
	body, syms := functionsFile(bodies)
	addCodeFile(t, d, "src/chain.ts", body, syms)
	round := 0
	e, f := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			code := refIn(user, "token.ts")
			b, _ := json.Marshal(map[string]any{
				"answer":   []any{claim("`createAuthToken` 이 토큰을 만든다.", code)},
				"unknowns": []any{map[string]any{"question": "`step1` 은 무엇을 반환하나요?", "evidenceIds": []string{code}, "missing": "`step1` 의 반환값"}},
			})
			return string(b)
		}
		round++
		n := round
		text := fmt.Sprintf("`step%d` 은 %d 을 반환한다.", n, 100+n)
		if !settle(round) {
			text = fmt.Sprintf("`step%d` 은 %d 을 반환한다.", n, 999)
		}
		b, _ := json.Marshal(map[string]any{"resolved": []any{map[string]any{
			"id":       "U1",
			"answer":   []any{map[string]any{"text": text, "evidenceIds": []string{refWith(user, fmt.Sprintf("return %d;", 100+n))}}},
			"rest":     fmt.Sprintf("`step%d` 은 무엇을 반환하나요?", n+1),
			"restKind": restCode,
		}}})
		return string(b)
	}, true)
	return e, f
}

// Rounds go on while code questions are left and the last round settled
// something, up to maxResolveRounds; what is left then is unseen, with why.
func TestRoundsContinueWhileSettling(t *testing.T) {
	d := openDB(t)
	e, hits := chainEngine(t, d, func(int) bool { return true })
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if got := hits.Hits.Load(); got != 1+maxResolveRounds {
		t.Errorf("calls %d, want %d (one answer and every round)", got, 1+maxResolveRounds)
	}
	settled := 0
	for _, c := range turn.Answer.Claims {
		if strings.Contains(c.Text, "을 반환한다") {
			settled++
		}
	}
	if settled != maxResolveRounds {
		t.Errorf("settled %d steps, want %d: %+v", settled, maxResolveRounds, turn.Answer.Claims)
	}
	if len(turn.Answer.Unknowns) != 0 || len(turn.Answer.Unseen) != 1 {
		t.Fatalf("the last rest is unseen: unknowns %+v unseen %q", turn.Answer.Unknowns, turn.Answer.Unseen)
	}
	left := turn.Answer.Unseen[0]
	if !strings.HasPrefix(left, fmt.Sprintf("`step%d`", maxResolveRounds+1)) || !strings.Contains(left, "못 푼 이유") || !strings.Contains(left, "한도") {
		t.Errorf("unseen %q must give why (the reading limit)", left)
	}
}

// A round that settles nothing ends the rounds.
func TestRoundsStopWhenNothingSettled(t *testing.T) {
	d := openDB(t)
	e, hits := chainEngine(t, d, func(round int) bool { return round == 1 })
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if got := hits.Hits.Load(); got != 3 {
		t.Errorf("calls %d, want 3 (the answer, a settling round, a round that settled nothing)", got)
	}
	if len(turn.Answer.Unseen) != 1 || !strings.Contains(turn.Answer.Unseen[0], "못 푼 이유") {
		t.Errorf("unseen %q", turn.Answer.Unseen)
	}
}

// A code rest naming nothing in the index says so as its reason.
func TestUnseenNotInIndexReason(t *testing.T) {
	d := openDB(t)
	addRefreshFile(t, d)
	const rest = "리프레시 쿠키는 `issueRefreshCookie` 가 어디에 두나요?"
	e, _ := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			return firstAnswer(user)
		}
		b, _ := json.Marshal(map[string]any{"resolved": []any{map[string]any{
			"id":     openID(user, "리프레시 토큰은 며칠 동안 유효한가요?"),
			"answer": []any{map[string]any{"text": "`refreshToken` 은 `maxAgeDays` 를 14 로 둔다.", "evidenceIds": []string{refIn(user, "refresh.ts")}}},
			"rest":   rest, "restKind": restCode,
		}}})
		return string(b)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	var got string
	for _, s := range turn.Answer.Unseen {
		if strings.HasPrefix(s, rest) {
			got = s
		}
	}
	if !strings.Contains(got, "색인에 없음") || !strings.Contains(got, "issueRefreshCookie") {
		t.Errorf("unseen %q must say the name is not in the index", turn.Answer.Unseen)
	}
}

// One sentence may say "only in A" and "not in B": each part is checked on its own.
func TestSearchMismatchMixedClauses(t *testing.T) {
	index := searchResult{term: "renewSession", files: []string{"src/auth/session.ts", "src/ui/header.ts"}, complete: true}
	session := searchResult{term: "renewSession", file: "src/auth/session.ts", lines: []int{1}, complete: true}
	footer := searchResult{term: "renewSession", file: "src/ui/footer.ts", complete: true}
	for _, tc := range []struct {
		text  string
		cited []searchResult
		ok    bool
	}{
		{"`renewSession` 은 `src/ui/header.ts` 에서만 쓰이고 `src/auth/session.ts` 에는 없다.", []searchResult{index, session}, false},
		{"`renewSession` 은 `src/auth/session.ts` 와 `src/ui/header.ts` 에서만 쓰이고 `src/ui/footer.ts` 에는 없다.", []searchResult{index, footer}, true},
		{"`renewSession` 은 `src/ui/footer.ts` 에서 쓰이지 않고 `src/auth/session.ts` 와 `src/ui/header.ts` 에서만 쓰인다.", []searchResult{index, footer}, true},
		{"`renewSession` 은 `src/auth/session.ts` 에 없고 `src/ui/header.ts` 에서만 쓰인다.", []searchResult{index}, false},
		{"`renewSession` is used only in `src/auth/session.ts` and `src/ui/header.ts`, but not in `src/ui/footer.ts`.", []searchResult{index, footer}, true},
		{"`renewSession` is used only in `src/ui/header.ts`, but not in `src/auth/session.ts`.", []searchResult{index, session}, false},
	} {
		why := searchMismatch(tc.text, tc.cited)
		if (why == "") != tc.ok {
			t.Errorf("%s: mismatch %q, want ok=%v", tc.text, why, tc.ok)
		}
	}
}

// A claim settled by the server's search is graded from code, not inferred.
func TestSearchClaimGradedAsCode(t *testing.T) {
	d := openDB(t)
	addSessionFiles(t, d)
	e, _ := engine(t, d, func(user string) string {
		if strings.Contains(user, "Open questions:") {
			b, _ := json.Marshal(map[string]any{"resolved": []any{map[string]any{
				"id":     openID(user, "`renewSession` 은 다른 곳에서도 쓰이나요?"),
				"answer": []any{map[string]any{"text": "`renewSession` 은 `src/auth/session.ts` 와 `src/ui/header.ts` 에서만 쓰인다.", "evidenceIds": []string{refWith(user, "코드 검색 `renewSession` — auth 저장소의 색인된 모든")}}},
			}}})
			return string(b)
		}
		code := refIn(user, "token.ts")
		b, _ := json.Marshal(map[string]any{
			"answer":   []any{claim("`createAuthToken` 이 토큰을 만든다.", code)},
			"unknowns": []any{map[string]any{"question": "`renewSession` 은 다른 곳에서도 쓰이나요?", "evidenceIds": []string{code}, "missing": "`renewSession` 사용처"}},
		})
		return string(b)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range turn.Answer.Claims {
		if strings.Contains(c.Text, "에서만 쓰인다") {
			if c.Grade != evidence.GradeCode {
				t.Errorf("grade %q, want %q", c.Grade, evidence.GradeCode)
			}
			return
		}
	}
	t.Fatalf("the search claim is kept: %+v", turn.Answer.Claims)
}

// Named code whose term lines were read already is read on through in the
// next round (the rest of a long function), not given up.
func TestNamedCodeReadToItsEnd(t *testing.T) {
	d := openDB(t)
	var b strings.Builder
	b.WriteString("export function bigFn() {\n")
	for i := 2; i < 200; i++ {
		if i == 150 {
			b.WriteString("  const marker = 42;\n")
			continue
		}
		fmt.Fprintf(&b, "  const v%d = %d;\n", i, i)
	}
	b.WriteString("}\n")
	addCodeFile(t, d, "src/big.ts", b.String(), map[string][2]int{"bigFn": {1, 200}})
	var prompts []string
	e, _ := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			code := refIn(user, "token.ts")
			out, _ := json.Marshal(map[string]any{
				"answer":   []any{claim("`createAuthToken` 이 토큰을 만든다.", code)},
				"unknowns": []any{map[string]any{"question": "`bigFn` 은 어떤 표시 값을 두나요?", "evidenceIds": []string{code}, "missing": "`bigFn` 의 표시 값"}},
			})
			return string(out)
		}
		prompts = append(prompts, user)
		out, _ := json.Marshal(map[string]any{"resolved": []any{map[string]any{
			"id":     "U1",
			"answer": []any{map[string]any{"text": "`bigFn` 은 `v2` 를 2 로 둔다.", "evidenceIds": []string{refWith(user, "const v2 = 2;")}}},
			"rest":   "`bigFn` 은 어떤 표시 값을 두나요?", "restKind": restCode,
		}}})
		return string(out)
	}, true)
	if _, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(prompts) < 2 || strings.Contains(prompts[0], "const marker = 42") || !strings.Contains(strings.Join(prompts[1:], "\n"), "const marker = 42") {
		t.Errorf("the second round reads on through bigFn (%d rounds)", len(prompts))
	}
}

// The answer's own "not seen" entry that names code is settled from code too.
func TestUnseenNamingCodeIsTried(t *testing.T) {
	d := openDB(t)
	addRefreshFile(t, d)
	const seen = "`refreshToken` 의 만료 일수"
	e, _ := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			code := refIn(user, "token.ts")
			out, _ := json.Marshal(map[string]any{
				"answer":   []any{claim("`createAuthToken` 이 토큰을 만든다.", code)},
				"unknowns": []any{},
				"unseen":   []string{seen, "운영 환경의 토큰 발급 횟수"},
			})
			return string(out)
		}
		out, _ := json.Marshal(map[string]any{"resolved": []any{map[string]any{
			"id":     openID(user, seen),
			"answer": []any{map[string]any{"text": "`refreshToken` 은 `maxAgeDays` 를 14 로 둔다.", "evidenceIds": []string{refIn(user, "refresh.ts")}}},
		}}})
		return string(out)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(turn.Answer.Unseen, "|") != "운영 환경의 토큰 발급 횟수" {
		t.Errorf("unseen %q: the code one is settled, the other stays", turn.Answer.Unseen)
	}
	found := false
	for _, c := range turn.Answer.Claims {
		found = found || strings.Contains(c.Text, "maxAgeDays")
	}
	if !found {
		t.Errorf("the settled entry is a claim: %+v", turn.Answer.Claims)
	}
}

// A rest that shares no code name or word with its unknown is off the
// question: it is not read in another round, and says so in Unseen.
func TestRestOffQuestionNotRead(t *testing.T) {
	d := openDB(t)
	addRefreshFile(t, d)
	const rest = "`rotateKeys` 는 무엇을 돌려주나요?"
	e, f := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			return firstAnswer(user)
		}
		b, _ := json.Marshal(map[string]any{"resolved": []any{map[string]any{
			"id":     openID(user, "리프레시 토큰은 며칠 동안 유효한가요?"),
			"answer": []any{map[string]any{"text": "`refreshToken` 은 `maxAgeDays` 를 14 로 둔다.", "evidenceIds": []string{refIn(user, "refresh.ts")}}},
			"rest":   rest, "restKind": restCode,
		}}})
		return string(b)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if f.Hits.Load() != 2 {
		t.Errorf("calls %d, want 2 (no round for the rest off the question)", f.Hits.Load())
	}
	want := rest + " (못 푼 이유: 원래 질문 밖이라 더 읽지 않음)"
	if !contains(turn.Answer.Unseen, want) {
		t.Errorf("unseen %q, want %q", turn.Answer.Unseen, want)
	}
}

func TestStaysOnQuestion(t *testing.T) {
	common := questionStems("수금에서 무슨 값들을 입력해야돼?")
	origin := scopeOf(Unknown{Question: "분리 계산기(ShopOrderPaymentCheckOutBenefitCalculator)의 입력 항목은?"}, common)
	for _, tc := range []struct {
		rest string
		ok   bool
	}{
		{"`ShopOrderPaymentCheckOutBenefitCalculator.vue` 템플릿의 입력칸은 무엇인가요?", true},
		{"분리 계산기에서 공제 칸은 어떻게 채워지나요?", true},
		{"`빈행`, `mergeDiscountRowsKeeping보존행` 의 구현은 어떻게 되어 있나요?", false},
		{"어떤 화면이 `PaymentCalculator`에 `isSummary`를 넘기나요?", false},
		{"수금 값은 어디서 검증하나요?", false},
	} {
		if got := staysOn(scopeOf(Unknown{Question: tc.rest}, common), origin); got != tc.ok {
			t.Errorf("%q: stays %v, want %v", tc.rest, got, tc.ok)
		}
	}
}

func TestNameCandidates(t *testing.T) {
	strong, weak := nameCandidates("분리 계산기(ShopOrderPaymentCheckOutBenefitCalculator)의 입력, `getX` 와 isSummary·REMOTE_ORDER_ERROR_MESSAGE, PaymentCalculator.vue 그리고 (공제·비공제)")
	for _, w := range []string{"ShopOrderPaymentCheckOutBenefitCalculator", "isSummary", "REMOTE_ORDER_ERROR_MESSAGE", "PaymentCalculator.vue"} {
		if !contains(strong, w) {
			t.Errorf("strong %q lacks %q", strong, w)
		}
	}
	if contains(strong, "getX") || contains(weak, "getX") {
		t.Errorf("a backticked name is codeNames', not a candidate: %q %q", strong, weak)
	}
	if !contains(weak, "공제") || !contains(weak, "비공제") {
		t.Errorf("weak %q: words in parentheses are candidates (the index decides)", weak)
	}
}

// An unknown naming code without backticks gets that code read, when the index has it.
func TestBareNameIsRead(t *testing.T) {
	d := openDB(t)
	addRefreshFile(t, d)
	var prompt string
	e, _ := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			code := refIn(user, "token.ts")
			b, _ := json.Marshal(map[string]any{
				"answer": []any{claim("`createAuthToken` 이 토큰을 만든다.", code)},
				"unknowns": []any{
					map[string]any{"question": "리프레시 토큰 만료(refreshToken)는 며칠인가요?", "evidenceIds": []string{code}},
					map[string]any{"question": "키 교체(rotateKeysLater)는 언제 하나요?", "evidenceIds": []string{code}},
				},
			})
			return string(b)
		}
		if prompt == "" {
			prompt = user
		}
		return `{"resolved":[]}`
	}, true)
	if _, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "maxAgeDays = 14") {
		t.Errorf("refreshToken (in parentheses, in the index) is read:\n%s", prompt)
	}
	if strings.Contains(prompt, "rotateKeysLater") {
		t.Errorf("a name the index lacks is not sent:\n%s", prompt)
	}
}
