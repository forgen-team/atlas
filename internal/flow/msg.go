package flow

import "github.com/forgen-team/atlas/internal/i18n"

// Flow words made at read time, in the server's language (i18n.Current).
// The journey stage names (StageName*) and the trace's step text stay Korean:
// the journey narration prompt reads them; StageLabel translates a stage name
// for the screen. The "(whole function)" mark on a handler step follows the
// server language (Korean is unchanged, so Korean narration inputs are too).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.flow.stage.screen":   {En: "Screen", Ko: "화면"},
		"srv.flow.stage.client":   {En: "FE API module", Ko: "FE API 모듈"},
		"srv.flow.stage.route":    {En: "API", Ko: "API"},
		"srv.flow.stage.handler":  {En: "Handler", Ko: "처리 함수"},
		"srv.flow.stage.table":    {En: "DB table", Ko: "DB 표"},
		"srv.flow.stage.service":  {En: "Service", Ko: "서비스"},
		"srv.flow.stage.call":     {En: "Call", Ko: "호출"},
		"srv.flow.tables":         {En: "%s tables", Ko: "%s 표"},
		"srv.flow.user":           {En: "%s users", Ko: "%s 사용자"},
		"srv.flow.user.admin":     {En: "admins", Ko: "관리자"},
		"srv.flow.user.tablet":    {En: "tablet users", Ko: "태블릿 사용자"},
		"srv.flow.user.kiosk":     {En: "kiosk users", Ko: "키오스크 사용자"},
		"srv.flow.user.partner":   {En: "partners", Ko: "파트너"},
		"srv.flow.user.mobile":    {En: "mobile users", Ko: "모바일 사용자"},
		"srv.flow.user.ev_app":    {En: "front-end app %s", Ko: "프런트 앱 %s"},
		"srv.flow.user.ev_routes": {En: "%s screens under %s: %d", Ko: "%s 의 %s 화면 %d개"},
		"srv.flow.no_area":        {En: "No area", Ko: "영역 없음"},
		// the handler step reads the whole function (no call site narrowed it)
		"srv.flow.whole_function": {En: "(whole function)", Ko: "(함수 전체)"},
	})
}

// StageLabel is a journey stage name (Stages) in the current language.
func StageLabel(name string) string {
	switch name {
	case StageNameScreen:
		return i18n.T("srv.flow.stage.screen")
	case StageNameAPI:
		return i18n.T("srv.flow.stage.route")
	case StageNameService:
		return i18n.T("srv.flow.stage.service")
	case StageNameCall:
		return i18n.T("srv.flow.stage.call")
	case StageNameTable:
		return i18n.T("srv.flow.stage.table")
	}
	return name
}
