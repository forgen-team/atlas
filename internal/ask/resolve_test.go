package ask

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/outlang"
)

// refreshFile is code the search does not find for the token question (it
// is not in the full-text index), so the first pack does not hold it.
const refreshFile = `import { sign } from "./sign";

export function refreshToken(userId: string) {
  const maxAgeDays = 14;
  return sign({ userId, kind: "refresh" }, maxAgeDays);
}

// step 1: keep the refresh cookie path as it is
// step 2: keep the refresh cookie path as it is
// step 3: keep the refresh cookie path as it is
// step 4: keep the refresh cookie path as it is
// step 5: keep the refresh cookie path as it is
// step 6: keep the refresh cookie path as it is
// step 7: keep the refresh cookie path as it is
// step 8: keep the refresh cookie path as it is
// step 9: keep the refresh cookie path as it is
// step 10: keep the refresh cookie path as it is
// step 11: keep the refresh cookie path as it is
// step 12: keep the refresh cookie path as it is
// step 13: keep the refresh cookie path as it is
// step 14: keep the refresh cookie path as it is
// step 15: keep the refresh cookie path as it is
// step 16: keep the refresh cookie path as it is
// step 17: keep the refresh cookie path as it is
// step 18: keep the refresh cookie path as it is
// step 19: keep the refresh cookie path as it is
// step 20: keep the refresh cookie path as it is

export function rotateKeys() {
  return null;
}
`

