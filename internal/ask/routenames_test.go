package ask

import (
	"reflect"
	"testing"
)

// TestRouteNames: route steps and sibling APIs give their path to the item of
// their handler; screens, functions and tables without a ref give nothing.
func TestRouteNames(t *testing.T) {
	if got := routeNames(Pack{}); got != nil {
		t.Fatalf("no flow: %v", got)
	}
	p := Pack{Flow: &PackFlow{
		Steps: []FlowStep{
			{Kind: "file", Label: "ShopOrderPaymentCheckOut.vue", Ref: "E9"},
			{Kind: "route", Label: "POST /v2/receipts", Ref: "E2"},
			{Kind: "function", Label: "createReceipts", Ref: "E3"},
			{Kind: "route", Label: "GET /v2/receipts", Ref: ""},
		},
		Siblings: []FlowStart{{Label: "DELETE /v2/receipts/:id", Ref: "E7"}, {Label: "PUT /v2/receipts", Ref: ""}},
	}}
	want := map[string][]string{"E2": {"POST /v2/receipts"}, "E7": {"DELETE /v2/receipts/:id"}}
	if got := routeNames(p); !reflect.DeepEqual(got, want) {
		t.Fatalf("routeNames = %v, want %v", got, want)
	}
}
