package ask

import (
	"reflect"
	"testing"
)

func TestStepNames(t *testing.T) {
	pack := Pack{Flow: &PackFlow{Steps: []FlowStep{{ID: "a", Ref: "E1"}, {ID: "b", Ref: "E2"}, {ID: "c"}}}}
	got := stepNames(map[string]string{
		"E1": " 주문 화면 ",
		"E2": "src/order.ts",
		"E3": "흐름 밖 근거",
		"E4": "",
	}, pack)
	if want := map[string]string{"E1": "주문 화면"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stepNames = %v, want %v", got, want)
	}
	if stepNames(map[string]string{"E1": "x"}, Pack{}) != nil {
		t.Fatal("no chain: want nil")
	}
}