// addRefreshFile puts src/auth/refresh.ts into the seeded snapshot, with its symbols.
func addRefreshFile(t *testing.T, d *sql.DB) {
	t.Helper()
	var snap string
	if err := d.QueryRow(`SELECT id FROM snapshots LIMIT 1`).Scan(&snap); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(refreshFile))
	hash := hex.EncodeToString(sum[:])
	if _, err := d.Exec(`INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, refreshFile); err != nil {
		t.Fatal(err)
	}
	res, err := d.Exec(`INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, 'src/auth/refresh.ts', 'typescript', 31, ?)`, snap, hash)
	if err != nil {
		t.Fatal(err)
	}
	fid, _ := res.LastInsertId()
	for _, s := range []struct {
		name       string
		start, end int
	}{{"refreshToken", 3, 6}, {"rotateKeys", 29, 31}} {
		if _, err := d.Exec(`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, exported, span_hash) VALUES (?, 'function', ?, ?, ?, ?, 1, '')`,
			fid, s.name, "src/auth/refresh.ts#"+s.name, s.start, s.end); err != nil {
			t.Fatal(err)
		}
	}
}

// firstAnswer is the model's first answer: one claim, an unknown that code
// can settle (its places to look next), and one only people can answer.
func firstAnswer(user string) string {
	code := refIn(user, "token.ts")
	b, _ := json.Marshal(map[string]any{
		"answer": []any{claim("`createAuthToken` 이 토큰을 만든다.", code)},
		"unknowns": []any{
			map[string]any{"question": "리프레시 토큰은 며칠 동안 유효한가요?", "evidenceIds": []string{code},
				"missing": "`refreshToken` 의 만료 값", "lookNext": []string{"src/auth/refresh.ts"}},
			map[string]any{"question": "토큰 유효 시간을 30분으로 정한 이유는 무엇인가요?", "evidenceIds": []string{code},
				"missing": "정한 이유(정책)", "lookNext": []string{"src/auth/token.ts"}},
			map[string]any{"question": "운영에서 하루 몇 번 토큰이 발급되나요?", "missing": "운영 데이터"},
		},
		"unseen": []string{},
	})
	return string(b)
}

func refIn(user, needle string) string {
	for _, line := range strings.Split(user, "\n") {
		if strings.Contains(line, needle) && strings.HasPrefix(line, "E") {
			if ref, _, ok := strings.Cut(line, " "); ok {
				return ref
			}
		}
	}
	return ""
}

// refWith is the ref of the evidence block whose text holds needle.
func refWith(user, needle string) string {
	ref := ""
	for _, line := range strings.Split(user, "\n") {
		if strings.HasPrefix(line, "E") && strings.Contains(line, " [") {
			ref, _, _ = strings.Cut(line, " ")
		}
		if strings.Contains(line, needle) && ref != "" {
			return ref
		}
	}
	return ""
}

// openID is the U id of an open question in the resolving prompt.
func openID(user, question string) string {
	for _, line := range strings.Split(user, "\n") {
		if id, q, ok := strings.Cut(line, ": "); ok && strings.HasPrefix(id, "U") && q == question {
			return id
		}
	}
	return ""
}

// An unknown whose place to look next is code gets that code read and, when
// the answer written from it passes the check, becomes a claim citing the
// new evidence; a question of intent and one of operational data stay.
func TestUnknownSettledByReadingCode(t *testing.T) {
	d := openDB(t)
	addRefreshFile(t, d)
	var resolvePrompt string
	e, f := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			return firstAnswer(user)
		}
		resolvePrompt = user
		refresh := refIn(user, "refresh.ts")
		b, _ := json.Marshal(map[string]any{"resolved": []any{
			map[string]any{"id": openID(user, "리프레시 토큰은 며칠 동안 유효한가요?"), "answer": []any{
				map[string]any{"role": "behavior", "text": "`refreshToken` 은 `maxAgeDays` 를 14 로 둔다.", "evidenceIds": []string{refresh}},
			}},
		}})
		return string(b)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	a := turn.Answer
	if f.Hits.Load() != 2 {
		t.Fatalf("one answer call and one resolving call, got %d", f.Hits.Load())
	}
	if !strings.Contains(resolvePrompt, "maxAgeDays = 14") {
		t.Errorf("the resolving prompt must hold the code read for the unknown:\n%s", resolvePrompt)
	}
	if strings.Contains(resolvePrompt, "운영에서 하루") {
		t.Errorf("an unknown that names no code is not sent to be resolved:\n%s", resolvePrompt)
	}
	var settled *Claim
	for i, c := range a.Claims {
		if strings.Contains(c.Text, "maxAgeDays") {
			settled = &a.Claims[i]
		}
	}
	if settled == nil || settled.Role != RoleBehavior || len(settled.Evidence) != 1 {
		t.Fatalf("settled unknown must become a verified claim: %+v", a.Claims)
	}
	it, ok := turn.Pack.Find(settled.Evidence[0].Ref)
	if !ok || it.Evidence.Locator.Path != "src/auth/refresh.ts" || !strings.Contains(it.Evidence.Quote, "maxAgeDays = 14") {
		t.Errorf("the claim cites the code read, kept in the stored pack: %+v (found %v)", it.Evidence.Locator, ok)
	}
	var left []string
	for _, u := range a.Unknowns {
		left = append(left, u.Question)
	}
	want := []string{"토큰 유효 시간을 30분으로 정한 이유는 무엇인가요?", "운영에서 하루 몇 번 토큰이 발급되나요?"}
	if strings.Join(left, "|") != strings.Join(want, "|") {
		t.Errorf("unknowns left %q, want %q", left, want)
	}
	// stored as shown: the thread read back has the claim and the added evidence
	th, err := GetThread(ctx, d, ws, turn.ThreadID)
	if err != nil {
		t.Fatal(err)
	}
	got := th.Turns[len(th.Turns)-1]
	if len(got.Answer.Claims) != len(a.Claims) || len(got.Pack.Items) != len(turn.Pack.Items) {
		t.Errorf("stored turn differs: claims %d/%d items %d/%d", len(got.Answer.Claims), len(a.Claims), len(got.Pack.Items), len(turn.Pack.Items))
	}
}

// A sentence written for an unknown that the code does not support is
// removed by the same check, and the unknown stays a question.
func TestUnsupportedSettlementKeepsUnknown(t *testing.T) {
	d := openDB(t)
	addRefreshFile(t, d)
	e, _ := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			return firstAnswer(user)
		}
		b, _ := json.Marshal(map[string]any{"resolved": []any{
			map[string]any{"id": openID(user, "리프레시 토큰은 며칠 동안 유효한가요?"), "answer": []any{
				map[string]any{"role": "behavior", "text": "`refreshToken` 은 `maxAgeDays` 를 30 으로 둔다.", "evidenceIds": []string{refIn(user, "refresh.ts")}},
			}},
		}})
		return string(b)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	a := turn.Answer
	for _, c := range a.Claims {
		if strings.Contains(c.Text, "maxAgeDays") {
			t.Fatalf("an invented value must not become a claim: %+v", c)
		}
	}
	if len(a.Unknowns) != 3 || a.Unknowns[0].Question != "리프레시 토큰은 며칠 동안 유효한가요?" {
		t.Errorf("the unknown stays as asked: %+v", a.Unknowns)
	}
	if a.RemovedClaims < 1 {
		t.Errorf("the dropped settlement is counted: %d", a.RemovedClaims)
	}
}

// When part of an unknown is answered, only the rest stays as the question.
func TestPartlySettledUnknownKeepsRest(t *testing.T) {
	d := openDB(t)
	addRefreshFile(t, d)
	e, _ := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			return firstAnswer(user)
		}
		b, _ := json.Marshal(map[string]any{"resolved": []any{
			map[string]any{"id": openID(user, "리프레시 토큰은 며칠 동안 유효한가요?"), "answer": []any{
				map[string]any{"text": "`refreshToken` 은 `maxAgeDays` 를 14 로 둔다.", "evidenceIds": []string{refIn(user, "refresh.ts")}},
			}, "rest": "14일로 정한 이유는 무엇인가요?"},
		}})
		return string(b)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if u := turn.Answer.Unknowns[0]; u.Question != "14일로 정한 이유는 무엇인가요?" {
		t.Errorf("rest replaces the question: %+v", u)
	}
	if len(turn.Answer.Unknowns) != 3 {
		t.Errorf("unknowns %+v", turn.Answer.Unknowns)
	}
}

// No unknown points at code the pack does not show: no second call.
func TestNothingToReadNoSecondCall(t *testing.T) {
	d := openDB(t)
	e, f := engine(t, d, func(user string) string {
		code := refIn(user, "token.ts")
		b, _ := json.Marshal(map[string]any{
			"answer": []any{claim("`createAuthToken` 이 토큰을 만든다.", code)},
			"unknowns": []any{
				map[string]any{"question": "왜 30분인가요?", "evidenceIds": []string{code}, "missing": "`createAuthToken` 의 이유", "lookNext": []string{"createAuthToken"}},
				map[string]any{"question": "운영에서 하루 몇 번 발급되나요?"},
			},
		})
		return string(b)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if f.Hits.Load() != 1 || len(turn.Answer.Unknowns) != 2 {
		t.Errorf("code already shown in full is not read again: hits %d unknowns %+v", f.Hits.Load(), turn.Answer.Unknowns)
	}
}

func TestInsertClaimKeepsRoleOrder(t *testing.T) {
	a := Answer{Claims: []Claim{{Role: RoleAnswer, Text: "a"}, {Role: RoleBehavior, Text: "b"}, {Role: RoleCondition, Text: "c"}, {Role: RoleNote, Text: "n"}}}
	a.insertClaim(Claim{Role: RoleBehavior, Text: "b2"})
	a.insertClaim(Claim{Role: RoleCondition, Text: "c2"})
	var got []string
	for _, c := range a.Claims {
		got = append(got, c.Text)
	}
	if strings.Join(got, ",") != "a,b,b2,c,c2,n" {
		t.Errorf("order %v", got)
	}
}

// A rest that names more code gets one more round on that code; then the
// unknown is settled and leaves the list.
func TestRestNamingCodeGetsSecondRound(t *testing.T) {
	d := openDB(t)
	addRefreshFile(t, d)
	rounds := 0
	e, f := engine(t, d, func(user string) string {
		if !strings.Contains(user, "Open questions:") {
			return firstAnswer(user)
		}
		rounds++
		refresh := refIn(user, "refresh.ts")
		if rounds == 1 {
			b, _ := json.Marshal(map[string]any{"resolved": []any{
				map[string]any{"id": openID(user, "리프레시 토큰은 며칠 동안 유효한가요?"), "answer": []any{
					map[string]any{"text": "`refreshToken` 은 `maxAgeDays` 를 14 로 둔다.", "evidenceIds": []string{refresh}},
				}, "rest": "`refreshToken` 옆의 `rotateKeys` 는 무엇을 돌려주나요?"},
			}})
			return string(b)
		}
		b, _ := json.Marshal(map[string]any{"resolved": []any{
			map[string]any{"id": openID(user, "`refreshToken` 옆의 `rotateKeys` 는 무엇을 돌려주나요?"), "answer": []any{
				map[string]any{"text": "`rotateKeys` 는 `null` 을 돌려준다.", "evidenceIds": []string{refWith(user, "return null")}},
			}},
		}})
		return string(b)
	}, true)
	turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if f.Hits.Load() != 3 || rounds != 2 {
		t.Fatalf("answer + two resolving rounds, got hits %d rounds %d", f.Hits.Load(), rounds)
	}
	for _, u := range turn.Answer.Unknowns {
		if strings.Contains(u.Question, "rotateKeys") || strings.Contains(u.Question, "리프레시") {
			t.Errorf("settled in the second round, still asked: %q", u.Question)
		}
	}
	if len(turn.Answer.Unknowns) != 2 {
		t.Errorf("intent and operations questions stay: %+v", turn.Answer.Unknowns)
	}
}

func TestPreferSitesInEvidenceSnapshot(t *testing.T) {
	sites := []codeSite{{snapshot: "fe", path: "a/schema.ts", symbol: "a/schema.ts#T"}, {snapshot: "fe2", path: "a/schema.ts", symbol: "a/schema.ts#T"}, {snapshot: "be", path: "b/schema.ts", symbol: "b/schema.ts#T"}}
	got := preferSites(sites, map[string]bool{"be": true})
	if len(got) != 2 || got[0].snapshot != "be" || got[1].snapshot != "fe" {
		t.Errorf("the evidence's snapshot first, one copy per place: %+v", got)
	}
}

// A Hangul identifier named in an unknown (no place to look next) is found
// where it is used through the code index, and read.
func TestHangulIdentifierUsageIsRead(t *testing.T) {
	d := openDB(t)
	var snap string
	if err := d.QueryRow(`SELECT id FROM snapshots LIMIT 1`).Scan(&snap); err != nil {
		t.Fatal(err)
	}
	const body = "// 정책 값\nexport const 리프레시_만료일수 = 14;\nexport const 다른값 = 1;\n"
	sum := sha256.Sum256([]byte(body))
	hash := hex.EncodeToString(sum[:])
	if _, err := d.Exec(`INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, body); err != nil {
		t.Fatal(err)
	}
	res, err := d.Exec(`INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, 'src/auth/policy.ts', 'typescript', 3, ?)`, snap, hash)
	if err != nil {
		t.Fatal(err)
	}
	fid, _ := res.LastInsertId()
	if _, err := d.Exec(`INSERT INTO code_fts (rowid, path, content) VALUES (?, 'src/auth/policy.ts', ?)`, fid, body); err != nil {
		t.Fatal(err)
	}
	var prompt string
	e, _ := engine(t, d, func(user string) string {
		if strings.Contains(user, "Open questions:") {
			prompt = user
			return `{"resolved":[]}`
		}
		code := refIn(user, "token.ts")
		b, _ := json.Marshal(map[string]any{
			"answer":   []any{claim("`createAuthToken` 이 토큰을 만든다.", code)},
			"unknowns": []any{map[string]any{"question": "`리프레시_만료일수` 는 얼마인가요?", "evidenceIds": []string{code}, "missing": "`리프레시_만료일수` 정의"}},
		})
		return string(b)
	}, true)
	if _, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "리프레시_만료일수 = 14") {
		t.Errorf("the Hangul identifier's definition must be read:\n%s", prompt)
	}
}

