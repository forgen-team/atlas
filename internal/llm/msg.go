package llm

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/forgen-team/atlas/internal/i18n"
)

// CLIStatus.Error texts (GET /v1/llm/status) in the server language (oss-r4 U1).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.llm.cli_missing":      {En: "the claude command was not found", Ko: "claude 실행 파일을 찾지 못했어요"},
		"srv.llm.cli_unreadable":   {En: "could not read the claude login state: %s", Ko: "로그인 상태를 읽지 못했어요: %s"},
		"srv.llm.cli_badjson":      {En: "could not parse the claude login state", Ko: "로그인 상태 응답을 해석하지 못했어요"},
		"srv.llm.gateway_refused":  {En: "the gateway provider is not part of this build, so nothing was sent — set ATLAS_LLM_PROVIDER (or the workspace provider) to claudecli, anthropic or none", Ko: "이 빌드에는 gateway 공급자가 없어 아무것도 보내지 않았어요 — ATLAS_LLM_PROVIDER(또는 작업 공간 공급자)를 claudecli, anthropic, none 중 하나로 바꾸세요"},
		"srv.llm.fail.busy":        {En: "AI requests piled up, so the answer could not be written. Try again in a moment.", Ko: "AI 요청이 몰려 답을 쓰지 못했어요. 잠시 뒤 다시 시도해 주세요."},
		"srv.llm.fail.unavailable": {En: "Could not reach the AI, so the answer could not be written. Check Settings > AI, then try again.", Ko: "AI 에 연결하지 못해 답을 쓰지 못했어요. 설정 > AI 를 확인한 뒤 다시 시도해 주세요."},
		"srv.llm.fail.budget":      {En: "Today's AI limit is used up, so the answer could not be written.", Ko: "오늘 AI 한도를 다 써서 답을 쓰지 못했어요."},
		"srv.llm.fail.limit":       {En: "The AI account hit its usage limit, so the answer could not be written. It can be used again from %s.", Ko: "AI 사용 한도에 걸려 답을 쓰지 못했어요. %s부터 다시 쓸 수 있어요."},
		"srv.llm.fail.limit_open":  {En: "The AI account hit its usage limit, so the answer could not be written. Try again once the limit resets.", Ko: "AI 사용 한도에 걸려 답을 쓰지 못했어요. 한도가 풀린 뒤 다시 시도해 주세요."},
		"srv.llm.fail.other":       {En: "The AI could not write the answer. Try again in a moment.", Ko: "AI 가 답을 쓰지 못했어요. 잠시 뒤 다시 시도해 주세요."},
		"srv.llm.cli_signed_out":   {En: "not signed in — run claude once in a terminal to sign in", Ko: "로그인되어 있지 않아요 — 터미널에서 claude 를 한 번 실행해 로그인하세요"},
	})
}

// FailMessage is the screen line of a failed model call, in the server
// language. The raw error (English, HTTP codes, provider text) is for the
// log only: callers log it and show this.
func FailMessage(err error) string {
	var le *LimitError
	switch {
	case errors.As(err, &le) && !le.Resets.IsZero():
		return i18n.T("srv.llm.fail.limit", resetLabel(le.Resets))
	case errors.Is(err, ErrLimit):
		return i18n.T("srv.llm.fail.limit_open")
	case errors.Is(err, ErrBusy):
		return i18n.T("srv.llm.fail.busy")
	case errors.Is(err, ErrUnavailable):
		return i18n.T("srv.llm.fail.unavailable")
	case errors.Is(err, ErrBudget):
		return i18n.T("srv.llm.fail.budget")
	case errors.Is(err, ErrGatewayRefused):
		return err.Error() // already a screen line in the server language
	}
	return i18n.T("srv.llm.fail.other")
}

// failKeys are the screen lines FailMessage gives, by key.
var failKeys = []string{"srv.llm.fail.limit_open", "srv.llm.fail.busy", "srv.llm.fail.unavailable", "srv.llm.fail.budget", "srv.llm.fail.other"}

// rawPrefixes start the text of errors saved as is before failed answers had
// screen lines: the provider layers and the context or transport below them.
var rawPrefixes = []string{"llm:", "gateway:", "anthropic:", "egress:", "context ", "Post \""}

// StoredFailLine is the screen line, in the server language, of a failed
// call's text saved with an answer: a FailMessage line (in either language)
// as it is now; a raw error saved before there were screen lines (English,
// HTTP codes) as the line it stands for — a 429 is busy, unavailable says
// the provider could not be reached, anything else the general line. Any
// other text (a screen line of another step) is kept.
func StoredFailLine(stored string, unavailable bool) string {
	for _, k := range failKeys {
		if m, ok := i18n.Lookup(k); ok && (stored == m.En || stored == m.Ko) {
			return i18n.T(k)
		}
	}
	if !rawError(stored) {
		return stored
	}
	switch {
	case strings.Contains(stored, ErrLimit.Error()), limitWords.MatchString(stored):
		return i18n.T("srv.llm.fail.limit_open") // when it resets is not known any more
	case strings.Contains(stored, "HTTP 429"), strings.Contains(stored, ErrBusy.Error()):
		return i18n.T("srv.llm.fail.busy")
	case unavailable:
		return i18n.T("srv.llm.fail.unavailable")
	}
	return i18n.T("srv.llm.fail.other")
}

func rawError(s string) bool {
	if strings.Contains(s, "HTTP 429") {
		return true
	}
	for _, p := range rawPrefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// resetLabel is when a usage limit resets, in Korea's time: "12월 14일 오후 9시"
// (a minute only when it is not on the hour), "Dec 14, 9:00 PM KST".
func resetLabel(t time.Time) string {
	t = t.In(kst)
	if i18n.Current() != i18n.Korean {
		return t.Format("Jan 2, 3:04 PM") + " KST"
	}
	half, h := "오전", t.Hour()
	if h >= 12 {
		half, h = "오후", h-12
	}
	if h == 0 {
		h = 12
	}
	s := fmt.Sprintf("한국 시각 %d월 %d일 %s %d시", int(t.Month()), t.Day(), half, h)
	if t.Minute() != 0 {
		s += fmt.Sprintf(" %d분", t.Minute())
	}
	return s
}
