package flow

import (
	"reflect"
	"testing"
)

// TestReachingSeeds: the APIs a piece of code leads to — the requests a
// client function sends (fetchPay → GET /v1/pay/:id), the routes whose own
// lines call into a server function (writeLog ← createPay ← POST /v1/pay,
// not GET /v1/pay/:id of the same plugin function) — the ones more pieces
// reach first, then the nearer piece's.
func TestReachingSeeds(t *testing.T) {
	db := fixture(t)
	for _, c := range []struct {
		to   int64
		line int
	}{{sGetPay, 5}, {sCreatePay, 9}} {
		run(t, db, `INSERT INTO edges (snapshot_group, from_symbol, from_file, to_symbol, to_file, kind, certainty, site_line, detail_json) VALUES ('g', ?, ?, ?, ?, 'call_resolved', 'static', ?, '{}')`,
			sPayRoutes, fRoutes, c.to, fService, c.line)
	}
	for _, tc := range []struct {
		keys []string
		want []string
	}{
		{[]string{"shop-frontend:src/api/pay.ts#fetchPay"}, []string{"GET /v1/pay/:id"}},
		{[]string{"shop-backend:src/pay/service.ts#writeLog"}, []string{"POST /v1/pay"}},
		{[]string{"shop-backend:src/pay/service.ts#writeLog", "shop-frontend:src/api/pay.ts#fetchPay"}, []string{"POST /v1/pay", "GET /v1/pay/:id"}},
		// reached by two pieces: first, though the nearest piece reaches the other
		{[]string{"shop-backend:src/pay/service.ts#writeLog", "shop-frontend:src/api/pay.ts#fetchPay", "shop-frontend:src/api/pay.ts#fetchPay"}, []string{"GET /v1/pay/:id", "POST /v1/pay"}},
		{[]string{"shop-frontend:src/util/other.ts#other", "nowhere:x.ts"}, nil},
	} {
		got, err := ReachingSeeds(ctx, db, tc.keys, 5)
		if err != nil {
			t.Fatal(err)
		}
		var labels []string
		for _, s := range got {
			labels = append(labels, s.Label)
			if s.Kind != SeedAPI {
				t.Errorf("%v: seed %+v", tc.keys, s)
			}
		}
		if !reflect.DeepEqual(labels, tc.want) {
			t.Errorf("%v: %v, want %v", tc.keys, labels, tc.want)
		}
	}
}