func TestCodeNamesTakeHangulIdentifiers(t *testing.T) {
	got := codeNames(Unknown{Question: "`수금상세결제정보Type` 에는 어떤 필드가 있나요? `'{}'` 는 왜?", Missing: "`수금할_수리_목록` 구성", LookNext: []string{"receipts.ts"}})
	if strings.Join(got, ",") != "receipts.ts,수금할_수리_목록,수금상세결제정보Type" {
		t.Errorf("names %v", got)
	}
	if terms := focusTerms(got); strings.Join(terms, ",") != "수금할_수리_목록,수금상세결제정보Type" {
		t.Errorf("terms %v", terms)
	}
}

func TestLineRefs(t *testing.T) {
	cases := map[string][]span{
		"`submitReceiptData`의 756행 이후 코드에서 쓰나요?":        {{756, 756 + maxResolveSpan/2}},
		"675~700행에서 어떻게 구성하나요?":                         {{675 - resolveContext/2, 700 + resolveContext/2}},
		"payload 738행에는 무엇이 있나요?":                       {{738 - resolveContext, 738 + resolveContext}},
		"What runs after line 120, and in lines 10-20?": {{120, 120 + maxResolveSpan/2}, {10 - resolveContext/2, 20 + resolveContext/2}},
		"결제 금액 1000원은 어디서?":                             nil,
	}
	for q, want := range cases {
		got := lineRefs(Unknown{Question: q})
		if len(got) != len(want) {
			t.Errorf("%q: %v, want %v", q, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%q: %v, want %v", q, got, want)
			}
		}
	}
}

