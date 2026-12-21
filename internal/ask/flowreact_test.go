package ask

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
)

// 질문 동사가 생성(접수하면·입력해)이면 그 동사의 메서드 API 가 경로 낱말이 더 많이 맞는
// 다른 메서드 API 를 이긴다. 다만 이름이 훨씬 잘 맞는 API 는 여전히 이긴다.
func TestPreScoreIntentFit(t *testing.T) {
	terms := []flow.SeedTerm{
		{Key: "환자", Terms: []string{"환자", "patient"}},
		{Key: "접수", Terms: []string{"접수", "reception"}},
	}
	// PATCH 는 경로가 환자·접수 둘 다 말하고(27), POST /waiting 은 기능 이름으로만 맞는다(19)
	_, patch := preScore("PATCH /patient-board/receptions/:receptionId", terms, intentCreate, 0, false)
	_, post := preScore("POST /waiting", terms, intentCreate, 19, false)
	if post <= patch {
		t.Fatalf("create question: POST /waiting %d should beat PATCH %d", post, patch)
	}
	// 동사가 없는 질문(어떻게 돼?)에는 메서드 가산이 없다: 이름이 더 맞는 쪽
	_, patch0 := preScore("PATCH /patient-board/receptions/:receptionId", terms, "", 0, false)
	_, post0 := preScore("POST /waiting", terms, "", 19, false)
	if post0 >= patch0 {
		t.Fatalf("no intent: name decides (%d vs %d)", post0, patch0)
	}
	// 이름이 훨씬 잘 맞는(14점 이상 차) 다른 메서드 API 는 동사 가산을 넘는다
	_, weak := preScore("POST /x", terms, intentCreate, 12, false)
	_, strong := preScore("PATCH /patient-board/receptions/:id", append(terms, flow.SeedTerm{Key: "보드", Terms: []string{"board"}}), intentCreate, 0, false)
	if weak >= strong {
		t.Fatalf("a much better named API still wins: %d vs %d", weak, strong)
	}
}

// 생성 질문에서 질문이 이름한 자원의 컬렉션에 POST 하는 API 가 상태 전이 POST(/confirm)를 이긴다.
func TestPreScoreCreateCollection(t *testing.T) {
	terms := []flow.SeedTerm{{Key: "예약", Terms: []string{"예약", "appointment", "booking"}}}
	_, coll := preScore("POST /appointments", terms, intentCreate, 14, true)
	_, confirm := preScore("POST /booking-requests/confirm", terms, intentCreate, 14, true)
	if coll-confirm < 31 {
		// 검색 겹침 가산(최대 30)을 넘어야 한다
		t.Fatalf("POST /appointments %d should lead POST /booking-requests/confirm %d by more than 30", coll, confirm)
	}
}

// 주 함수가 직접 부르는 단계(레벨 3까지)는 상한 limit 을 넘어 flowMaxDirect 까지 담고,
// 더 깊은 단계는 limit 안에서만 담는다.
func TestChainStepsDirect(t *testing.T) {
	steps := []flow.Step{
		{ID: "n0", Kind: "route", Level: 0},
		{ID: "n1", Parent: "n0", Kind: "handler", Level: 1},
		{ID: "n2", Parent: "n1", Kind: "function", Level: 2},
	}
	for i := range 8 {
		id := "f" + string(rune('a'+i))
		steps = append(steps, flow.Step{ID: id, Parent: "n2", Kind: "function", Level: 3})
	}
	steps = append(steps, flow.Step{ID: "deep", Parent: "fa", Kind: "function", Level: 4})
	got, more := chainSteps(steps, 0, 6)
	if len(got) != 11 || more != 1 {
		t.Fatalf("kept %d more %d, want the 11 direct steps and the deep one left out", len(got), more)
	}
	if slices.ContainsFunc(got, func(st flow.Step) bool { return st.ID == "deep" }) {
		t.Fatal("a deep step past limit is left out")
	}
}

// 깊이 상한을 넘은 함수도 표를 직접 읽고 쓰면서 부모는 표를 안 만지면(DAO → 조회 함수) 남는다.
func TestChainStepsRows(t *testing.T) {
	steps := []flow.Step{
		{ID: "n0", Kind: "route", Level: 0},
		{ID: "n1", Parent: "n0", Kind: "handler", Level: 1},
		{ID: "n2", Parent: "n1", Kind: "function", Level: 2},
	}
	for i := range 8 {
		steps = append(steps, flow.Step{ID: "f" + string(rune('a'+i)), Parent: "n2", Kind: "function", Level: 3})
	}
	steps = append(steps,
		flow.Step{ID: "query", Parent: "fa", Kind: "function", Level: 4},
		flow.Step{ID: "query.t", Parent: "query", Kind: "table", Level: 5, Label: "수금"},
		flow.Step{ID: "fb.t", Parent: "fb", Kind: "table", Level: 4, Label: "주소"},
		flow.Step{ID: "side", Parent: "fb", Kind: "function", Level: 4},
		flow.Step{ID: "side.t", Parent: "side", Kind: "table", Level: 5, Label: "가족"},
	)
	got, _ := chainSteps(steps, 0, 6)
	has := func(id string) bool { return slices.ContainsFunc(got, func(st flow.Step) bool { return st.ID == id }) }
	if !has("query") || !has("query.t") {
		t.Fatal("the query function a DAO hands its rows to is kept past limit")
	}
	if has("side") {
		t.Fatal("a side writer under a function writing tables itself stays within limit")
	}
}

