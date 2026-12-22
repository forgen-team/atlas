// Package llm routes every LLM call of atlas (usage points L1..L10, DESIGN §6)
// to a provider: the local Claude CLI, the Anthropic API, the Witems
// claude-gateway, or none. It only sends and records; saving Call rows
// (llm_calls / egress_log) and masking are the caller's job (see BeforeSend).
package llm

import (
	"context"
	"errors"
	"time"

	"github.com/forgen-team/atlas/internal/i18n"
)

// Point is an LLM usage point (DESIGN §6.2).
type Point string

// Usage points, named as in DESIGN §6.2.
const (
	L1 Point = "L1" // 걸러내기 — fast
	L2 Point = "L2" // 정책 문장화 — standard
	L3 Point = "L3" // 결정 이유 요약 — standard
	L4 Point = "L4" // 컴포넌트·흐름 서술 — standard
	L5 Point = "L5" // 용어 대응 제안 — standard
	L6 Point = "L6" // 질의응답 — deep
	L7 Point = "L7" // 영향 설명 — deep
	L8 Point = "L8" // 질문 다듬기 — fast
	L9 Point = "L9" // 사용자 여정 설명 — standard (atlas.md §3-7-5)
	// L10 업무 영역 초안 — standard (재설계 atlas.md §8-7, 결정 18): 영역 이름·역할 한 줄·띠·핵심 흐름 줄 순서 제안.
	L10 Point = "L10"
	// L11 시작점 고르기 — fast: 질문의 흐름이 시작하는 API 를 검색 후보 중에서 고른다.
	L11 Point = "L11"
	// L12 기능 설명 — standard: 한 기능(업무 이름이 붙은 API·화면 묶음)을 사용자가 묻는 꼴(무엇·누가·규칙·예외)로,
	// 그 기능 여정들의 설명(L9)을 모아 쓴다.
	L12 Point = "L12"
	// L13 주간 릴리즈 노트 — standard: 한 주의 변경 기록(놓친 곳·기능 추가/변경/삭제·계약 변경)을
	// 항목마다 지금·바뀐 뒤·할 일로, 그 주 전체를 요약으로 쓴다. 문장마다 코드 근거를 단다.
	L13 Point = "L13"
)

// Points lists every usage point in order.
var Points = []Point{L1, L2, L3, L4, L5, L6, L7, L8, L9, L10, L11, L12, L13}

// Provider names.
const (
	ProviderClaudeCLI = "claudecli"
	ProviderAnthropic = "anthropic"
	ProviderGateway   = "gateway"
	ProviderNone      = "none"
)

// Errors callers map onto behaviour.
var (
	// ErrDisabled: the point's provider is none. No process or request was made.
	ErrDisabled = errors.New("llm: disabled (provider none)")
	// ErrBudget: the daily cost or call cap is reached. Nothing was sent.
	ErrBudget = errors.New("llm: daily budget exceeded")
	// ErrUnavailable: the provider is missing, not logged in, or rejected the
	// credentials. Callers map it to HTTP 503. Other failures are plain errors.
	ErrUnavailable = errors.New("llm: provider unavailable")
	// ErrBusy: the provider stayed busy (HTTP 429, e.g. the gateway queue is
	// full) after the retries. Trying again a little later may work.
	ErrBusy = errors.New("llm: provider busy")
	// ErrGatewayRefused: the configuration names the gateway provider but this
	// build has none (GatewayInBuild). Nothing was sent; the text says what to
	// set instead, in the server language.
	ErrGatewayRefused error = gatewayRefused{}
)

type gatewayRefused struct{}

func (gatewayRefused) Error() string { return i18n.T("srv.llm.gateway_refused") }

// Request is one LLM call.
type Request struct {
	Point Point
	// Model overrides the point's configured model. Empty = from Config.
	Model  string
	System string // put the fixed prefix (contract, schema) here: it is cache-friendly
	User   string
	// MaxTokens caps the output (API providers). 0 = 4096.
	MaxTokens int
	// Timeout bounds the whole call including the retry. 0 = Config.Timeout.
	Timeout time.Duration
	// JSON appends the "JSON only" instruction to System. Pair with ExtractJSON.
	JSON bool
}

// BeforeSend runs on the final request right before it is sent (after the
// point, model and JSON instruction are resolved). The next session masks the
// payload and writes egress_log here. Returning an error cancels the call
// (it is not sent and does not count against the budget).
type BeforeSend func(ctx context.Context, req Request) (Request, error)

// Call is the record of one attempted call. The caller stores it.
type Call struct {
	ID       string
	Point    Point
	Provider string
	Model    string
	// InputTokens includes cache-creation tokens; cache reads are separate.
	InputTokens     int
	OutputTokens    int
	CacheReadTokens int
	// CostUSD is the API-equivalent cost (price table, or the CLI's own
	// figure). Under a Claude subscription (claudecli) nothing is billed.
	CostUSD float64
	OK      bool
	Error   string
	At      time.Time
	// Raw is the provider's unparsed response (CLI stdout / HTTP body).
	Raw string
}

// Result is a finished call. Call is set whenever a request was sent, also on
// failure; it is zero for ErrDisabled, ErrBudget and BeforeSend rejections.
type Result struct {
	Text string
	Call Call
}
