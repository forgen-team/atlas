package flow_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/flow/flowtest"
)

// seedsOf renders picked start points as "kind via label", in order.
func seedsOf(seeds []flow.Seed) []string {
	out := make([]string, len(seeds))
	for i, s := range seeds {
		out[i] = fmt.Sprintf("%s %s %s", s.Kind, s.Via, s.Label)
	}
	return out
}

func kinds(seeds []flow.Seed) map[string]int {
	out := map[string]int{}
	for _, s := range seeds {
		out[s.Kind]++
	}
	return out
}

// A sentence about payments starts from every kind its words name — the
// route, the tables, the service, the screen side — and the policy card's code first.
func TestSeedsSpreadOverKinds(t *testing.T) {
	db := flowtest.Open(t)
	got, err := flow.Seeds(context.Background(), db, flow.SeedQuery{
		Terms: []flow.SeedTerm{{Key: "결제", Terms: []string{"결제", "payment", "pay"}, Weight: 1}, {Key: "바꾸기", Terms: []string{"바꾸기"}, Weight: 1}},
		Cards: []string{flowtest.CardCap},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"service card PaymentService.create",
		"api word POST /v1/payments", // both routes share the handler: one start point
		"table word payments",
		// PaymentService (the class) is in the card's file: one symbol per file.
		"screen word getPayment",
		"screen word onPay",
	}
	if g := seedsOf(got); !reflect.DeepEqual(g, want) {
		t.Fatalf("seeds:\n got %q\nwant %q", g, want)
	}
	if got[1].Target != flowtest.API+":src/payment/routes.ts#paymentRoutes" || got[2].Target != flowtest.API+":src/schema.ts#payments" {
		t.Fatalf("targets: %q, %q", got[1].Target, got[2].Target)
	}
	if got[0].Card != flowtest.CardCap {
		t.Fatalf("card seed: %+v", got[0])
	}
	// Same data, same sentence → same start points.
	again, err := flow.Seeds(context.Background(), db, flow.SeedQuery{
		Terms: []flow.SeedTerm{{Key: "결제", Terms: []string{"결제", "payment", "pay"}, Weight: 1}, {Key: "바꾸기", Terms: []string{"바꾸기"}, Weight: 1}},
		Cards: []string{flowtest.CardCap},
	})
	if err != nil || !reflect.DeepEqual(seedsOf(again), seedsOf(got)) {
		t.Fatalf("not deterministic: %v %q", err, seedsOf(again))
	}
}

// When only the screen side matches, the API the screen calls and the
// tables that API uses are added (one step wider, through the flow index).
func TestSeedsWidenFromScreen(t *testing.T) {
	db := flowtest.Open(t)
	got, err := flow.Seeds(context.Background(), db, flow.SeedQuery{
		Terms: []flow.SeedTerm{{Key: "결제버튼", Terms: []string{"onpay"}, Weight: 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"screen word onPay", "api widen POST /v1/payments", "table widen visits", "table widen payments"}
	if g := seedsOf(got); !reflect.DeepEqual(g, want) {
		t.Fatalf("seeds:\n got %q\nwant %q", g, want)
	}
	if got[1].From != flowtest.Web+":src/pages/PaymentPage.vue#onPay" || got[2].From != "POST /v1/payments" {
		t.Fatalf("from: %q, %q", got[1].From, got[2].From)
	}
	if k := kinds(got); k[flow.SeedAPI] != 1 || k[flow.SeedTable] != 2 {
		t.Fatalf("kinds %v", k)
	}
}

// Action words ("수정", "규칙") add to a match but never make one alone.
func TestSeedsIgnoreActionWordsAlone(t *testing.T) {
	db := flowtest.Open(t)
	got, err := flow.Seeds(context.Background(), db, flow.SeedQuery{
		Terms: []flow.SeedTerm{{Key: "수정", Terms: []string{"수정", "update", "create", "get"}, Weight: 1}, {Key: "규칙", Terms: []string{"규칙", "rule"}, Weight: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("action words alone picked %q", seedsOf(got))
	}
	for _, w := range []string{"바꾸기", "수정", "변경", "규칙", "조건", "처리", "지정", "선택"} {
		if !flow.IsActionWord(w) {
			t.Errorf("%s is an action word", w)
		}
	}
	for _, w := range []string{"change", "duration", "time", "set"} { // generic words of an English sentence
		if !flow.IsActionWord(w) {
			t.Errorf("%s does not make a start point alone", w)
		}
	}
	for _, w := range []string{"환불", "결제", "예약", "refund"} {
		if flow.IsActionWord(w) {
			t.Errorf("%s is not an action word", w)
		}
	}
}

// Files found by content keep their kind: a route file is an API start point.
func TestSeedsKindOfPackFiles(t *testing.T) {
	db := flowtest.Open(t)
	got, err := flow.Seeds(context.Background(), db, flow.SeedQuery{
		Terms: []flow.SeedTerm{{Key: "상한", Terms: []string{"상한", "cap"}, Weight: 1}},
		Files: []flow.SeedFile{{FileID: 11, Matched: []string{"상한"}}, {FileID: 1, Matched: []string{"상한"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if g := strings.Join(seedsOf(got), ", "); g != "api pack routes.ts, screen pack PaymentPage.vue" {
		t.Fatalf("seeds: %s", g)
	}
	k, err := flow.FileKinds(context.Background(), db, []int64{1, 2, 11, 12, 13})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[int64]string{1: "screen", 2: "screen", 11: "api", 12: "service", 13: "table"}; !reflect.DeepEqual(k, want) {
		t.Fatalf("kinds %v", k)
	}
}

// A whole file found by content and a symbol of the same file are not both
// start points: the first picked wins (the whole file covers its symbols).
func TestSeedsWholeFileCoversItsSymbols(t *testing.T) {
	db := flowtest.Open(t)
	got, err := flow.Seeds(context.Background(), db, flow.SeedQuery{
		Terms: []flow.SeedTerm{{Key: "결제", Terms: []string{"payment"}, Weight: 1}, {Key: "상한", Terms: []string{"cap"}, Weight: 1}},
		Files: []flow.SeedFile{{FileID: 12, Matched: []string{"결제", "상한"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var service []string
	for _, s := range got {
		if s.Kind == flow.SeedService {
			service = append(service, s.Via+" "+s.Target)
		}
	}
	if want := []string{"pack " + flowtest.API + ":" + flowtest.ServiceFile}; !reflect.DeepEqual(service, want) {
		t.Fatalf("service start points %q, want %q", service, want)
	}
}
