package ask

import (
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
)

func TestMarkMeans(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "태블릿", Terms: []string{"tablet", "태블릿"}, Weight: 1}, {Key: "동의서", Terms: []string{"consent", "동의서"}, Weight: 1}, {Key: "태그", Terms: []string{"tag", "태그"}, Weight: 1}}
	got := markMeans(terms, "태블릿으로 환자가 쓴 동의서는 어디에 저장돼? 태그를 붙이고 태그로 거르면?")
	want := map[string]bool{"태블릿": true, "동의서": false, "태그": false}
	for _, g := range got {
		if g.Means != want[g.Key] {
			t.Errorf("%s: Means = %v, want %v", g.Key, g.Means, want[g.Key])
		}
	}
	// a path that says only the means says nothing of the thing
	label := "POST /tablet/photo-requests"
	if n, _ := preScore(label, got, "", 0, false); n != 0 {
		t.Errorf("preScore(%s) name = %d, want 0", label, n)
	}
}

func TestShortResource(t *testing.T) {
	tag := flow.SeedTerm{Key: "태그", Terms: []string{"tag", "태그"}}
	link := flow.SeedTerm{Key: "링크", Terms: []string{"link", "링크"}}
	for _, c := range []struct {
		label string
		term  flow.SeedTerm
		want  bool
	}{
		{"PUT /workflows/:workflowId/tags", tag, true},
		{"POST /indemnity/link/:token/claim/lookup-sessions", link, false},
		{"GET /links", link, true},
		{"GET /tags", flow.SeedTerm{Key: "tag", Terms: []string{"tag"}}, false}, // typed as is
	} {
		if got := shortResource(c.label, c.term.Terms[0], c.term); got != c.want {
			t.Errorf("shortResource(%s, %s) = %v, want %v", c.label, c.term.Key, got, c.want)
		}
	}
}

// The words of an example ("프로젝트 에디터 같은 역할", "보호자번호처럼")
// show which one, not what the question is about: a path saying only them
// says nothing of it. A word the question also says otherwise stays.
func TestMarkMeansExample(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "프로젝트", Terms: []string{"project"}}, {Key: "에디터", Terms: []string{"editor"}}, {Key: "역할", Terms: []string{"role"}}, {Key: "권한", Terms: []string{"permission"}}}
	got := markMeans(terms, "프로젝트 에디터 같은 역할이 할 수 있는 일(권한 항목)을 하나 더 늘리면 커스텀 역할은 어떻게 돼?")
	want := map[string]bool{"프로젝트": true, "에디터": true, "역할": false, "권한": false}
	for _, g := range got {
		if g.Means != want[g.Key] {
			t.Errorf("%s: Means = %v, want %v", g.Key, g.Means, want[g.Key])
		}
	}
	got = markMeans(terms[:1], "프로젝트처럼 폴더도 옮기면 프로젝트는?")
	if got[0].Means {
		t.Errorf("said otherwise too: Means")
	}
	if w := exampleWords("담당자를 보호자번호처럼 하나 더 두면"); len(w) != 1 || w[0] != "보호자번호" {
		t.Errorf("처럼 = %v", w)
	}
	if w := exampleWords("이 값이 같은지 보려면 주문을 같은 날 다시 하면"); len(w) != 0 {
		t.Errorf("not a mark = %v", w)
	}
}

// TestMarkMeansLead: the thing is the question's first word that is not a
// means or an action, written as code or not.
func TestMarkMeansLead(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "pull", Weight: 2}, {Key: "git", Weight: 2}, {Key: "연동"}}
	got := markMeans(terms, "Git 연동에서 pull 을 누르면")
	if !got[1].Lead || got[0].Lead || got[2].Lead {
		t.Errorf("lead = %v", got)
	}
	got = markMeans([]flow.SeedTerm{{Key: "cancel", Weight: 2}, {Key: "예약"}}, "예약 cancel 하면")
	if !got[1].Lead {
		t.Errorf("lead = %v", got)
	}
}

// TestCoveredByIdentLead: a word written as code weighs double only beside
// the question's thing, or when the thing is itself code.
func TestCoveredByIdentLead(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "cancel", Terms: []string{"cancel"}, Weight: 2}, {Key: "예약", Terms: []string{"appointment"}, Weight: 1, Lead: true}}
	with := coveredBy(terms, "POST /appointments/:id/cancel", true)
	alone := coveredBy(terms, "POST /subscriptions/:id/cancel", true)
	if with <= alone*2 {
		t.Errorf("beside the thing %d, elsewhere %d", with, alone)
	}
	code := []flow.SeedTerm{{Key: "git", Terms: []string{"git"}, Weight: 2, Lead: true}, {Key: "pull", Terms: []string{"pull"}, Weight: 2}}
	plain := []flow.SeedTerm{code[0], {Key: "pull", Terms: []string{"pull"}, Weight: 2}}
	plain[0].Lead = false
	if a, b := coveredBy(code, "POST /source-control/pull", true), coveredBy(plain, "POST /source-control/pull", true); a <= b {
		t.Errorf("code thing %d, none %d", a, b)
	}
}

