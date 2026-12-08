package main

import "github.com/forgen-team/atlas/internal/i18n"

// Usage of `atlas dev` (cli_dev.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.dev": {
			En: "  atlas [--data-dir DIR] dev seed-cards <workspace>   (for development: make test cards, claims, evidence and recheck events from the real code of the latest git snapshot)",
			Ko: "  atlas [--data-dir DIR] dev seed-cards <작업공간>   (개발용: 최근 git 스냅샷의 실제 코드로 시험 카드·주장·근거·재확인 이벤트를 만든다)"},

		"dev.few_constants":    {En: "found fewer than 3 `const NAME = number` lines in the snapshot (found %d)", Ko: "스냅샷에서 `const 이름 = 숫자` 줄을 3개 이상 찾지 못했습니다(찾은 수 %d)"},
		"dev.made":             {En: "made %d test cards (snapshot %s).\n", Ko: "시험 카드 %d개를 만들었습니다(스냅샷 %s).\n"},
		"dev.no_snapshot":      {En: "no finished git snapshot. Run atlas sync <workspace> first", Ko: "완료된 git 스냅샷이 없습니다. 먼저 atlas sync <작업공간> 을 실행하세요"},
		"dev.no_evidence":      {En: "could not make evidence (%s:%d): %v\n", Ko: "근거를 만들지 못했습니다(%s:%d): %v\n"},
		"dev.no_code_evidence": {En: "could not make code evidence at %s:%d", Ko: "%s:%d 에서 코드 근거를 만들지 못했습니다"},
		"dev.claim.constant":   {En: "Constant `%s` is set to %s.", Ko: "`%s` 상수는 %s 으로 정해져 있다."},
		"dev.claim.value":      {En: "`%s` is %s.", Ko: "`%s` 값은 %s 이다."},
		"dev.claim.unknown":    {En: "Whether changing this value needs an operations notice is not known yet.", Ko: "이 값을 바꿀 때 운영 공지가 필요한지는 아직 모른다."},
		"dev.claim.prod":       {En: "`%s` is %s in production too.", Ko: "`%s` 는 %s 으로 운영 환경에서도 같다."},
		"dev.claim.decision":   {En: "The value seems set conservatively to reduce load.", Ko: "부하를 줄이려고 이 값을 보수적으로 잡은 것으로 보인다."},
		"dev.title.base":       {En: "%s threshold", Ko: "%s 기준값"},
		"dev.title.prod":       {En: "%s production value", Ko: "%s 운영값"},
		"dev.title.conflict":   {En: "%s in documents and code", Ko: "%s 문서와 코드"},
		"dev.title.decision":   {En: "Why %s has this value", Ko: "%s 값을 둔 이유"},
		"dev.note.confirmed":   {En: "checked in the code", Ko: "코드로 확인"},
		"dev.note.asked":       {En: "ask a senior whether the value differs per environment", Ko: "환경마다 값이 다른지 선임에게 확인"},
		"dev.doc.quote":        {En: "Operations wiki: `%s` is set to %d.", Ko: "운영 위키: `%s` 는 %d 으로 둔다."},
		"dev.doc.id":           {En: "Operations wiki", Ko: "운영 위키"},
		"dev.doc.heading":      {En: "Settings", Ko: "설정값"},
		"dev.metric":           {En: "commits that changed this file in the last 90 days (test value)", Ko: "최근 90일 이 파일을 바꾼 커밋 수(시험 값)"},
		"dev.question":         {En: "Who sets %s and when does it change?", Ko: "%s 값은 누가 정하고 언제 바꾸나?"},
		"dev.question.why":     {En: "the code has only the value, not the reason for it", Ko: "코드에는 값만 있고 결정 이유가 없다"},
	})
}
