package narrate

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/outlang"
)

var nameRefLine = regexp.MustCompile(`(?m)^(F\d+) · (\S+) · (.+)$`)

// Only the features without a model name whose name another one has too
// are sent, the ones of one name in one call; the most used features'
// model names stay as they are (questions find features by them).
func TestNameSharedFeatures(t *testing.T) {
	db := openDB(t)
	list := []flow.Feature{
		{ID: "receipt", Name: "수금", NameBy: "ai"},
		{ID: "appointment", Name: "예약", NameBy: "ai"},
		{ID: "no-show", Name: "예약", NameBy: "table"},
		{ID: "medical-certificate", Name: "수금상세", NameBy: "table"},
		{ID: "injury-certificate", Name: "수금상세", NameBy: "table"},
		{ID: "opinion", Name: "수금상세", NameBy: "table"},
		{ID: "own", Name: "기능", NameBy: "table"},
	}
	model := map[string]string{"no-show": "예약 부도 처리", "medical-certificate": "진단서 출력", "injury-certificate": "상해확인서 출력", "opinion": "소견서 출력"}
	f := newFake(t, func(_ int, _, user string) string {
		var out []map[string]string
		for _, m := range nameRefLine.FindAllStringSubmatch(user, -1) {
			out = append(out, map[string]string{"id": m[1], "name": model[m[2]], "line": ""})
		}
		b, _ := json.Marshal(map[string]any{"features": out})
		return string(b)
	})
	c := client(t, db, f, nil)
	names, err := NameSharedFeatures(ctx, db, c, list)
	if err != nil {
		t.Fatal(err)
	}
	if f.count() != 1 {
		t.Fatalf("calls %d, want 1", f.count())
	}
	user := f.users[0]
	for _, id := range []string{"no-show", "medical-certificate", "injury-certificate", "opinion"} {
		if !strings.Contains(user, " · "+id+" · ") {
			t.Errorf("%s not sent", id)
		}
	}
	for _, id := range []string{"receipt", "appointment", "own"} {
		if strings.Contains(user, " · "+id+" · ") {
			t.Errorf("%s sent: a model name or a name of its own", id)
		}
	}
	if !strings.Contains(f.systems[0], "tells it apart") {
		t.Error("the prompt does not ask for distinct names")
	}
	if names["opinion"].Name != "소견서 출력" || names["no-show"].Name != "예약 부도 처리" || len(names) != 4 {
		t.Errorf("names %v", names)
	}
	// the same input is not sent again; the stored names come back
	again, err := NameSharedFeatures(ctx, db, c, list)
	if err != nil || f.count() != 1 || again["opinion"].Name != "소견서 출력" {
		t.Errorf("again: calls %d names %v err %v", f.count(), again, err)
	}
}

// The features of one name stay in one batch past sharedNamesBatch.
func TestSharedTargetsKeepANameInOneBatch(t *testing.T) {
	var list []flow.Feature
	for _, name := range []string{"가", "나", "다"} {
		for i := 0; i < 30; i++ {
			list = append(list, flow.Feature{ID: fmt.Sprintf("%s-%d", name, i), Name: name})
		}
	}
	var sizes []int
	for _, b := range sharedTargets(list) {
		sizes = append(sizes, len(b))
	}
	if fmt.Sprint(sizes) != "[60 30]" {
		t.Fatalf("batch sizes %v, want [60 30]", sizes)
	}
}

// The shared names' input hash is the one stored before the stages were one
// type: an upgrade does not send the same features to the model again.
func TestSharedStageHashKept(t *testing.T) {
	list := []flow.Feature{
		{ID: "order-certificate", Name: "주문상세", NameBy: "table", Routes: []flow.FeatureRoute{{Label: "POST /a"}}},
		{ID: "opinion", Name: "주문상세", NameBy: "table"},
		{ID: "receipt", Name: "주문", NameBy: "ai"},
	}
	in := sharedStage.input(outlang.Lang("ko"), list)
	if got := sharedStage.hash(in, "m1"); got != "54bce8aa2fa3a1bae96f1beb127aaa59e6f402144f43a91d1016c6e27f7bca43" {
		t.Fatalf("shared names hash changed: %s", got)
	}
}

