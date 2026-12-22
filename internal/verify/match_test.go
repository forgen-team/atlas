package verify

import (
	"testing"

	"github.com/forgen-team/atlas/internal/evidence"
)

// The false drops found in stored answers (TestTuneVerify in internal/ask),
// one case per cause, and the fabrications that must still fail.
func TestLiteralsTolerance(t *testing.T) {
	code := evidence.Evidence{Kind: evidence.KindCodeSpan, Quote: "useDotenv: true\ncustom:\n  dotenv:\n    include:\n      - A_KEY\nconst x = sendCrawling2faFailed()",
		Locator: evidence.Locator{Repo: "acme-insurance-backend", Path: "src/desk/useDeskTable.test.ts", StartLine: 3, EndLine: 17}}
	pr := evidence.Evidence{Kind: evidence.KindPR, Quote: "state: MERGED\nbranch: feature/a -> develop", Locator: evidence.Locator{DocID: "acme-shop-backend#3372", ItemID: "x"}}
	facts := evidence.Evidence{Kind: evidence.KindMetric, Quote: "쓰는 곳: acme-shop-backend:src/a.ts:3", Locator: evidence.Locator{Repo: "acme-shop-backend", Path: "src/a.ts"}}
	doc := evidence.Evidence{Kind: evidence.KindDocSection, Quote: "담당: 홍길동 <hong@example.com>\n* 가격 구간이 **3단계(1 / 2 / 3+)** 로 \\~ 줄어든다 (`GIFTICON\\_API\\_KEY`)"}
	for _, c := range []struct {
		name  string
		claim string
		ev    evidence.Evidence
		ok    bool
	}{
		{"repo name", "`acme-insurance-backend` 는 `useDotenv` 를 켠다.", code, true},
		{"file name", "`useDeskTable.test.ts` 에 있다.", code, true},
		{"file stem as name", "`useDeskTable` 테스트가 있다.", code, true},
		{"repo/path", "`acme-insurance-backend/src/desk/useDeskTable.test.ts` 에 있다.", code, true},
		{"dotted member path", "`custom.dotenv.include` 로 키를 고른다.", code, true},
		{"dotted path with a fake member", "`custom.dotenv.exclude` 로 키를 뺀다.", code, false},
		{"line in range", "이 설정은 9행에 있다 (`useDotenv`).", code, true},
		{"line out of range", "이 설정은 42행에 있다 (`useDotenv`).", code, false},
		{"file:line in range", "`useDeskTable.test.ts:9` 의 `useDotenv` 를 본다.", code, true},
		{"path:lines in range", "`src/desk/useDeskTable.test.ts:4-17` 을 본다.", code, true},
		{"repo:path:line", "`acme-insurance-backend:src/desk/useDeskTable.test.ts:3` 을 본다.", code, true},
		{"file:line out of range", "`useDeskTable.test.ts:42` 를 본다.", code, false},
		{"another file:line", "`useDeskTable.ts:9` 를 본다.", code, false},
		{"another repo", "`acme-shop-backend:src/desk/useDeskTable.test.ts:9` 를 본다.", code, false},
		{"repo/path:line", "`acme-insurance-backend/src/desk/useDeskTable.test.ts:9` 를 본다.", code, true},
		{"repo/path:line out of range", "`acme-insurance-backend/src/desk/useDeskTable.test.ts:90` 를 본다.", code, false},
		{"repo/path:line named by facts", "`acme-shop-backend/src/a.ts:3` 을 본다.", facts, true},
		{"repo/path:line facts do not name", "`acme-shop-backend/src/a.ts:4` 을 본다.", facts, false},
		{"line after a file:line", "`useDeskTable.test.ts:9` 와 `:12` 를 본다.", code, true},
		{"line after a file:line out of range", "`useDeskTable.test.ts:9` 와 `:40` 을 본다.", code, false},
		{"bare line with no file before", "`:12` 를 본다.", code, false},
		{"file:line of a document", "`a.md:3` 을 본다.", doc, false},
		{"glued number", "2FA 실패를 알린다 (`sendCrawling2faFailed`).", code, true},
		{"glued number not in text", "3FA 실패를 알린다 (`sendCrawling2faFailed`).", code, false},
		{"PR number from the document id", "PR #3372 로 develop 에 머지됐다.", pr, true},
		{"PR id as code", "`acme-shop-backend#3372` 로 머지됐다.", pr, true},
		{"another PR number", "PR #3373 로 머지됐다.", pr, false},
		{"place number is not a value", "3372건이 머지됐다.", pr, false},
		{"markdown emphasis", `"3단계(1 / 2 / 3+)" 로 줄어든다.`, doc, true},
		{"markdown escape", "`GIFTICON_API_KEY` 를 쓴다.", doc, true},
		{"elided code", "`3단계(1 ... 3+)` 로 줄어든다.", doc, true},
		{"outbound mask", `담당은 "홍길동 <«PII:email»>" 이다.`, doc, true},
		{"changed value", `"4단계(1 / 2 / 3+)" 로 줄어든다.`, doc, false},
		{"paraphrase in quotes", `"3단계로 줄인다" 고 적혀 있다.`, doc, false},
	} {
		if got := Literals(c.claim, c.ev); got.OK != c.ok {
			t.Errorf("%s: %q ok=%v want %v (missing %v)", c.name, c.claim, got.OK, c.ok, got.Missing)
		}
	}
}

