package audit

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/policy"
)

func outsideItem(t *testing.T, db *sql.DB, id, kind, body string) {
	t.Helper()
	run(t, db, `INSERT INTO raw_items (id, source_id, kind, external_id, created_at, title, body, meta_json, body_hash)
		VALUES (?, 'SRC_BB', ?, ?, '2026-11-01T00:00:00Z', '', ?, '{}', 'x')`, id, kind, id, body)
	run(t, db, `INSERT INTO raw_items_fts (rowid, title, body) SELECT rowid, title, body FROM raw_items WHERE id = ?`, id)
}

// strictFixture: one candidate per case, and outside items that mention
// each candidate's names, values or wording.
func strictFixture(t *testing.T) *sql.DB {
	t.Helper()
	db := newDB(t)
	run(t, db, `INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('SRC_BB', ?, 'bitbucket', 'bb', '{}')`, ws)
	type sig = map[string]any
	cands := []struct {
		key, symbol string
		signals     []sig
	}{
		// names only — an error class, a common column, a function name
		{"errclass", "auth.login", []sig{{"kind": "message", "name": "UnauthorizedError", "message": "", "literals": []string{}}}},
		{"column", "push.save", []sig{{"kind": "schema", "name": "updated_at", "value": "updated_at", "parts": []string{"updated_at", "created_at"}, "literals": []string{}}}},
		{"function", "crm.sendMessageToCustomer", []sig{{"kind": "condition", "text": "list.length === 0", "literals": []string{"0"}}}},
		// the rule's compared value, its message, a template message, a test title
		{"value", "pkg.restart", []sig{{"kind": "condition", "text": "현재상태 !== 'TERMINATE'", "literals": []string{"'TERMINATE'"}}}},
		{"message", "cal.onAddBlocked", []sig{{"kind": "message", "message": "오늘 이전 날짜에는 일정을 추가할 수 없습니다.", "literals": []string{}}}},
		{"template", "giftwrap.auto", []sig{{"kind": "message", "message": "선물포장 연간 사용 가능 횟수(${한도}회)를 모두 사용해 자동 제출하지 않았습니다.", "literals": []string{}}}},
		{"testname", "pkg.expire", []sig{{"kind": "test", "name": "만료일시는 시작일시보다 이전일 수 없다", "literals": []string{}}}},
		// wording too common to name one rule: in many outside items, in many code files
		{"generic", "sso.classify", []sig{{"kind": "message", "message": "잠시 후 다시 시도해 주세요.", "literals": []string{}}}},
		{"boiler", "acl.check", []sig{{"kind": "message", "message": "권한이 없어 이 화면을 열 수 없습니다.", "literals": []string{}}}},
	}
	for i, c := range cands {
		raw, _ := json.Marshal(c.signals)
		run(t, db, `INSERT INTO policy_candidates (id, workspace_id, snapshot_group, signals_json, score, input_hash, state, kind, cand_key, title, symbol_path, docs_json)
			VALUES (?, ?, 'g', ?, ?, 'h', 'live', 'policy', ?, ?, ?, ?)`, c.key, ws, string(raw), float64(100-i), c.key, c.key, c.symbol,
			// the policy pass's own (lenient) match is not trusted by the strict check
			`{"matches":[{"probe":"sendMessageToCustomer","where":"pr:PRX"}],"conflicts":[]}`)
	}
	outsideItem(t, db, "PR1", "pr", "naver-booking 인증은 onRequest 훅 + `UnauthorizedError`")
	outsideItem(t, db, "PR2", "pr", "push_template — title · body · created_at · updated_at")
	outsideItem(t, db, "PR3", "pr", "`sendMessageToCustomer` 는 변수 병합을 한다")
	outsideItem(t, db, "PR4", "pr", "재시작은 TERMINATE 상태일 때만 된다")
	outsideItem(t, db, "PR5", "pr", "툴팁(「오늘 이전 날짜에는 일정을 추가할 수 없습니다.」)")
	outsideItem(t, db, "PR6", "pr", "거부 문구: 「선물포장 연간 사용 가능 횟수(20회)를 모두 사용했습니다.」")
	outsideItem(t, db, "IS1", "issue", "테스트: 만료일시는 시작일시보다 이전일 수 없다")
	for i := range maxProbeItems + 1 {
		outsideItem(t, db, fmt.Sprint("SL", i), "slack_msg", "오류가 났어요. 잠시 후 다시 시도해 주세요")
	}
	outsideItem(t, db, "PR7", "pr", "권한이 없어 이 화면을 열 수 없습니다 안내를 통일")
	for i := range maxProbeFiles + 1 {
		run(t, db, `INSERT INTO code_fts (rowid, path, content) VALUES (?, ?, ?)`, i+1, fmt.Sprintf("src/v%d.vue", i), "toast('권한이 없어 이 화면을 열 수 없습니다.')")
	}
	return db
}