// Features named only by their path word or one frequent word of their
// screens get business names of their own; model-named ones and the ones
// named from tables are not sent.
func TestNamePathFeatures(t *testing.T) {
	db := openDB(t)
	list := []flow.Feature{
		{ID: "receipt", Name: "수금", NameBy: "ai"},
		{ID: "claim", Name: "Claim", NameBy: "path"},
		{ID: "outbox", Name: "Outbox", NameBy: "path"},
		{ID: "dose", Name: "견적상세", NameBy: "table"},
		{ID: "attending-physician", Name: "환자", NameBy: "screen"},
	}
	model := map[string]string{"claim": "보험 청구 내역", "outbox": "발송 대기함", "attending-physician": "주치의 지정"}
	f := newFake(t, func(_ int, _, user string) string {
		var out []map[string]string
		for _, m := range nameRefLine.FindAllStringSubmatch(user, -1) {
			out = append(out, map[string]string{"id": m[1], "name": model[m[2]], "line": ""})
		}
		b, _ := json.Marshal(map[string]any{"features": out})
		return string(b)
	})
	c := client(t, db, f, nil)
	names, err := NamePathFeatures(ctx, db, c, list)
	if err != nil {
		t.Fatal(err)
	}
	if f.count() != 1 {
		t.Fatalf("calls %d, want 1", f.count())
	}
	for _, id := range []string{"receipt", "dose"} {
		if strings.Contains(f.users[0], " · "+id+" · ") {
			t.Errorf("%s sent: not a path name", id)
		}
	}
	if !strings.Contains(f.systems[0], "the word of its API path") || !strings.Contains(f.systems[0], "one frequent word of its screens") {
		t.Error("the prompt does not say the name is a path or screen word")
	}
	if names["claim"].Name != "보험 청구 내역" || names["outbox"].Name != "발송 대기함" || names["attending-physician"].Name != "주치의 지정" || len(names) != 3 {
		t.Errorf("names %v", names)
	}
	if _, err := NamePathFeatures(ctx, db, c, list); err != nil || f.count() != 1 {
		t.Errorf("the same input was sent again: calls %d err %v", f.count(), err)
	}
	stored, _, err := pathStage.load(ctx, db)
	if err != nil || stored["outbox"].Name != "발송 대기함" {
		t.Errorf("stored %v err %v", stored, err)
	}
}

// pathTargets takes only the path- and screen-word-named features, sharedNamesBatch a call.
func TestPathTargetsBatches(t *testing.T) {
	var list []flow.Feature
	for i := 0; i < sharedNamesBatch+5; i++ {
		list = append(list, flow.Feature{ID: fmt.Sprintf("p%d", i), NameBy: "path"}, flow.Feature{ID: fmt.Sprintf("a%d", i), NameBy: "ai"},
			flow.Feature{ID: fmt.Sprintf("t%d", i), NameBy: "table"})
	}
	list = append(list, flow.Feature{ID: "s", NameBy: "screen"})
	b := pathTargets(list)
	if len(b) != 2 || len(b[0]) != sharedNamesBatch || len(b[1]) != 6 {
		t.Fatalf("batches %d", len(b))
	}
	for _, batch := range b {
		for _, i := range batch {
			if list[i].NameBy != "path" && list[i].NameBy != "screen" {
				t.Fatalf("%s is not a path or screen word name", list[i].ID)
			}
		}
	}
}

// TestLayNamesKeepsBusinessName: a model name laid over a business name
// (「문자」 → 「문자·카톡 발송」) keeps the old one as a word people search
// the feature by; a code word name (not Named) or a path word put in plain
// words is not kept, nor a model name laid again.
func TestLayNamesKeepsBusinessName(t *testing.T) {
	list := []flow.Feature{
		{ID: "message", Name: "문자", Named: true, NameBy: "table", Aliases: []string{"send"}},
		{ID: "refusal", Name: "refusal"},
		{ID: "ring", Name: "전화 수신", Named: true, NameBy: "ai"},
		{ID: "channel", Name: "채널", Named: true, NameBy: "path"},
	}
	layNames(list, map[string]FeatureName{
		"message": {Name: "문자·카톡 발송"}, "refusal": {Name: "수신거부"}, "ring": {Name: "전화 상담"}, "channel": {Name: "카카오 채널"},
	})
	if len(list[3].Aliases) != 0 {
		t.Errorf("a path word name kept: %v", list[3].Aliases)
	}
	if list[0].Name != "문자·카톡 발송" || !slices.Equal(list[0].Aliases, []string{"send", "문자"}) {
		t.Errorf("message: %q %v", list[0].Name, list[0].Aliases)
	}
	if list[1].Name != "수신거부" || len(list[1].Aliases) != 0 {
		t.Errorf("code word kept: %q %v", list[1].Name, list[1].Aliases)
	}
	if list[2].Name != "전화 수신" {
		t.Errorf("a model name is not laid over again: %q", list[2].Name)
	}
}
