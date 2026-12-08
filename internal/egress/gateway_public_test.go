//go:build !witems

package egress

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forgen-team/atlas/internal/llm"
)

// TestPublicBuildRefusesGateway: in the public build the gateway provider
// cannot be saved, ATLAS_LLM_PROVIDER=gateway turns every provider off in
// the status with the reason, and a call under it sends nothing (oss-r4 S25).
func TestPublicBuildRefusesGateway(t *testing.T) {
	var hits atomic.Int32
	gw := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(gw.Close)
	db := newDB(t)

	s := Defaults()
	s.Provider, s.GatewayURL = llm.ProviderGateway, gw.URL
	if err := Save(ctx, db, s); !errors.Is(err, llm.ErrGatewayRefused) {
		t.Fatalf("save gateway: %v", err)
	}

	t.Setenv("ATLAS_LLM_PROVIDER", "gateway")
	t.Setenv("CLAUDE_GATEWAY_URL", gw.URL)
	st := Status(ctx, llm.FromEnv(Getenv))
	for _, p := range st.Providers {
		if p.Name == llm.ProviderGateway {
			t.Fatalf("gateway listed: %+v", p)
		}
		if p.Name != llm.ProviderNone && (p.Available || p.Reason != llm.ErrGatewayRefused.Error()) {
			t.Fatalf("%s: available=%v reason=%q", p.Name, p.Available, p.Reason)
		}
	}

	useAnthropic(t, db, nil) // the variable beats the saved provider
	if _, err := Give(ctx, db, "tester", time.Now()); !errors.Is(err, llm.ErrGatewayRefused) {
		t.Fatalf("consent under gateway: %v", err)
	}
	if c, _ := LoadConsent(ctx, db); c != nil {
		t.Fatalf("consent stored: %+v", c)
	}
	// Without any consent the call still says why (the build), not "consent needed".
	c := &Client{DB: db, Base: llm.FromEnv(Getenv)}
	if _, err := c.Complete(ctx, Request{Request: llm.Request{Point: llm.L6, User: "x"}}); !errors.Is(err, llm.ErrGatewayRefused) {
		t.Fatalf("call under gateway: %v", err)
	}
	if hits.Load() != 0 || count(t, db, "egress_log") != 0 {
		t.Fatalf("sent: %d requests, %d egress_log rows", hits.Load(), count(t, db, "egress_log"))
	}
}
