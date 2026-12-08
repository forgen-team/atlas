package narrate

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/flow/flowtest"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/review"
)

var (
	payID  = flow.JourneyID(flowtest.ScreenKey, "onPay", 1)
	loadID = flow.JourneyID(flowtest.ScreenKey, "onLoad", 1)
)

// journeyFake answers for onPay: two good steps (one with a branch on the
// service's cap line, one off the excerpts and one written as a bare path)
// and three that must go: an unknown node, an unknown card, no node.
const journeyFake = `{"name":"결제하기","steps":[
 {"text":"결제 직원이 금액을 확인하고 [결제]를 눌러요.","nodes":["n0","n1"],"cards":[]},
 {"text":"할인 금액이 상한을 넘으면 0원으로, 아니면 계산한 금액으로 결제 기록이 저장돼요.","nodes":["n13","n15"],"cards":["K1"],
  "branches":[{"when":"상한을 넘으면","then":"초과분 0원","location":"orbit-api/src/payment/service.ts:5"},
   {"when":"넘지 않으면","then":"계산한 금액","location":"src/payment/service.ts:8"},
   {"when":"하루 두 번째면","then":"거절","location":"orbit-api/src/payment/service.ts:40"}]},
 {"text":"환불 기록도 함께 지워요.","nodes":["n99"],"cards":[]},
 {"text":"결제는 하루에 한 번만 돼요.","nodes":["n13"],"cards":["K9"]},
 {"text":"영수증을 출력해요.","nodes":[],"cards":[]}]}`

func journeyDB(t *testing.T) (*sql.DB, *fakeLLM, *egress.Client) {
	t.Helper()
	db := flowtest.Open(t)
	f := newFake(t, func(int, string, string) string { return journeyFake })
	return db, f, client(t, db, f, nil)
}

func narrateJourney(t *testing.T, db *sql.DB, c *egress.Client, id string) JourneyDetail {
	t.Helper()
	d, err := NarrateJourney(ctx, db, c, id)
	if err != nil {
		t.Fatalf("narrate %s: %v", id, err)
	}
	return d
}

// The check keeps only steps whose node and card ids were in the input and
// branches on excerpt lines; the server adds the unknown API step; the same
// input is not sent again, a card status change makes it stale.
func TestNarrateJourney(t *testing.T) {
	db, f, c := journeyDB(t)
	d := narrateJourney(t, db, c, payID)
	n := d.Narration
	if n == nil || n.Name != "결제하기" || n.Stale || n.Commit == nil || *n.Commit != "c3d4e5f" || len(n.Steps) != 3 {
		t.Fatalf("narration %+v", n)
	}
	if d.Journey.Name != "결제하기" || !d.Journey.Named || *d.Journey.StepCount != 3 || d.Journey.Area.Name != "결제" {
		t.Fatalf("summary %+v", d.Journey)
	}
	pay := n.Steps[1]
	if len(pay.Cards) != 1 || pay.Cards[0].ID != flowtest.CardCap || pay.Cards[0].Status != "confirmed" || pay.Cards[0].Grade != "code" {
		t.Errorf("cards %+v", pay.Cards)
	}
	locs := []string{}
	for _, b := range pay.Branches {
		locs = append(locs, b.Location)
	}
	if !reflect.DeepEqual(locs, []string{"orbit-api/src/payment/service.ts:5", "orbit-api/src/payment/service.ts:8"}) {
		t.Errorf("branches %v", locs)
	}
	if u := n.Steps[2]; !u.Unknown || !strings.Contains(u.Text, flowtest.Unresolved) || !reflect.DeepEqual(u.Nodes, []string{"n1"}) {
		t.Errorf("unknown step %+v", u)
	}
	user := f.users[0]
	if !strings.Contains(user, "K1 [확인됨 · 코드 근거]") || !strings.Contains(user, "K2 [미확인") || strings.Contains(user, "하루에 한 번") ||
		!strings.Contains(user, "### orbit-api/src/payment/service.ts:2-9 (n13)") || !strings.Contains(user, "5|     if (discount > visit.cap) {") {
		t.Errorf("prompt:\n%s", user)
	}
	var log string
	if err := db.QueryRow(`SELECT verify_log_json FROM llm_outputs`).Scan(&log); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`"reason":"unknown_node"`, `"reason":"unknown_card"`, `"reason":"off_chain"`, `"target":"` + payID} {
		if !strings.Contains(log, s) {
			t.Errorf("verify log lacks %s: %s", s, log)
		}
	}
	if k := count(t, db, `SELECT kept FROM narrate_outputs WHERE point = 'L9' AND target_id = ?`, payID); k != 2 {
		t.Errorf("kept %d", k)
	}

	narrateJourney(t, db, c, payID)
	if f.count() != 1 {
		t.Fatalf("same input sent again: %d calls", f.count())
	}
	exec(t, db, `UPDATE cards SET status = 'needs_recheck' WHERE id = ?`, flowtest.CardCap)
	if d, err := GetJourney(ctx, db, payID); err != nil || !d.Narration.Stale || d.Narration.Steps[1].Cards[0].Status != "needs_recheck" {
		t.Fatalf("after a card change: %+v %v", d.Narration, err)
	}
	if d := narrateJourney(t, db, c, payID); f.count() != 2 || d.Narration.Stale {
		t.Fatalf("re-narrate: %d calls stale %v", f.count(), d.Narration.Stale)
	}
	if d, err := GetJourney(ctx, db, loadID); err != nil || d.Narration != nil || d.Journey.Named || d.Journey.Name != "PaymentPage.vue › onLoad" {
		t.Fatalf("no narration: %+v %v", d, err)
	}
}

