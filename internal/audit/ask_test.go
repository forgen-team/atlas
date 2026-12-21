package audit

import "testing"

// TestPRQuestion: ticket keys, tags, branches and the commit prefix are cut;
// merges, back-merges, reverts and short titles ask nothing.
func TestPRQuestion(t *testing.T) {
	for title, want := range map[string]string{
		"fix(bi): 견적별 통계에서 owner_basis 가 없으면 세차 줄을 다시 작업자로 센다 (release/20261214)": "견적별 통계에서 owner_basis 가 없으면 세차 줄을 다시 작업자로 센다",
		"feat(tablet): 작성 링크를 알림톡과 문자 중에 골라 보낸다 (SH12-157)":                       "작성 링크를 알림톡과 문자 중에 골라 보낸다",
		"[결제단말기] 기능 스위치가 닫힌 병원은 수금 화면을 운영과 같게 둔다":                                 "기능 스위치가 닫힌 병원은 수금 화면을 운영과 같게 둔다",
		"SH12-103 도장관리 v1 수정 API 3개를 410 으로 거절한다":                                 "도장관리 v1 수정 API 3개를 410 으로 거절한다",
		"[백머지] main → release/20261214":                                            "",
		"chore: release/20261214 → develop 백머지 (12/16)":                            "",
		"Revert \"feat: 예약 상태 전송\"":                                                "",
		"Fix/members":                                                              "",
	} {
		if got := prQuestion(title); got != want {
			t.Errorf("%q: got %q want %q", title, got, want)
		}
	}
}