func TestQuoteMatches(t *testing.T) {
	excerpt := "* 가격 구간이 5단계(1 / 2 / 3\\~4 / 5+)에서 **3단계(1 / 2 / 3+)** 로 축소됩니다.\n* 이관 조건은 함수\\(src/a.ts\\)를 씁니다.\n" +
		"7+ 재업그레이드\"로 결정한 후속 작업.\naxios `config` 객체를 걸러내지 않아, 키가 CloudWatch Logs와 Sentry에 기록된다.\nOwner: hong@example.com"
	for _, c := range []struct {
		quote string
		ok    bool
	}{
		{"가격 구간이 5단계(1 / 2 / 3~4 / 5+)에서 3단계(1 / 2 / 3+) 로 축소됩니다.", true}, // emphasis and escape in the source
		{"가격 구간이 5단계(1 / 2 / 3~4 / 5+)에서 **3단계(1 / 2 / 3+)** 로 축소됩니다.", true},
		{"이관 조건은 함수(src/a.ts)를 씁니다", true},
		{`"7+ 재업그레이드"로 결정한 후속 작업.`, true}, // the quote mark the cut excerpt lost
		{"axios `config` 객체를 걸러내지 않아 … CloudWatch Logs와 Sentry에 기록된다", true},
		{"axios `config` 객체를 걸러내지 않아 ... Sentry에", true},
		{"“7+ 재업그레이드”로 결정한", true},
		{"Owner: «PII:email»", true},
		{"가격 구간이 4단계에서", false},
		{"CloudWatch Logs와 Sentry에 … axios", false}, // parts out of order
		{"가 … 다", false}, // parts too short to mean anything
		{"…", false},
	} {
		if got := QuoteMatches(excerpt, c.quote); got != c.ok {
			t.Errorf("%q: %v want %v", c.quote, got, c.ok)
		}
	}
}

func TestWidenIn(t *testing.T) {
	src := "## 작업\n배치는 `(정산_pk, 정산번호)` 로 구분되고 유니크(`정산제출명세서`) 다.\n다음 줄"
	cut := "배치는 `(정산_pk, 정산번호)` 로 구분되고 유니크(`정산제출명세"
	if got := widenIn(src, cut); got != "배치는 `(정산_pk, 정산번호)` 로 구분되고 유니크(`정산제출명세서`) 다." {
		t.Fatalf("widened %q", got)
	}
	if got := widenIn(src, "없는 글"); got != "없는 글" {
		t.Fatalf("not in source: %q", got)
	}
}

// A name the excerpt cut in two is read from the stored item (Check).
func TestCheckReadsCutExcerpt(t *testing.T) {
	f := setup(t)
	exec(t, f.db, `INSERT INTO raw_items (id, source_id, kind, external_id, title, body, body_hash) VALUES ('pr7', 'src', 'pr', 'pay#7', '배치', ?, 'h2')`,
		"배치는 (정산_pk, 정산번호) 로 구분되고 유니크(`정산제출명세서`) 다.")
	ev, err := evidence.ItemQuote(ctx, f.db, "ws", "pr7", evidence.KindPR, "배치는 (정산_pk, 정산번호) 로 구분되고 유니크(`정산제출명세")
	if err != nil {
		t.Fatal(err)
	}
	res, err := Check(ctx, f.db, NewPack([]evidence.Evidence{ev}), []Sentence{
		{Text: "`정산제출명세서` 의 배치는 `정산_pk` 로 나뉜다 (PR #7).", EvidenceIDs: []string{"E1"}},
		{Text: "`정산제출내역` 의 배치는 `정산_pk` 로 나뉜다.", EvidenceIDs: []string{"E1"}},
	}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Log[0].Status != StatusKept || res.Log[1].Status != StatusDropped {
		t.Fatalf("log %+v", res.Log)
	}
}