func TestNarrateJourneyRefusals(t *testing.T) {
	db := flowtest.Open(t)
	bad := newFake(t, func(int, string, string) string {
		return `{"name":"x","steps":[{"text":"지어낸 단계","nodes":["n77"]}]}`
	})
	if _, err := NarrateJourney(ctx, db, client(t, db, bad, nil), payID); !errors.Is(err, ErrNoSteps) {
		t.Fatalf("all dropped: %v", err)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM narrate_outputs WHERE point = 'L9' AND state = 'failed'`); n != 1 {
		t.Fatalf("a failed try is stored (retried by the automatic run): %d rows", n)
	}
	if d, err := GetJourney(ctx, db, payID); err != nil || d.Narration != nil || d.Journey.Named {
		t.Fatalf("a failed try shows no narration: %+v %v", d, err)
	}
	off := client(t, db, bad, func(s *egress.Settings) { s.Points[JourneyLLMPoint] = egress.PointSetting{Enabled: false} })
	if _, err := NarrateJourney(ctx, db, off, payID); !errors.Is(err, llm.ErrDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	if _, err := NarrateJourney(ctx, db, off, "bm9wZQ"); !errors.Is(err, flow.ErrNotFound) {
		t.Fatalf("unknown journey: %v", err)
	}
}

func questions(t *testing.T, db *sql.DB) []string {
	t.Helper()
	items, err := review.Queue(ctx, db, review.TabQuestions)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range items {
		out = append(out, it.Question.Question)
	}
	return out
}

func TestReportJourney(t *testing.T) {
	db, _, c := journeyDB(t)
	if _, err := ReportJourney(ctx, db, ws, payID, 2, "금액이 달라요"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("step without a narration: %v", err)
	}
	if _, err := ReportJourney(ctx, db, ws, payID, 0, "  "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty text: %v", err)
	}
	if _, err := ReportJourney(ctx, db, ws, "bm9wZQ", 0, "x"); !errors.Is(err, flow.ErrNotFound) {
		t.Fatalf("unknown journey: %v", err)
	}
	if _, err := ReportJourney(ctx, db, ws, payID, 0, "화면이 달라요"); err != nil {
		t.Fatal(err)
	}
	narrateJourney(t, db, c, payID)
	qid, err := ReportJourney(ctx, db, ws, payID, 2, "금액이 달라요")
	if err != nil || qid == "" {
		t.Fatalf("report: %q %v", qid, err)
	}
	want := []string{"「결제 › PaymentPage.vue › onPay」 설명이 틀려요: 화면이 달라요", "「결제 › 결제하기」 2단계 설명이 틀려요: 금액이 달라요"}
	if got := questions(t, db); !reflect.DeepEqual(got, want) {
		t.Fatalf("questions %q", got)
	}
}

func TestSearchJourneys(t *testing.T) {
	db, _, c := journeyDB(t)
	narrateJourney(t, db, c, payID)
	type hit struct {
		fn, kind, text, stage, node string
		step                        int
	}
	search := func(q string) []hit {
		t.Helper()
		hits, err := SearchJourneys(ctx, db, q)
		if err != nil {
			t.Fatal(err)
		}
		out := []hit{}
		for _, h := range hits {
			x := hit{fn: h.Journey.Function, kind: h.Match.Kind, text: h.Match.Text}
			if h.Match.Stage != nil {
				x.stage, x.node = *h.Match.Stage, *h.Match.Node
			}
			if h.Match.Step != nil {
				x.step = *h.Match.Step
			}
			out = append(out, x)
		}
		return out
	}
	for _, tc := range []struct {
		q    string
		want []hit
	}{
		{"결제하기", []hit{{fn: "onPay", kind: "name", text: "결제하기"}}},
		{"0원", []hit{{fn: "onPay", kind: "step", step: 2, text: "할인 금액이 상한을 넘으면 0원으로, 아니면 계산한 금액으로 결제 기록이 저장돼요."}}},
		{"getpayment", []hit{{fn: "onLoad", kind: "code", text: "getPayment", stage: "화면", node: "n2"},
			{fn: "onPay", kind: "code", text: "getPayment", stage: "화면", node: "n3", step: 1}}},
		{"VISITS", []hit{{fn: "onPay", kind: "code", text: "visits", stage: "DB 표", node: "n14", step: 2}}},
		{" ", []hit{}},
	} {
		if got := search(tc.q); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q: %+v, want %+v", tc.q, got, tc.want)
		}
	}
}

// Business words find the relation ids of the matching steps: "0원" is step
// 2 of onPay, whose nodes are PaymentService.create and the payments table.
func TestSearchRelationJourneys(t *testing.T) {
	db, _, c := journeyDB(t)
	if got, err := SearchRelation(ctx, db, "", "0원"); err != nil || len(got) != 0 {
		t.Fatalf("before narration: %v %v", got, err)
	}
	narrateJourney(t, db, c, payID)
	if got, err := SearchRelation(ctx, db, "", "0원"); err != nil || !reflect.DeepEqual(got, []string{"tS_orbit-api:payments"}) {
		t.Fatalf("step words: %v %v", got, err)
	}
	got, err := SearchRelation(ctx, db, "system", "결제하기")
	if err != nil || !reflect.DeepEqual(got, []string{"f1", "r1", "r2", "tS_orbit-api:payments", "tS_orbit-api:visits"}) {
		t.Fatalf("name: %v %v", got, err)
	}
	if _, err := SearchRelation(ctx, db, "bad", "x"); !errors.Is(err, flow.ErrBadScope) {
		t.Fatalf("bad scope: %v", err)
	}
}

// The detail carries the stored code of each step's evidence chips (first
// two non-table nodes): location with lines and commit, a short excerpt.
// Nothing of it is stored with the narration.
func TestJourneyEvidenceExcerpts(t *testing.T) {
	db, _, c := journeyDB(t)
	narrateJourney(t, db, c, payID)
	d, err := GetJourney(ctx, db, payID)
	if err != nil {
		t.Fatal(err)
	}
	pay := d.Narration.Steps[1]
	if len(pay.Evidence) == 0 {
		t.Fatalf("no evidence on %+v", pay)
	}
	ev := pay.Evidence[0]
	l := ev.Locator
	if ev.ID != "n13" || ev.Kind != "code_span" || ev.State != "live" || l.Repo != "orbit-api" || l.Path != "src/payment/service.ts" ||
		l.StartLine != 2 || l.EndLine < l.StartLine || l.EndLine-l.StartLine >= 12 || l.Commit == "" {
		t.Fatalf("evidence %+v", ev)
	}
	if !strings.Contains(ev.Quote, "if (discount > visit.cap) {") || strings.Contains(ev.Quote, "5|") {
		t.Fatalf("quote %q", ev.Quote)
	}
	for _, s := range d.Narration.Steps {
		if len(s.Evidence) > 2 {
			t.Fatalf("more than two chips: %+v", s.Evidence)
		}
	}
	var stored string
	if err := db.QueryRow(`SELECT result_json FROM narrate_outputs WHERE point = 'L9' AND target_id = ?`, payID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, `"evidence"`) {
		t.Fatalf("evidence stored: %s", stored)
	}
}