// TestMarkEffects: words said only after the question's condition are what
// the change touches, not where it starts.
func TestMarkEffects(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "보드", Terms: []string{"board"}}, {Key: "위젯"}, {Key: "공유", Terms: []string{"share"}}}
	got := markMeans(terms, "보드에 새 위젯 종류를 하나 추가하려면 어디를 고쳐야 하고, 공유된 보드에는 어떤 영향이 있어?")
	if got[0].Means || got[1].Means || !got[2].Means {
		t.Errorf("effects %v", got)
	}
	got = markMeans(terms, "화면에서 보드랑 공유는 어떻게 보여?")
	if got[2].Means {
		t.Errorf("화면 is no condition: %v", got)
	}
	if conditionEnd("크리덴셜을 지우면 그걸 쓰던") != len("크리덴셜을 지우면") {
		t.Errorf("cut %d", conditionEnd("크리덴셜을 지우면 그걸 쓰던"))
	}
}

// TestImpactWant: an impact question keeps the verb only when its condition
// removes or cancels the thing in the app.
func TestImpactWant(t *testing.T) {
	cases := map[string]intent{
		"크리덴셜을 지우면 그걸 쓰던 워크플로우는?":          intentRemove,
		"만약 환자를 삭제하면 어떤 문제가 생길까?":          intentRemove,
		"예약 cancel 하면 status 가 어떻게 바뀌어?":   intentCancel,
		"카드 승인 취소까지 연동하려면 어디를 건드려야 해?":     "",
		"보드에 새 위젯 종류를 하나 추가하려면 어디를 고쳐야 해?": "",
		"화면에서 삭제 버튼은 어디 있어?":               "",
		"태그를 지우거나 이름을 바꾸면 어디가 깨져?":         intentRemove,
		"태그 이름을 바꾸거나 합치면 어디가 깨져?":          "",
	}
	for q, want := range cases {
		if got, _ := impactWant(q); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
	if _, o := impactWant("예약 cancel 하면 status 가 어떻게 바뀌어?"); o != "예약" {
		t.Errorf("object %q", o)
	}
	if _, o := impactWant("태그를 지우거나 이름을 바꾸면 어디가 깨져?"); o != "태그" {
		t.Errorf("object %q", o)
	}
	terms := []flow.SeedTerm{{Key: "크리덴셜", Terms: []string{"credential", "credentials"}}, {Key: "로그인", Terms: []string{"login"}}}
	_, o := impactWant("크리덴셜을 지우면 그걸 쓰던 워크플로우는?")
	markObject(terms, o)
	if !objectSaid("DELETE /credentials/:id", terms) || objectSaid("DELETE /saved-logins/:id", terms) {
		t.Errorf("object said %v", terms)
	}
}

func TestVerbObject(t *testing.T) {
	cases := map[string]string{
		"워크플로우에 태그를 새로 만들어서 붙이면 어떤 요청이 가?": "태그",
		"예약을 등록하면 어디에 저장돼?":                "예약",
		"보드에 위젯 추가는 어떻게 해?":                "",
		"환자를 접수하면 무슨 일이 일어나?":              "",
	}
	for q, want := range cases {
		if got := verbObject(q, intentOf(q)); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
}

// A broad word counts on an API only as the resource the act is done to.
func TestCoveredByBroadObject(t *testing.T) {
	user := flow.SeedTerm{Key: "사용자", Terms: []string{"user", "users"}}
	if got := coveredBy([]flow.SeedTerm{user}, "DELETE /users/:id", true); got != 0 {
		t.Errorf("not the object: %d", got)
	}
	user.Object = true
	if got := coveredBy([]flow.SeedTerm{user}, "DELETE /users/:id", true); got == 0 {
		t.Errorf("the object, its own resource: %d", got)
	}
	if got := coveredBy([]flow.SeedTerm{user}, "DELETE /teams/:id/users/:userId", true); got != 0 {
		t.Errorf("the object, not the path's own resource: %d", got)
	}
}

// An impact condition that is an act in the app on a thing, not a change of
// the code.
func TestConditionActs(t *testing.T) {
	for q, want := range map[string]bool{
		"직원 계정 삭제하면 어디가 영향받아?":  true,
		"예약 cancel 하면 뭐가 바뀌어?":  true,
		"계정에 이메일 칼럼을 추가하려면?":    false,
		"알림 설정을 켜면 어디가 영향을 받아?": false,
	} {
		if got := ConditionActs(q); got != want {
			t.Errorf("%s: %v", q, got)
		}
	}
}

// "저장" with a change word in the question saves edits.
func TestIntentOfSave(t *testing.T) {
	for q, want := range map[string]intent{
		"편집기에서 저장 누르면 다른 사람이 동시에 고친 거랑 어떻게 막아?": intentChange,
		"예약을 저장하면 어디에 쌓여?":                      intentCreate,
		"새 글을 등록하고 나중에 고치면?":                    intentCreate,
	} {
		if got := intentOf(q); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
}
