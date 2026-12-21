package flow

import (
	"strings"
	"testing"
)

// TestUpstream: auth-backend's GET /me is sent only by the pay back end's
// Service.getPay (nobody resolved calls it): the sender, then the table
// getPay reads (pays, which it does not insert) and the writers of pays
// (createPay's file already listed), then the callers above them, a one-off
// script left out by skip; none for a route no one sends.
func TestUpstream(t *testing.T) {
	db := makersFixture(t)
	oneOff := func(p string) bool { return strings.HasPrefix(p, "scripts/") }
	got, err := Upstream(ctx, db, "auth-backend:GET /me", 10, oneOff)
	if err != nil {
		t.Fatal(err)
	}
	var places []string
	for _, p := range got {
		places = append(places, p.Source+":"+p.Path+"#"+p.Label+"<"+p.Via)
	}
	want := []string{
		"shop-backend:src/pay/service.ts#Service.getPay<",
		"shop-backend:src/pay/routes.ts#payRoutes<", // calls the injected service's getPay by name
		"shop-backend:src/schema.ts#pays<table",
		"shop-backend:src/import/sync.ts#syncPay<pays",
		"shop-backend:src/hook/webhook.ts#onHook<pays",
		"shop-backend:src/import/worker.ts#work<pays",
	}
	if strings.Join(places, ",") != strings.Join(want, ",") {
		t.Fatalf("upstream\n got %v\nwant %v", places, want)
	}
	if got, _ := Upstream(ctx, db, "auth-backend:GET /me", 2, nil); len(got) != 2 {
		t.Fatalf("limit: %v", got)
	}
	// skipped files are left out
	got, _ = Upstream(ctx, db, "auth-backend:GET /me", 10, func(p string) bool { return strings.HasPrefix(p, "src/import/") })
	for _, p := range got {
		if strings.HasPrefix(p.Path, "src/import/") {
			t.Fatalf("skipped %v", p)
		}
	}
	for _, key := range []string{"auth-backend:GET /nowhere", "auth-backend:POST /me"} {
		if got, err := Upstream(ctx, db, key, 10, nil); err != nil || len(got) != 0 {
			t.Fatalf("%s: %v %v", key, got, err)
		}
	}
}