// The strict probe: names (error class, column, function) never back a
// rule; a compared value, a message (also a template's literal piece) and a
// test title do; wording common to many outside items or code files does not.
func TestStrictPolicySupport(t *testing.T) {
	db := strictFixture(t)
	m := policySupport(ctx, &env{db: db, workspaceID: ws, p: Params{PolicyTop: 50}.WithDefaults()})
	got := map[string]string{}
	for _, s := range m.Sample.([]policySample) {
		got[s.Title] = s.Basis + " " + s.Outside
	}
	want := map[string]string{
		"errclass": " ", "column": " ", "function": " ", "generic": " ", "boiler": " ",
		"value":    "값 pr: TERMINATE",
		"message":  "문구 pr: 오늘 이전 날짜에는 일정을 추가할 수 없습니다",
		"template": "문구 pr: 선물포장 연간 사용 가능 횟수",
		"testname": "문구 issue: 만료일시는 시작일시보다 이전일 수 없다",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("samples:\n got %v\nwant %v", got, want)
	}
	wantRatio(t, m, 4, 9)
	if m.Version != PolicyVersion || PolicyVersion < 2 {
		t.Fatalf("version = %d", m.Version)
	}
	if b := m.Extra["byBasis"].(map[string]int); b[basisPhrase] != 3 || b[basisValue] != 1 {
		t.Fatalf("byBasis = %v", b)
	}
	// Reproducible: the same input gives the same metric.
	for range 3 {
		if again := policySupport(ctx, &env{db: db, workspaceID: ws, p: Params{PolicyTop: 50}.WithDefaults()}); !reflect.DeepEqual(again, m) {
			t.Fatalf("policy support changed: %+v / %+v", again, m)
		}
	}
}

func TestCandidateProbesKeepWordingAndValuesOnly(t *testing.T) {
	c := policy.Candidate{Symbol: "src/a.ts#RecordService.sync주문쿠폰", Signals: []policy.Signal{
		{Kind: policy.SigCondition, Name: "DISCOUNT_LIMIT", Text: "!담당판매자Id && 상품코드 === '40710' && 판정.kind === '자기문서미송신'",
			Message: "포장 쿠폰에 담당판매자가 없습니다.", Note: "포장 쿠폰 시 담당판매자가 있어야 한다", Refs: []string{"MPH_RANGE_CM"},
			Literals: []string{"'40710'", "'자기문서미송신'", "'Y'", "'calcDiscount'", "'ACTIVE_STATE'"}},
		{Kind: policy.SigMessage, Name: "BadRequestError", Message: "${이름} 연락은 쿠폰을 골라야 나갑니다.\\n받는 사람을 「선택한 쿠폰을 받은 고객」로 바꿔 주세요."},
		{Kind: policy.SigConstant, Name: "STATUS", Value: "PaymentStatus", Parts: []string{"ACTIVE: 'ACTIVE'", "PENDING", "updated_at", "횟수차감형"}},
		{Kind: policy.SigTest, Name: "없으면 「-」"},
	}}
	var got []string
	for _, p := range candidateProbes(c) {
		got = append(got, p.basis+":"+p.text)
	}
	want := []string{
		"문구:포장 쿠폰에 담당판매자가 없습니다", "문구:포장 쿠폰에 담당판매자가",
		"문구:연락은 쿠폰을 골라야 나갑니다", "문구:연락은 쿠폰을 골라야",
		"문구:받는 사람을 「선택한 쿠폰을 받은 고객」로 바꿔 주세요", "문구:받는 사람을 「선택한 쿠폰을 받은 고객」로 바꿔",
		"값:자기문서미송신", "값:ACTIVE_STATE", "값:ACTIVE", "값:PENDING", "값:횟수차감형",
		"문구:포장 쿠폰 시 담당판매자가 있어야 한다",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("probes:\n got %q\nwant %q", got, want)
	}
	for _, name := range []string{"선택한 쿠폰을 받은 고객", "sync주문쿠폰", "DISCOUNT_LIMIT", "BadRequestError", "PaymentStatus", "updated_at", "MPH_RANGE_CM", "calcDiscount"} {
		for _, p := range got {
			if strings.HasSuffix(p, ":"+name) {
				t.Errorf("name %q became a probe", name)
			}
		}
	}
}
