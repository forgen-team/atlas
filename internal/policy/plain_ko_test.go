package policy

import "testing"

// 설계 결정 3: 한국어 작업 공간의 규칙 제목은 규칙 종류별 틀 문장이고, 틀이 안 맞으면 비운다(AI 제목·코드 제목으로).
func TestPlainKo(t *testing.T) {
	cases := []struct {
		name string
		sigs []Signal
		want string
	}{
		{"거절 + 사용자가 보는 문구", []Signal{
			{Kind: SigCondition, Text: "exists", Effect: "throw", Message: "이미 사용 중인 채널명입니다.", Symbol: "src/room.service.ts#RoomService.createRoom"},
		}, "room 생성 거절 — 이미 사용 중인 채널명입니다"},
		{"주석이 동작 이름", []Signal{
			{Kind: SigCondition, Text: "room.teamId !== teamId", Effect: "throw", Message: "다른 팀의 채팅방을 수정할 수 없습니다", Note: "채팅방 수정", Symbol: "src/room.service.ts#RoomService.updateRoom"},
		}, "채팅방 수정 거절 — 다른 팀의 채팅방을 수정할 수 없습니다"},
		{"문구가 없으면 오류 코드 낱말", []Signal{
			{Kind: SigCondition, Text: "count > 0", Effect: "throw", EffectText: "throw new BusinessException(ErrorEnum.DEPARTMENT_HAS_ASSOCIATED_USERS)", Symbol: "src/dept.controller.ts#DeptController.delete"},
		}, "department 삭제 거절 — department has associated users"},
		{"뭉뚱그린 문구와 맨 조건은 틀이 없다", []Signal{
			{Kind: SigCondition, Text: "a > b", Effect: "throw", Message: "오류가 발생했습니다", Symbol: "src/x.service.ts#XService.update"},
		}, ""},
		{"입력 제한은 범위로", []Signal{
			{Kind: SigSchema, Name: "password", Value: "MinLength(6).MaxLength(20)", Symbol: "src/user.dto.ts#CreateUserDto"},
		}, "user 생성 요청: password 길이 6~20"},
		{"상수", []Signal{
			{Kind: SigConstant, Name: "MAX_PIN", Value: "3", Symbol: "src/message.service.ts#MessageService.pinMessage"},
		}, "message 고정: MAX_PIN = 3"},
		{"상태 전이", []Signal{
			{Kind: SigTransition, Name: "task.status", To: "TaskStatus.Done", Symbol: "src/task.service.ts#TaskService.stop"},
		}, "task 중지: task status → Done"},
		{"모르는 동사는 틀이 없다", []Signal{
			{Kind: SigCondition, Text: "x", Effect: "throw", Message: "안 됩니다 규칙", Symbol: "src/x.ts#frobnicate"},
		}, ""},
		{"중국어 문구는 제목이 아니다", []Signal{
			{Kind: SigCondition, Text: "id === 1", Effect: "throw", Message: "不能删除超级管理员", Symbol: "src/role.service.ts#RoleService.delete"},
		}, ""},
		{"낱말 하나뿐인 문구는 틀이 없다", []Signal{
			{Kind: SigCondition, Text: "!ok", Effect: "throw", Message: "권한", Symbol: "src/p.service.ts#PermissionService.updatePermissions"},
		}, ""},
		{"자리 표시는 …, 조회 대상의 by 꼬리는 뗀다", []Signal{
			{Kind: SigCondition, Text: "!year", Effect: "throw", Message: "${연도} 조회 시 search_year 값이 필수입니다", Symbol: "src/h.service.ts#HistoryService.getHistoryByPatientId"},
		}, "history 조회 거절 — … 조회 시 search_year 값이 필수입니다"},
		{"접근 검사 허용", []Signal{
			{Kind: SigPermission, Text: "isPublic", Effect: EffectAllow, Message: "Public route", Symbol: "src/jwt.guard.ts#JwtAuthGuard.canActivate"},
		}, "접근 검사 (JWT auth) 허용 — Public route"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PlainKo(&Candidate{Signals: tc.sigs}); got != tc.want {
				t.Fatalf("PlainKo = %q, want %q", got, tc.want)
			}
		})
	}
}
