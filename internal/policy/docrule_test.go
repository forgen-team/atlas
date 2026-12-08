package policy

import (
	"reflect"
	"testing"
)

// Rule sentences: whole sentences with a norm, never results, reports or
// pieces cut inside a word (DESIGN §12.1 "문서 규칙 후보").
func TestDocRuleSentences(t *testing.T) {
	cases := []struct {
		line string
		want []string
	}{
		// rules
		{"비밀번호는 8자 이상이어야 한다.", []string{"비밀번호는 8자 이상이어야 한다."}},
		{"- 메시지는 전송 후 **5분 이내**에만 수정 가능합니다.", []string{"메시지는 전송 후 **5분 이내**에만 수정 가능합니다."}},
		{"| 첨부 | 100MB 이상의 파일은 업로드 불가 |", []string{"100MB 이상의 파일은 업로드 불가"}},
		{"화면을 연다. 배송일수가 5일 미만이면 보관료를 추가하지 않는다. 끝.", []string{"배송일수가 5일 미만이면 보관료를 추가하지 않는다."}},
		{"Tokens must expire 30 minutes after login.", []string{"Tokens must expire 30 minutes after login."}},
		// results, measurements, reports
		{"통합 117건 전부 통과, typecheck 통과", nil},
		{"개인화 메시지 클릭률 46.7%, 발송 31,000건 이상 달성", nil},
		{"총 1,050건 이상의 커밋을 생성했다.", nil},
		{"월 $862 절감 적용 시 9.3만원까지 가능", nil},
		{"대상 214건 전부 서명 직전 스냅샷 보유", nil},
		{"TTL 값이 60초 이상이라는 단언 금지", nil},
		// no norm: a description
		{"마지막 방문일로부터 30일 이내 | 재진", nil},
		// cut inside a word, or a cut code span
		{"ow is not defined 거부로 3회 이상 실패하면 중단해야 한다", nil},
		{"`code_ma 5건 이상이면 막아야 한다", nil},
	}
	for _, c := range cases {
		var got []string
		for _, s := range sentences(c.line) {
			if r, ok := ruleOf(s); ok {
				got = append(got, r.phrase)
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q → %q, want %q", c.line, got, c.want)
		}
	}
}

// A plain line continuing a wrapped sentence is not a sentence start; fenced code is skipped.
func TestDocRulesSkipWrappedAndCode(t *testing.T) {
	sec := section{ref: docRef{itemKind: "doc", itemID: "d"}, lines: []string{
		"긴 설명이 줄바꿈되어 이어지고",
		"7일 이내에만 취소할 수 있어야 한다.",
		"",
		"```",
		"// 3회 이상이면 막아야 한다.",
		"```",
		"예약은 3회 이상 변경할 수 없다.",
	}}
	var out []docRule
	docRulesOf(sec, &out, 10)
	if len(out) != 1 || out[0].phrase != "예약은 3회 이상 변경할 수 없다." || out[0].number != "3" {
		t.Fatalf("rules: %+v", out)
	}
}

func TestNormSentence(t *testing.T) {
	if normSentence("예약 취소는 **주문 30분 전까지**.") != normSentence("예약  취소는 주문 30분 전까지") {
		t.Error("emphasis, spacing and the final period do not make another rule")
	}
}

// A document-rule candidate that goes away takes its card along unless a
// person reviewed it; cards left behind by earlier rules go too.
func TestGoneDocRuleCardsRetire(t *testing.T) {
	db := openDB(t)
	card := func(id, status string) {
		mustExec(t, db, `INSERT INTO cards (id, workspace_id, kind, title, body_json, grade, status, origin, snapshot_group, created_at, updated_at)
			VALUES (?, ?, 'question', 'q', ?, 'doc', ?, 'extracted', 'g', 'x', 'x')`, id, ws, `{"candidateId":"cand-`+id+`"}`, status)
	}
	cand := func(id, key, state, cardID string) {
		mustExec(t, db, `INSERT INTO policy_candidates (id, workspace_id, snapshot_group, signals_json, score, input_hash, state, kind, cand_key, card_id)
			VALUES (?, ?, 'g', '[]', 1, 'h', ?, 'question', ?, NULLIF(?, ''))`, id, ws, state, key, cardID)
	}
	card("junk", "unreviewed")
	cand("cand-junk", "doc:old|1", StateLive, "junk")
	card("seen", "unreviewed")
	cand("cand-seen", "doc:old|2", StateLive, "seen")
	mustExec(t, db, `INSERT INTO reviews (target_kind, target_id, verdict, at, snapshot_group) VALUES ('card', 'seen', 'unsure', 'x', 'g')`)
	card("kept", "confirmed")
	cand("cand-kept", "doc:old|3", StateLive, "kept")
	card("orphan", "unreviewed")
	cand("cand-orphan", "doc:older|4", StateGone, "")
	card("todo", "unreviewed")
	cand("cand-todo", "comment:x", StateGone, "")

	ch, err := persist(ctx, db, ws, "g", KindQuestion, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := retireOrphanDocCards(ctx, db, ws, &ch); err != nil {
		t.Fatal(err)
	}
	archived := map[string]bool{}
	rows, err := db.Query(`SELECT id, archived_at IS NOT NULL FROM cards`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		var a bool
		if err := rows.Scan(&id, &a); err != nil {
			t.Fatal(err)
		}
		archived[id] = a
	}
	rows.Close()
	want := map[string]bool{"junk": true, "seen": false, "kept": false, "orphan": true, "todo": false}
	if !reflect.DeepEqual(archived, want) || ch.Retired != 2 {
		t.Fatalf("archived %v (retired %d), want %v", archived, ch.Retired, want)
	}
}
