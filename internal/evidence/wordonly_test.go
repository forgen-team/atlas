package evidence

import "testing"

func TestWordOnly(t *testing.T) {
	cases := []struct {
		name, claim, quote string
		want               bool
	}{
		// 실데이터 사본의 '근거 어긋남' 4건: 낱말 하나만 같고 값을 말하지 않음
		{"PR 카테고리", "'카테고리' 관련 값: `MEMO_PIN_LIMIT` 의 3",
			"- 포장비 `13020 → 13022000` 치환과 `04`항 `05`목 분류 대상(카테고리 `3300`·`290`·`930` 접두)이 작성요령과 맞는지 봐 주세요.", true},
		{"PR 전화번호(더 긴 낱말 안)", "'전화번호' 관련 값: `!접수.전화번호 || 접수.전화번호.length < 8` 의 8",
			"이름·연락처가 같은 고객이 2명 이상이어도 연결하지 않는다. 휴대전화번호로 2명 이상이면 집전화번호 단계로 넘어가지 않는다(스펙 shop-specs #1122).", true},
		{"PR 주민등록번호(숫자가 앞)", "'주민등록번호' 관련 값: `((parseInt(주민등록번호.charAt(6), 10) - 1) % 4) + 1 <= 2` 의 2",
			"| 공통 `AE_INVALID_PARAMETER` | 400 | 주민등록번호로 생년월일을 알 수 없는 고객 |", true},
		{"문서 법 조항", "'정보통신망법' 관련 값: `AD_MIN_HOUR_24` 의 8",
			`3. **법적 정의:** 정보통신망법 제50조 제1항 "영리 목적의 광고성 정보"`, true},
		// 같은 낱말에 다른 값을 말함 = 실제 어긋남
		{"값이 다름", "'야간할증' 관련 값: `NIGHT_HOUR` 의 22", "야간할증은 21시 이후 적용한다", false},
		// 코드 이름까지 맞음 = 같은 대상
		{"코드 이름도 맞음", "'카테고리' 관련 값: `MEMO_PIN_LIMIT` 의 3", "카테고리 고정 상한은 `MEMO_PIN_LIMIT` = 5", false},
		// 다 맞으면 어긋남이 아님
		{"모두 맞음", "'야간할증' 관련 값: 22", "야간할증은 22시 이후", false},
	}
	for _, c := range cases {
		if got := WordOnly(Verify(c.claim, c.quote), c.quote); got != c.want {
			t.Errorf("%s: WordOnly = %v, want %v (%+v)", c.name, got, c.want, Verify(c.claim, c.quote))
		}
	}
}