func TestLongSymbolWindowsKeepTermLines(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 300; i++ {
		if i == 250 {
			b.WriteString("  const 수금결과 = await upload(payload)\n")
			continue
		}
		b.WriteString("  step()\n")
	}
	got := windows(codeSite{start: 10, end: 290}, b.String(), []string{"수금결과"}, true)
	if len(got) != 2 || got[0].start != 10 || got[1].start > 250 || got[1].end < 250 {
		t.Errorf("head and the term's lines: %v", got)
	}
}

func TestGuessWordsFromQuestion(t *testing.T) {
	u := Unknown{Question: "현금영수증·영수증·세부계산내역서 입력값은 수금 등록 요청에 들어가지 않는데, 어디에서 쓰이나요?"}
	lines := []string{"const 현금영수증 = ref(false)", "const 세부계산내역서 = ref(false)", "// 수금 등록"}
	if got := wordsIn(lines, questionWords(u)); strings.Join(got, ",") != "세부계산내역서,현금영수증" {
		t.Errorf("the question's words the file has, longest first: %v", got)
	}
}

func TestSearchMismatch(t *testing.T) {
	two := searchResult{term: "x", files: []string{"src/a/one.ts", "src/b/two.vue"}, complete: true}
	none := searchResult{term: "x", complete: true}
	cut := searchResult{term: "x", files: []string{"src/a/one.ts"}, complete: false}
	inFile := searchResult{term: "x", file: "src/a/one.ts", lines: []int{3}, complete: true}
	notInFile := searchResult{term: "x", file: "src/a/one.ts", complete: true}
	cases := []struct {
		text  string
		cited []searchResult
		ok    bool
	}{
		{"`x` 는 `one.ts` 와 `two.vue` 에서만 쓰인다.", []searchResult{two}, true},
		{"`x` 는 `one.ts` 에서만 쓰인다.", []searchResult{two}, false},                      // leaves out two.vue
		{"`x` 는 `three.ts` 에서도 쓰인다.", []searchResult{two}, false},                    // a file not found
		{"`x` 는 `src/b/two.vue` 에서 쓰인다.", []searchResult{two}, true},                 // positive, a subset
		{"`x` 는 2개 파일에서 쓰인다.", []searchResult{two}, true},                            // the count
		{"`x` 는 3개 파일에서 쓰인다.", []searchResult{two}, false},                           // a wrong count
		{"`x` 는 색인된 코드 어디에서도 쓰이지 않는다.", []searchResult{none}, true},                  // nowhere, nothing found
		{"`x` 는 어디에서도 쓰이지 않는다.", []searchResult{two}, false},                         // nowhere, but found
		{"`x` 는 `one.ts` 에서만 쓰인다.", []searchResult{cut}, false},                      // list not complete
		{"`x` 는 `one.ts` 에 나오지 않는다.", []searchResult{notInFile}, true},               // not in the file
		{"`x` 는 `one.ts` 에 나오지 않는다.", []searchResult{inFile}, false},                 // it is there
		{"`x` 는 `one.ts` 3행에 나온다.", []searchResult{inFile}, true},                    // positive in the file
		{"`x` is used only in `one.ts` and `two.vue`.", []searchResult{two}, true},   // English
		{"`x` is not used anywhere else than `one.ts`.", []searchResult{two}, false}, // English, leaves out two.vue
		{"`x` 는 `one.ts` 에 있다.", nil, true},                                          // no search cited: not this check
		{"`x` 는 쓰인다.", []searchResult{none}, false},                                  // positive, nothing found
	}
	for _, c := range cases {
		if got := searchMismatch(c.text, c.cited); (got == "") != c.ok {
			t.Errorf("%q: mismatch %q, want ok=%v", c.text, got, c.ok)
		}
	}
}