// 이벤트 키는 따옴표 안 케밥 낱말이고, 라우트 경로와 낱말이 겹치는 키만 남긴다(없으면 첫 키).
func TestEventKeys(t *testing.T) {
	line := "putEvents({ source: 'erp.desk', detailType: 'waiting-created', detail })"
	m := eventKey.FindAllStringSubmatch(line, -1)
	if len(m) != 1 || m[0][1] != "waiting-created" {
		t.Fatalf("event keys %v", m)
	}
	if got := ownEvents([]string{"patient-updated", "waiting-created"}, "be:POST /waiting"); !slices.Equal(got, []string{"waiting-created"}) {
		t.Fatalf("own events %v", got)
	}
	if got := ownEvents([]string{"record-saved", "patient-updated"}, "be:POST /v2/receipts"); !slices.Equal(got, []string{"record-saved"}) {
		t.Fatalf("no shared word: first key, got %v", got)
	}
	if !literalUnion.MatchString("type E = 'waiting-created' | 'waiting-deleted'") || literalUnion.MatchString("if (type === 'waiting-created') {") {
		t.Fatal("a type union names the event, a comparison reacts to it")
	}
}

// 라우트 등록부의 옵션은 핸들러 함수가 시작하는 줄 앞에서 끝난다.
func TestHandlerStart(t *testing.T) {
	for _, l := range []string{"    async (request, reply) => {", "  (req) => service.x(req)", "  async function handler(req) {", "  async (request: Req): Promise<X> => {"} {
		if !handlerStart.MatchString(l) {
			t.Errorf("handler start %q", l)
		}
	}
	for _, l := range []string{"      schema: appointmentsSchemas.postAppointments,", "      config: {", "        requiredPermission: requireAll("} {
		if handlerStart.MatchString(l) {
			t.Errorf("not a handler start %q", l)
		}
	}
}

// 다른 생성 경로·반응 코드는 이름과 위치만 프롬프트에 나온다.
func TestFlowPromptAround(t *testing.T) {
	pf := &PackFlow{
		Makers: []flow.Place{{Label: "syncBooking", Source: "be", Path: "src/sync.ts", Via: "예약"},
			{Label: "webhook", Source: "be", Path: "src/routes/hook.ts", Via: "예약", Through: []flow.Hop{{Path: "src/lib/queue.ts", Label: "enqueue"}, {Path: "src/workers/ingest.ts"}}},
			{Label: "privateRoute", Source: "be", Path: "src/private/book.ts", Via: "예약", Routes: []string{"be:POST /private/bookings"},
				Senders: []flow.Place{{Label: "client.ts", Source: "app", Path: "src/lib/client.ts"}, {Label: "book_logs", Source: "app", Path: "src/schema.ts", Via: "BookLogs.update"}}}},
		Reactors: []flow.Place{{Label: "handler", Source: "be", Path: "src/workers/ingest.ts", Via: "enqueue", Through: []flow.Hop{{Path: "src/sync.ts", Label: "syncBooking"}}},
			{Label: "functions.yml", Source: "crm", Path: "src/functions.yml", Via: "appointment-created"}},
		Calls: []flow.Place{{Label: "emitLedger", Source: "be", Path: "src/ledger.ts"}},
	}
	p := flowPrompt(pf)
	for _, want := range []string{
		"- syncBooking (be:src/sync.ts, via 예약)",
		"- webhook (be:src/routes/hook.ts → src/lib/queue.ts#enqueue → src/workers/ingest.ts, via 예약)",
		"- privateRoute (be:src/private/book.ts, via 예약 ← app:src/lib/client.ts ← table book_logs written by BookLogs.update in app:src/schema.ts)",
		"- handler (be:src/workers/ingest.ts → src/sync.ts#syncBooking, message of enqueue)",
		"- functions.yml (crm:src/functions.yml, event appointment-created)",
		"- emitLedger (be:src/ledger.ts)",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
}

// 실시간 메시지는 주 함수가 대문자 스네이크 꼬리표(type: 'ACTION_WAITING')를 달고,
// 받는 앱은 그 꼬리표를 비교해 고른다. 한 낱말 값(actionType: 'CREATE')은 꼬리표가 아니다.
func TestMessageTags(t *testing.T) {
	got := literals(messageTag, []string{
		"const message: SseTaskWaitingMessageType = {",
		"  type: 'ACTION_WAITING',",
		"  payload: { actionType: 'CREATE', 내원Id },",
		"  code?: \"WAITING_DUPLICATED\",",
		"}",
	})
	if !slices.Equal(got, []string{"ACTION_WAITING", "WAITING_DUPLICATED"}) {
		t.Fatalf("tags %v", got)
	}
	test := tagTest("ACTION_WAITING")
	for _, l := range []string{"parsed?.type === 'ACTION_WAITING'", "case 'ACTION_WAITING':", "if ('ACTION_WAITING' !== m.type) return"} {
		if !test.MatchString(l) {
			t.Fatalf("a comparison receives it: %q", l)
		}
	}
	for _, l := range []string{"type: 'ACTION_WAITING',", "send('ACTION_WAITING_ROOM_TV')", "x === 'ACTION_WAITING_ROOM_TV'"} {
		if test.MatchString(l) {
			t.Fatalf("not a test of the tag: %q", l)
		}
	}
}
