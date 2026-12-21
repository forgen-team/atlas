package terms

import (
	"slices"
	"strings"
)

// builtin maps Korean words (stems) to the English words code uses for them:
// development vocabulary, business words common to most products (orders,
// payments, members, teams…) and service-business words (reception, billing, insurance). Multi-word entries
// ("sign in") are searched in every spelling code uses (see Variants).
// Workspace term cards and document glosses extend it (Load).
var builtin = map[string][]string{
	// people, organisations, access
	"인증": {"auth", "authenticate", "login"}, "로그인": {"login", "sign in", "auth"}, "로그아웃": {"logout", "sign out"},
	"가입": {"sign up", "register", "signup"}, "회원가입": {"sign up", "register"}, "탈퇴": {"withdraw", "delete account"},
	"토큰": {"token", "jwt"}, "세션": {"session"}, "권한": {"permission", "role", "authorize"}, "역할": {"role"},
	"비밀번호": {"password"}, "암호": {"password"}, "만료": {"expire", "ttl"}, "계정": {"account"}, "프로필": {"profile"},
	"사용자": {"user"}, "유저": {"user"}, "회원": {"member", "user"}, "멤버": {"member"}, "직원": {"staff", "employee"},
	"관리자": {"admin"}, "어드민": {"admin"}, "고객": {"customer", "client"}, "팀": {"team"}, "팀원": {"team member", "member"}, "조직": {"organization", "org"},
	"회사": {"company"}, "부서": {"department", "dept"}, "초대": {"invite", "invitation"}, "소유자": {"owner"},
	"메뉴": {"menu"}, "활동": {"activity"}, "감사": {"audit"}, "이력": {"history", "log"}, "접속": {"access", "login"},
	// commerce, billing
	"주문": {"order"}, "상품": {"product", "item"}, "장바구니": {"cart"}, "배송": {"shipping", "delivery"},
	"재고": {"stock", "inventory"}, "결제": {"payment", "pay", "checkout"}, "환불": {"refund"}, "취소": {"cancel"},
	"구독": {"subscription", "subscribe"}, "요금제": {"plan", "pricing"}, "요금": {"price", "fee", "billing"},
	"가격": {"price"}, "금액": {"amount", "price"}, "할인": {"discount"}, "쿠폰": {"coupon"}, "포인트": {"point"},
	"영수증": {"receipt"}, "청구서": {"invoice"}, "정산": {"settlement"}, "세금": {"tax"}, "부가세": {"vat", "tax"},
	"매출": {"sales", "revenue"}, "카드": {"card"}, "체크아웃": {"checkout"}, "고객사": {"customer", "tenant"},
	"무료": {"free"}, "유료": {"paid", "premium"}, "플랜": {"plan"}, "체험": {"trial"}, "무제한": {"unlimited"},
	// limits, counts
	"제한": {"limit", "max", "restrict"}, "한도": {"limit", "quota", "max"}, "상한": {"max", "limit", "cap"}, "하한": {"min"},
	"최대": {"max"}, "최소": {"min"}, "개수": {"count"}, "횟수": {"count", "attempt"}, "시도": {"attempt", "retry"},
	"이중인증": {"two factor", "2fa", "mfa"}, "2단계": {"two factor", "2fa", "mfa"}, "2단계인증": {"two factor", "2fa", "mfa"}, "강제": {"enforce", "force"},
	// sites, analytics
	"웹사이트": {"website", "site"}, "사이트": {"site", "website"}, "도메인": {"domain"}, "링크": {"link"},
	"방문자": {"visitor"}, "방문": {"visit"}, "이벤트": {"event"}, "세그먼트": {"segment"}, "리포트": {"report"},
	// content, messaging
	"게시판": {"board"}, "게시글": {"post", "article"}, "글": {"post", "article"}, "댓글": {"comment"}, "공지": {"notice", "announcement"},
	"알림": {"notification", "notify"}, "문자": {"sms", "message"}, "메시지": {"message"}, "메일": {"mail", "email"},
	"카톡": {"kakao", "kakaotalk"}, "카카오톡": {"kakao", "kakaotalk"}, "카카오": {"kakao"}, "채팅": {"chat"}, "채팅방": {"chat room", "room"},
	"문의": {"inquiry", "question"}, "수신": {"receive", "inbound", "incoming"}, "발신": {"send", "outbound"}, "들어오": {"inbound", "incoming", "receive"},
	"답장": {"reply"}, "답변": {"reply", "answer"}, "응대": {"reply", "response"}, "보류": {"hold", "pending"},
	"이메일": {"email", "mail"}, "첨부": {"attachment"}, "사진": {"photo", "image"}, "이미지": {"image"}, "파일": {"file"},
	"업로드": {"upload"}, "다운로드": {"download"}, "내보내기": {"export"}, "가져오기": {"import"}, "태그": {"tag"},
	"분류": {"category"}, "카테고리": {"category"}, "메모": {"memo", "note"}, "기록": {"log", "record", "history"}, "트리": {"tree"}, "캡차": {"captcha"}, "사전": {"dict", "dictionary"},
	// actions, states
	"생성": {"create", "generate", "만들"}, "만들": {"create", "generate", "make", "생성", "발급"}, "만드": {"create", "generate", "make"}, "발급": {"issue", "sign", "generate"},
	"등록": {"register", "create"}, "추가": {"add", "create"}, "저장": {"save", "store"}, "삭제": {"delete", "remove"},
	"수정": {"update", "edit"}, "변경": {"change", "update"}, "조회": {"get", "find", "list"}, "검색": {"search"},
	"목록": {"list"}, "상세": {"detail"}, "정렬": {"sort", "order"}, "필터": {"filter"}, "페이지": {"page"},
	"승인": {"approve"}, "거절": {"reject"}, "반려": {"reject"}, "대기": {"pending", "waiting"}, "완료": {"complete", "done"},
	"적용": {"apply"}, "재설정": {"reset"}, "초기화": {"reset", "init"}, "실패": {"fail", "error"}, "성공": {"success"}, "재시도": {"retry"}, "일괄": {"batch", "bulk"}, "동기화": {"sync"},
	"검증": {"validate", "verify"}, "유효성": {"validate", "validation"}, "암호화": {"encrypt", "hash"}, "서명": {"sign", "signature"},
	"갱신": {"renew", "refresh"}, "새로고침": {"refresh", "reload"}, "복사": {"copy"}, "병합": {"merge"}, "합치": {"merge", "병합"}, "합쳐": {"merge", "병합"}, "합친": {"merge", "병합"}, "분리": {"split"}, "나누": {"split"}, "중복": {"duplicate", "dup"}, "이동": {"move", "transfer"}, "옮기": {"move", "transfer"}, "옮겨": {"move", "transfer"},
	"공유": {"share", "sharing"}, "활성": {"active", "activate", "enable"}, "비활성": {"inactive", "deactivate", "disable"}, "잠금": {"lock", "lockout"},
	"상태": {"status", "state"}, "코드": {"code"}, "관리": {"manage", "management", "care"}, "케어": {"care"}, "오류": {"error"}, "에러": {"error"}, "예외": {"exception", "error"}, "로그": {"log"},
	"계산": {"calc", "calculate", "compute"}, "통계": {"stats", "statistics"}, "보고서": {"report"}, "대시보드": {"dashboard"},
	"실행": {"run", "execute"}, "변환": {"convert", "transform"}, "직렬화": {"serialize"}, "역직렬화": {"deserialize"},
	"파싱": {"parse"}, "비우": {"clear", "empty"}, "미리보기": {"preview"}, "공개": {"publish", "public"}, "비공개": {"private"},
	"숨김": {"hidden", "hide"}, "노드": {"node"}, "폴더": {"folder"}, "순위": {"rank"}, "점수": {"score"}, "가중치": {"weight", "boost"},
	"불용어": {"stopword"}, "변수": {"variable", "var"}, "자동": {"auto", "automatic"}, "연동": {"integration", "sync", "connect"},
	"덮어쓰": {"overwrite", "override"}, "덮어써": {"overwrite", "override"}, "지우": {"delete", "remove"}, "지워": {"delete", "remove"}, "누르": {"click", "press"}, "눌러": {"click", "press"}, "동의": {"agree", "agreement", "consent"}, "약관": {"terms"},
	// time
	"정기": {"recurring", "periodic"}, "반복": {"repeat", "recurring"},
	"일정": {"schedule"}, "스케줄": {"schedule", "cron"}, "예약": {"reservation", "appointment", "booking"},
	"날짜": {"date"}, "시간": {"time"}, "기간": {"period", "duration", "days"}, "며칠": {"days"}, "일수": {"days"}, "시간대": {"timezone"}, "휴가": {"leave", "vacation"},
	"출근": {"attendance"}, "급여": {"salary", "payroll"},
	// system, code
	"표": {"table"}, "테이블": {"table"}, "스키마": {"schema"}, "컬럼": {"column"}, "열": {"column"}, "마이그레이션": {"migration"}, "이관": {"migration", "migrate"},
	"라우트": {"route"}, "경로": {"route", "path"}, "주소": {"url", "address"}, "설정": {"config", "setting"},
	"환경": {"env", "config"}, "환경변수": {"env"}, "캐시": {"cache"}, "큐": {"queue"}, "작업": {"job", "task"},
	"웹훅": {"webhook"}, "추적": {"track", "tracker", "tracking"}, "스크립트": {"script"}, "수집": {"collect", "collection", "ingest"}, "화면": {"view", "page", "screen"}, "버튼": {"button"}, "팝업": {"modal", "dialog", "popup"},
	"모달": {"modal", "dialog"}, "입력": {"input"}, "양식": {"form"}, "언어": {"language", "locale", "i18n"},
	// what a record holds: its fields' common names
	"이름": {"name"}, "명칭": {"name"}, "길이": {"length", "len"}, "종류": {"type", "kind"}, "유형": {"type", "kind"},
	"설명": {"description", "desc"}, "제목": {"title"}, "내용": {"content", "body"}, "값": {"value"}, "순서": {"order", "sort"},
	"크기": {"size"}, "형식": {"format", "type"}, "위치": {"position", "location"}, "항목": {"item", "field"}, "필드": {"field"},
	"조건": {"condition", "filter"},
	"번역": {"translation", "i18n"}, "테마": {"theme"}, "미들웨어": {"middleware"}, "요청": {"request"}, "응답": {"response"},
	// service business: reception, billing, insurance
	"접수": {"reception", "registration"}, "수금": {"payment", "receipt", "billing"},
	"보험": {"insurance"}, "청구": {"claim", "billing"}, "수리": {"repair", "overhaul"},
	"여권": {"passport"}, "신분증": {"id card", "identification"}, "국적": {"nationality"}, "외국인": {"foreigner"},
	"서류": {"document"}, "문서": {"document"}, "서식": {"form", "template"}, "증명서": {"certificate"},
	"진단서": {"medical certificate", "certificate"}, "소견서": {"opinion"}, "의뢰서": {"referral"},
	"호출": {"call"}, "부르": {"call"}, "정비실": {"overhaul room"}, "수리실": {"consulting room", "exam room"}, "시술": {"procedure", "acting"},
	"베드": {"bed"}, "침상": {"bed"}, "배정": {"assign"}, "대기실": {"waiting room"},
	"타이머": {"timer"}, "상담": {"consult", "consultation", "counsel"}, "번호": {"number"}, "연도": {"year"},
}