// addSessionFiles puts two indexed files using renewSession into the seeded snapshot.
func addSessionFiles(t *testing.T, d *sql.DB) {
	t.Helper()
	var snap string
	if err := d.QueryRow(`SELECT id FROM snapshots LIMIT 1`).Scan(&snap); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		"src/auth/session.ts": "export function renewSession(id: string) {\n  return id;\n}\n",
		"src/ui/header.ts":    "import { renewSession } from \"../auth/session\";\nexport const onClick = () => renewSession(\"me\");\n",
		"src/ui/footer.ts":    "export const renewSessionLater = () => null; // a longer name is not the same name\n",
	} {
		sum := sha256.Sum256([]byte(body))
		hash := hex.EncodeToString(sum[:])
		if _, err := d.Exec(`INSERT OR IGNORE INTO file_blobs (content_hash, content) VALUES (?, ?)`, hash, body); err != nil {
			t.Fatal(err)
		}
		res, err := d.Exec(`INSERT INTO files (snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, 'typescript', 3, ?)`, snap, path, hash)
		if err != nil {
			t.Fatal(err)
		}
		fid, _ := res.LastInsertId()
		if _, err := d.Exec(`INSERT INTO code_fts (rowid, path, content) VALUES (?, ?, ?)`, fid, path, body); err != nil {
			t.Fatal(err)
		}
	}
}