// abbrev gives the other code spellings of a common abbreviation ("2FA" is
// two-factor in a path and TwoFactor in a name).
var abbrev = map[string][]string{
	"2fa": {"two factor", "mfa"}, "mfa": {"multi factor", "two factor", "2fa"}, "otp": {"one time password", "totp"},
	"sso": {"single sign on", "saml", "oauth"}, "rbac": {"role", "permission"}, "acl": {"access control", "permission"},
}

// IsAbbrev: the word is a known initialism (mfa, sso): short, yet it names
// one thing, unlike the short words most route paths carry (auth, role).
func IsAbbrev(word string) bool {
	_, ok := abbrev[strings.ToLower(word)]
	return ok
}

// stopwords are question words and filler that never help a search.
var stopwords = set("어디 어디서 어디에 어디에서 어떻게 무엇 뭐 뭔가 왜 언제 누가 누구 어느 어떤 무슨 있나 있나요 있는 있어 있어요 있다 " +
	"하나 하나요 하는 한다 되나 되나요 되는 된다 돼 정의 정의돼 정의되어 정의된 인가 인가요 것 곳 코드 부분 관련 그 이 저 좀 " +
	"알려 알려줘 보여 보여줘 나요 까요 가능 가능한 여부 얼마 몇 처리 처리하나 처리되나 처리하는 다루는 쓰는 쓰나 하면 되면 때 경우 " +
	"싶다 싶어 싶어요 싶은데 싶습니다 원해 원해요 원한다 해야 해요 해줘 해주세요 내가 제가 우리가 나는 저는 " +
	"the and where what how does for with from this that is are which who when why do in on of to " +
	"want wants would like should could please need needs let our we you your into about some any can all also just only " +
	"work works working worked happen happens happened happening thing things else")

// Means reports whether the built-in dictionary gives the code word for the
// Korean word ("문자" → message).
func Means(word, code string) bool {
	return slices.Contains(builtin[word], code)
}

// Builtin is what the built-in dictionary gives for a Korean word, a filler
// word included (코드 → code): a caller that knows the word names a thing
// can still read it.
func Builtin(word string) []string {
	return slices.Clone(builtin[word])
}

func set(words string) map[string]bool {
	out := map[string]bool{}
	for _, w := range splitSpace(words) {
		out[w] = true
	}
	return out
}