// A question of where a name is used gets the server's search as evidence:
// a sentence matching it settles the unknown, one going beyond it is removed.
func TestUsageQuestionSettledBySearch(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		settled    bool
	}{
		{"matches", "`renewSession` 은 `src/auth/session.ts` 와 `src/ui/header.ts` 에서만 쓰인다.", true},
		{"leaves out a file", "`renewSession` 은 `src/auth/session.ts` 에서만 쓰인다.", false},
		{"counts the longer name", "`renewSession` 은 `src/auth/session.ts`, `src/ui/header.ts`, `src/ui/footer.ts` 에서 쓰인다.", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := openDB(t)
			addSessionFiles(t, d)
			var prompt string
			e, _ := engine(t, d, func(user string) string {
				if strings.Contains(user, "Open questions:") {
					prompt = user
					b, _ := json.Marshal(map[string]any{"resolved": []any{map[string]any{
						"id":     openID(user, "`renewSession` 은 다른 곳에서도 쓰이나요?"),
						"answer": []any{map[string]any{"text": tc.text, "evidenceIds": []string{refWith(user, "코드 검색 `renewSession` — auth 저장소의 색인된 모든")}}},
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
			if !strings.Contains(prompt, "파일 2개에서 찾음: src/auth/session.ts, src/ui/header.ts") {
				t.Fatalf("the server's search (whole words only) is evidence:\n%s", prompt)
			}
			settled := len(turn.Answer.Unknowns) == 0
			if settled != tc.settled {
				t.Errorf("settled %v, want %v: claims %+v unknowns %+v", settled, tc.settled, turn.Answer.Claims, turn.Answer.Unknowns)
			}
			if !tc.settled && turn.Answer.RemovedClaims == 0 {
				t.Errorf("the sentence beyond the search is counted as removed")
			}
		})
	}
}

// Sentences of the real 수금 answer that the first rule dropped though the search held them.
func TestSearchMismatchLinesAndScopes(t *testing.T) {
	pc := "apps/erp/src/components/payment/PaymentCalculator.vue"
	index := searchResult{term: "현금영수증_유형", files: []string{pc}, complete: true}
	inPC := searchResult{term: "영수증", file: pc, lines: []int{92, 353, 412, 415}, complete: true}
	notInSel := searchResult{term: "현금영수증_유형", file: "apps/erp/src/views/desk/visit/ShopOrderPaymentCheckOutReceiptSelector.vue", complete: true}
	inFn := searchResult{term: "현금영수증", file: "apps/erp/src/views/desk/visit/ShopOrderPaymentCheckOut.vue", symbol: "submitReceiptData", from: 585, to: 802, complete: true}
	cases := []struct {
		text  string
		cited []searchResult
		ok    bool
	}{
		{"전체 인덱스 검색에서 `현금영수증_유형`은 `" + pc + "` 1개 파일에서만 발견됩니다.", []searchResult{index}, true},
		{"`PaymentCalculator.vue`에서 `영수증`은 92, 353, 412, 415행에서만 나옵니다.", []searchResult{inPC}, true},
		{"`PaymentCalculator.vue`에서 `영수증`은 92, 353행에서만 나옵니다.", []searchResult{inPC}, false}, // leaves out lines
		{"`PaymentCalculator.vue`에서 `영수증`은 92, 999행에 나옵니다.", []searchResult{inPC}, false},   // a line not found
		{"`PaymentCalculator.vue`에는 `영수증`이 나오지 않습니다.", []searchResult{inPC}, false},         // it is there
		{"`ShopOrderPaymentCheckOutReceiptSelector.vue`에는 `현금영수증_유형`이 없습니다.", []searchResult{notInSel}, true},
		{"`ShopOrderPaymentCheckOutReceiptSelector.vue`에서 `현금영수증_유형`을 씁니다.", []searchResult{notInSel}, false},
		{"`submitReceiptData`가 만드는 payload에는 `현금영수증`이 들어 있지 않습니다.", []searchResult{inFn}, true},
		{"`현금영수증_유형`은 `PaymentCalculator.vue`에서만 쓰이고 `ShopOrderPaymentCheckOutReceiptSelector.vue`에는 없습니다.", []searchResult{index, notInSel}, true},
	}
	for _, c := range cases {
		if got := searchMismatch(c.text, c.cited); (got == "") != c.ok {
			t.Errorf("%q: mismatch %q, want ok=%v", c.text, got, c.ok)
		}
	}
	if got := inFn.quote(nil, outlang.EN); got != "code search `현금영수증` in `submitReceiptData` (apps/erp/src/views/desk/visit/ShopOrderPaymentCheckOut.vue lines 585-802): not found" {
		t.Errorf("function scope quote: %q", got)
	}
	if got := inFn.quote(nil, outlang.KO); got != "코드 검색 `현금영수증` — `submitReceiptData` (apps/erp/src/views/desk/visit/ShopOrderPaymentCheckOut.vue 585~802행): 찾지 못함" {
		t.Errorf("function scope quote in Korean: %q", got)
	}
}

// A rest that more code would answer but no round could read is not a
// question for people: it goes to Unseen. A rest only people answer stays.
func TestCodeRestGoesToUnseen(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		asked bool
		calls int32
	}{{restCode, false, 3}, {restPeople, true, 2}} { // a code rest: the next round reads on through refresh.ts
		t.Run(tc.kind, func(t *testing.T) {
			d := openDB(t)
			addRefreshFile(t, d)
			const rest = "`refreshToken` 을 부르는 쪽은 만료 뒤 무엇을 하나요?"
			e, f := engine(t, d, func(user string) string {
				if !strings.Contains(user, "Open questions:") {
					return firstAnswer(user)
				}
				b, _ := json.Marshal(map[string]any{"resolved": []any{map[string]any{
					"id":     openID(user, "리프레시 토큰은 며칠 동안 유효한가요?"),
					"answer": []any{map[string]any{"text": "`refreshToken` 은 `maxAgeDays` 를 14 로 둔다.", "evidenceIds": []string{refIn(user, "refresh.ts")}}},
					"rest":   rest, "restKind": tc.kind,
				}}})
				return string(b)
			}, true)
			turn, err := e.Ask(ctx, Input{Question: tokenQ}, func(Event) {})
			if err != nil {
				t.Fatal(err)
			}
			asked := false
			for _, u := range turn.Answer.Unknowns {
				asked = asked || u.Question == rest
			}
			unseen := false
			for _, s := range turn.Answer.Unseen {
				unseen = unseen || strings.HasPrefix(s, rest) && strings.Contains(s, "못 푼 이유")
			}
			if asked != tc.asked || unseen == tc.asked {
				t.Errorf("asked %v (want %v), unseen %v", asked, tc.asked, turn.Answer.Unseen)
			}
			if f.Hits.Load() != tc.calls {
				t.Errorf("calls %d, want %d", f.Hits.Load(), tc.calls)
			}
		})
	}
}
